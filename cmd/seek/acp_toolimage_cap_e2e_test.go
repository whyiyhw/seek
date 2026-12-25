package main

// c_ibzxbo acceptance ①/②, through the REAL binary: `seek acp` against a
// fake chat backend that answers the first request with a read call on a
// ~1.9 MB PNG and every later one with text. The card's frame must stay
// under the client's per-line ceiling (Paseo's createBoundedNdJsonStream
// fails the WHOLE stream on one oversized line) while the model still
// receives the stored asset in full.
//
//	① the live tool_call_update for the card decodes to a PNG/JPEG payload
//	  ≤ acpCardMaxDataBytes of base64, and the request the model got after
//	  it carries the ORIGINAL stored bytes.
//	② SEEK_ACP_LOG is on for the child, and the largest tool_call_update
//	  line in it is ≤ 300 KB (the field baseline was 1157786 B).
//
// Sandbox-only: httptest backend + temp SEEK_HOME/HOME, no keys, no
// network.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// bigNoisePNG writes an incompressible w×h PNG (~1.9 MB at 800×800) and
// returns its bytes.
func bigNoisePNG(t *testing.T, path string, w, h int) []byte {
	t.Helper()
	src := noisePNG(t, w, h)
	if err := os.WriteFile(path, src, 0o644); err != nil {
		t.Fatal(err)
	}
	return src
}

// recordingReadBackend behaves like readBatchBackend but also records
// every request body the model received.
func recordingReadBackend(t *testing.T, path string) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(body))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if !strings.Contains(string(body), `"role":"tool"`) {
			args, _ := json.Marshal(`{"path":` + strconv.Quote(path) + `}`)
			_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_0","type":"function","function":{"name":"read","arguments":`+string(args)+`}}]}}]}`+"\n\n"+
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"seen"}}]}`+"\n\n"+
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`+"\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), bodies...)
	}
}

// maxTraceCardFrame reads a SEEK_ACP_LOG file and returns the longest
// outgoing tool_call_update line, prefix stripped — the byte count a
// line-bounding client would weigh.
func maxTraceCardFrame(t *testing.T, path string) (int, int) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("SEEK_ACP_LOG: %v", err)
	}
	var maxLen, frames int
	for _, line := range strings.Split(string(b), "\n") {
		i := strings.Index(line, " >> ")
		if i < 0 {
			continue
		}
		payload := line[i+len(" >> "):]
		var m struct {
			Method string `json:"method"`
			Params struct {
				Update struct {
					SessionUpdate string `json:"sessionUpdate"`
				} `json:"update"`
			} `json:"params"`
		}
		if json.Unmarshal([]byte(payload), &m) != nil || m.Method != "session/update" ||
			m.Params.Update.SessionUpdate != "tool_call_update" {
			continue
		}
		frames++
		if len(payload) > maxLen {
			maxLen = len(payload)
		}
	}
	return maxLen, frames
}

func TestACPToolImageCapE2E_BigImageCardFrameAndModelBytes(t *testing.T) {
	workDir := t.TempDir()
	pngPath := filepath.Join(workDir, "shot.png")
	src := bigNoisePNG(t, pngPath, 800, 800)
	if len(src) <= 1<<20 || len(src) > 2<<20 {
		t.Fatalf("fixture is %d bytes; want the 1–2 MiB band imgfit passes through", len(src))
	}
	srv, bodies := recordingReadBackend(t, pngPath)
	trace := filepath.Join(workDir, "acp-trace.log")

	c := startACPChild(t, srv.URL, workDir, append(visionLaneEnv(srv.URL), "SEEK_ACP_LOG="+trace)...)
	sid := c.handshake(t, workDir)
	c.rpc(t, 3, "session/prompt", map[string]any{"sessionId": sid, "prompt": []map[string]string{{"type": "text", "text": "look"}}})
	cards := collectCards(t, c, "3")

	// ① the live card: one image item, payload under the display cap.
	imgs := lastContentImages(t, cards, "call_0")
	if len(imgs) != 1 {
		t.Fatalf("card shows %d images, want 1; stderr:\n%s", len(imgs), c.stderrText())
	}
	if len(imgs[0].data) > acpCardMaxDataBytes {
		t.Fatalf("card payload is %d bytes of base64, cap %d", len(imgs[0].data), acpCardMaxDataBytes)
	}
	if imgs[0].mime != "image/png" && imgs[0].mime != "image/jpeg" {
		t.Fatalf("card mimeType %q", imgs[0].mime)
	}
	raw, err := base64.StdEncoding.DecodeString(imgs[0].data)
	if err != nil {
		t.Fatalf("card payload is not base64: %v", err)
	}
	if _, _, err := image.Decode(bytes.NewReader(raw)); err != nil {
		t.Fatalf("card payload is not a decodable image: %v", err)
	}

	// The model's half is untouched: the request with the tool result carries
	// the ORIGINAL stored bytes, not the card copy.
	want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(src)
	var sawOriginal bool
	for _, b := range bodies() {
		if strings.Contains(b, want) {
			sawOriginal = true
		}
	}
	if !sawOriginal {
		t.Fatalf("no request carried the original %d-byte asset; the model side was altered (%d requests)", len(src), len(bodies()))
	}

	// ② the wire: every tool_call_update frame in the trace, ≤ 300 KB.
	maxFrame, frames := maxTraceCardFrame(t, trace)
	if frames == 0 {
		t.Fatalf("trace has no tool_call_update frame:\n%s", c.stderrText())
	}
	if maxFrame > acpCardFrameBudget {
		t.Fatalf("largest tool_call_update frame is %d bytes, budget %d (field baseline 1157786)", maxFrame, acpCardFrameBudget)
	}
}

// The replay half of the same budget: session/load in a fresh process
// rebuilds the card from the transcript, and that frame is capped too.
func TestACPToolImageCapE2E_ReplayFrameCapped(t *testing.T) {
	workDir := t.TempDir()
	pngPath := filepath.Join(workDir, "shot.png")
	bigNoisePNG(t, pngPath, 800, 800)
	srv := readBatchBackend(t, pngPath)

	c1 := startACPChild(t, srv.URL, workDir, visionLaneEnv(srv.URL)...)
	sid := c1.handshake(t, workDir)
	c1.rpc(t, 3, "session/prompt", map[string]any{"sessionId": sid, "prompt": []map[string]string{{"type": "text", "text": "look"}}})
	collectCards(t, c1, "3")

	trace := filepath.Join(workDir, "replay-trace.log")
	c2 := startACPChild(t, srv.URL, workDir, append(visionLaneEnv(srv.URL), "SEEK_ACP_LOG="+trace)...)
	c2.rpc(t, 1, "initialize", map[string]any{"protocolVersion": 1})
	c2.waitWhere(t, "initialize response", 60*time.Second, func(m map[string]json.RawMessage) bool { return rawEq(m["id"], "1") })
	c2.rpc(t, 2, "session/load", map[string]any{"sessionId": sid, "cwd": workDir, "mcpServers": []any{}})
	replay := collectCards(t, c2, "2")
	if imgs := lastContentImages(t, replay, "call_0"); len(imgs) != 1 || len(imgs[0].data) > acpCardMaxDataBytes {
		t.Fatalf("replayed card image: %d items, %d bytes (cap %d)", len(imgs), len(imgs[0].data), acpCardMaxDataBytes)
	}
	if maxFrame, frames := maxTraceCardFrame(t, trace); frames == 0 || maxFrame > acpCardFrameBudget {
		t.Fatalf("replay frames = %d, largest %d bytes (budget %d)", frames, maxFrame, acpCardFrameBudget)
	}
}
