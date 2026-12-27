package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm"
)

// nil temperature must send no key on either lane (byte identity, prefix
// cache); an explicit 0 must be sent.

// capturedBodies collects every request body the fake upstream saw.
func captureWire(t *testing.T, onBody func(raw []byte)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		onBody(raw)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"completion_tokens":2}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestAgent_TemperatureDeepSeekWire covers the first-tier lane: the key
// is present exactly when the config sets it.
func TestAgent_TemperatureDeepSeekWire(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		temperature *float64
		// wantPresent is false when the key must be ABSENT from the body
		// (a present-but-null key would still move the bytes).
		wantPresent bool
		wantValue   float64
	}{
		{"unset → no key", nil, false, 0},
		{"explicit 0 → key with 0", ptrTo(0), true, 0},
		{"0.5 → key with 0.5", ptrTo(0.5), true, 0.5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var mu sync.Mutex
			var raw []byte
			srv := captureWire(t, func(b []byte) {
				mu.Lock()
				raw = b
				mu.Unlock()
			})
			ag, err := New(Config{
				Client:      deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
				Model:       deepseek.ModelV41Flash,
				Temperature: c.temperature,
			})
			if err != nil {
				t.Fatal(err)
			}
			for range ag.Prompt(context.Background(), "hi") {
			}

			mu.Lock()
			body := append([]byte(nil), raw...)
			mu.Unlock()
			var decoded struct {
				Temperature *float64 `json:"temperature"`
			}
			if err := json.Unmarshal(body, &decoded); err != nil {
				t.Fatalf("decode request: %v\n%s", err, body)
			}
			// Checked on raw bytes: "temperature":null decodes to nil but
			// still breaks byte identity.
			hasKey := strings.Contains(string(body), `"temperature"`)
			if hasKey != c.wantPresent {
				t.Errorf("temperature key present = %v, want %v\n%s", hasKey, c.wantPresent, body)
			}
			if c.wantPresent && (decoded.Temperature == nil || *decoded.Temperature != c.wantValue) {
				t.Errorf("temperature = %v, want %v\n%s", decoded.Temperature, c.wantValue, body)
			}
		})
	}
}

func TestAgent_TemperatureSecondTierWire(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		set      *float64
		wantNil  bool
		wantFrom float64
	}{
		{"unset → nil forwarded", nil, true, 0},
		{"0 → pointer forwarded", ptrTo(0), false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prov := &recordingProvider{}
			ag, err := New(Config{
				Provider:    prov,
				Model:       "gpt-4o",
				Temperature: tc.set,
			})
			if err != nil {
				t.Fatal(err)
			}
			for range ag.Prompt(context.Background(), "hi") {
			}
			req := prov.last(t)
			if tc.wantNil {
				if req.Temperature != nil {
					t.Fatalf("Temperature = %v, want nil (absent key)", *req.Temperature)
				}
				return
			}
			if req.Temperature == nil {
				t.Fatal("Temperature dropped on the second-tier path — the knob is session-wide, not lane-specific")
			}
			if *req.Temperature != tc.wantFrom {
				t.Errorf("Temperature = %v, want %v", *req.Temperature, tc.wantFrom)
			}
		})
	}
}

func ptrTo(f float64) *float64 { return &f }

// Compile-time guard that the second-tier request struct still carries
// the field this file asserts on (a rename would otherwise fail confusingly
// inside a subtest).
var _ = llm.ChatRequest{}.Temperature

// The Summarise side channel must not inherit the session temperature: it
// keeps its own request bytes.
func TestSummarise_DoesNotInheritTemperature(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var bodies [][]byte
	// Summarise goes through the NON-streaming Chat endpoint, so the fake
	// upstream has to answer with a JSON body (captureWire's SSE shape is
	// for runTurn*).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, raw)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"x","object":"chat.completion","created":0,"model":"m",`+
			`"choices":[{"index":0,"message":{"role":"assistant","content":"SUMMARY"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(srv.Close)

	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:        "rescue-fixture-model",
		SystemPrompt: "sys",
		Temperature:  ptrTo(0),
	})
	if err != nil {
		t.Fatal(err)
	}
	ag.Reset([]deepseek.Message{
		{Role: deepseek.RoleUser, Content: "hello"},
		{Role: deepseek.RoleAssistant, Content: "hi"},
	})

	if _, _, err := ag.Summarise(context.Background()); err != nil {
		t.Fatalf("Summarise: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) == 0 {
		t.Fatal("summariser made no request")
	}
	if strings.Contains(string(bodies[0]), `"temperature"`) {
		t.Errorf("summariser inherited the session temperature:\n%s", bodies[0])
	}
}
