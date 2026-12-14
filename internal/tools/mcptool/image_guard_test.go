package mcptool

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/mcp"
)

func testPNG(t *testing.T) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+3] = 255, 255
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func imageBlock(t *testing.T, data []byte) mcp.ContentBlock {
	t.Helper()
	return mcp.ContentBlock{Type: "image", Data: base64.StdEncoding.EncodeToString(data), MimeType: "image/png"}
}

// An MCP image content block reaches the read-vision sink as a fitted
// ImageCandidate; the tool's text result is byte-identical to text-only.
func TestBridge_ImageBlockOfferedToSink(t *testing.T) {
	def := mcp.ToolDef{Name: "camera", InputSchema: json.RawMessage(`{"type":"object"}`)}
	bridge := newBridgeClient(t, def, "dsh_cua__camera", func(_ string, _ map[string]any) mcp.CallToolResult {
		return mcp.CallToolResult{Content: []mcp.ContentBlock{
			{Type: "text", Text: "shot taken"},
			imageBlock(t, testPNG(t)),
		}}
	})
	var got []tools.ImageCandidate
	ctx := tools.WithImageSink(context.Background(), &tools.ImageSink{Put: func(c tools.ImageCandidate) { got = append(got, c) }})
	text, err := bridge.Execute(ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if text != "shot taken" {
		t.Errorf("text = %q, want text blocks only", text)
	}
	if len(got) != 1 {
		t.Fatalf("candidates = %d, want 1", len(got))
	}
	c := got[0]
	if c.Path != "mcp:test-server/camera" || c.Reason != "" ||
		c.Width != 2 || c.Height != 2 || c.OrigW != 2 || c.OrigH != 2 ||
		c.Ext != ".png" || len(c.Data) == 0 {
		t.Errorf("candidate = %+v", c)
	}
}

// No sink (viewing off): image blocks are ignored exactly as before —
// the result text does not change and no panic.
func TestBridge_NoSinkKeepsOldBytes(t *testing.T) {
	def := mcp.ToolDef{Name: "camera", InputSchema: json.RawMessage(`{"type":"object"}`)}
	bridge := newBridgeClient(t, def, "srv__camera", func(_ string, _ map[string]any) mcp.CallToolResult {
		return mcp.CallToolResult{Content: []mcp.ContentBlock{
			{Type: "text", Text: "plain"},
			imageBlock(t, testPNG(t)),
		}}
	})
	text, err := bridge.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil || text != "plain" {
		t.Fatalf("Execute = %q, %v", text, err)
	}
	// Image-only without a sink stays the historical "(empty response)".
	imgOnly := newBridgeClient(t, def, "srv__camera", func(_ string, _ map[string]any) mcp.CallToolResult {
		return mcp.CallToolResult{Content: []mcp.ContentBlock{imageBlock(t, testPNG(t))}}
	})
	text, err = imgOnly.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil || !strings.Contains(text, "empty response") {
		t.Fatalf("image-only no-sink = %q, %v", text, err)
	}
}

// A declined sink skips decoding and records the agent's reason; bad
// blocks become readable not-attached reasons instead of errors.
func TestBridge_ImageDeclineAndBadBlocks(t *testing.T) {
	def := mcp.ToolDef{Name: "camera", InputSchema: json.RawMessage(`{"type":"object"}`)}
	cases := []struct {
		name     string
		decline  string
		block    mcp.ContentBlock
		wantSub  string
		wantData bool
	}{
		{"decline", "the current model cannot view images", imageBlock(t, testPNG(t)), "the current model cannot view images", false},
		{"no data", "", mcp.ContentBlock{Type: "image", MimeType: "image/png"}, "no data", false},
		{"bad base64", "", mcp.ContentBlock{Type: "image", Data: "!!!not-base64", MimeType: "image/png"}, "could not be decoded", false},
		{"not an image", "", mcp.ContentBlock{Type: "image", Data: base64.StdEncoding.EncodeToString([]byte("hello")), MimeType: "image/png"}, "unsupported image format", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bridge := newBridgeClient(t, def, "srv__camera", func(_ string, _ map[string]any) mcp.CallToolResult {
				return mcp.CallToolResult{Content: []mcp.ContentBlock{{Type: "text", Text: "x"}, tc.block}}
			})
			var got []tools.ImageCandidate
			ctx := tools.WithImageSink(context.Background(), &tools.ImageSink{Decline: tc.decline, Put: func(c tools.ImageCandidate) { got = append(got, c) }})
			if _, err := bridge.Execute(ctx, json.RawMessage(`{}`)); err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if len(got) != 1 || !strings.Contains(got[0].Reason, tc.wantSub) || (len(got[0].Data) > 0) != tc.wantData {
				t.Fatalf("candidate = %+v, want reason containing %q", got, tc.wantSub)
			}
		})
	}
}

// Guarded server: mutating tools go through KindMCP (ask under PrefAsk,
// deny in plan-analyze), readOnlyHint tools pass without asking.
func TestBridge_GuardGate(t *testing.T) {
	pol, err := permission.New(t.TempDir(), permission.PrefAsk)
	if err != nil {
		t.Fatal(err)
	}
	var askCalls int
	var lastAction permission.Action
	allow := false
	pol.SetAskFn(func(a permission.Action) bool { askCalls++; lastAction = a; return allow })

	mutating := mcp.ToolDef{Name: "run", InputSchema: json.RawMessage(`{"type":"object"}`)}
	readOnly := mcp.ToolDef{Name: "ref", InputSchema: json.RawMessage(`{"type":"object"}`),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: boolRef(true)}}
	calls := 0
	callFn := func(_ string, _ map[string]any) mcp.CallToolResult {
		calls++
		return mcp.CallToolResult{Content: []mcp.ContentBlock{{Type: "text", Text: "ran"}}}
	}
	mut := newBridgeClient(t, mutating, "dsh_cua__cua_run_code", callFn)
	mut.guard = pol
	ro := newBridgeClient(t, readOnly, "dsh_cua__cua_get_api_reference", callFn)
	ro.guard = pol

	// Ask → user declines → denied, server never called.
	if _, err := mut.Execute(context.Background(), json.RawMessage(`{}`)); !errors.Is(err, permission.ErrDenied) {
		t.Fatalf("declined guard err = %v, want ErrDenied", err)
	}
	if calls != 0 || askCalls != 1 {
		t.Fatalf("calls=%d askCalls=%d, want 0/1", calls, askCalls)
	}
	if lastAction.Kind != permission.KindMCP || lastAction.Display.MCPServer != "test-server" ||
		lastAction.Display.MCPTool != "dsh_cua__cua_run_code" || lastAction.ReadOnly {
		t.Errorf("guard action = %+v", lastAction)
	}

	// Ask → user approves → runs.
	allow = true
	if _, err := mut.Execute(context.Background(), json.RawMessage(`{}`)); err != nil {
		t.Fatalf("approved guard: %v", err)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}

	// readOnlyHint → no ask.
	if _, err := ro.Execute(context.Background(), json.RawMessage(`{}`)); err != nil {
		t.Fatalf("readOnlyHint tool denied: %v", err)
	}
	if askCalls != 2 {
		t.Errorf("readOnlyHint consulted askFn (%d total)", askCalls)
	}

	// plan-analyze: mutating denied without asking; read-only allowed.
	pol.SetWorkflow(permission.WorkflowPlanAnalyze)
	pol.SetAskFn(func(permission.Action) bool { t.Fatal("plan-analyze must not ask"); return false })
	if _, err := mut.Execute(context.Background(), json.RawMessage(`{}`)); !errors.Is(err, permission.ErrDenied) {
		t.Fatalf("plan-analyze mutating err = %v, want ErrDenied", err)
	}
	if _, err := ro.Execute(context.Background(), json.RawMessage(`{}`)); err != nil {
		t.Fatalf("plan-analyze read-only: %v", err)
	}
}

func boolRef(b bool) *bool { return &b }

// LoadServers threads Guard+Policy onto every bridge of the server and
// leaves unguarded servers untouched.
func TestLoadServers_GuardWiring(t *testing.T) {
	defs := map[string][]mcp.ToolDef{
		"ok:cua":   {{Name: "run", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		"ok:plain": {{Name: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)}},
		"ok:nopol": {{Name: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)}},
	}
	pol, err := permission.New(t.TempDir(), permission.PrefAsk)
	if err != nil {
		t.Fatal(err)
	}
	cfg := map[string]ServerConfig{
		"cua":   {Command: "ok:cua", Guard: true, Policy: pol},
		"plain": {Command: "ok:plain"},
		"nopol": {Command: "ok:nopol", Guard: true}, // guard without policy stays unguarded (tests only)
	}
	lr := loadServers(context.Background(), cfg, freshExisting(nil), fakeConnect(t, defs))
	if len(lr.Errors) != 0 || len(lr.Bridges) != 3 {
		t.Fatalf("load: bridges=%d errors=%v", len(lr.Bridges), lr.Errors)
	}
	for _, b := range lr.Bridges {
		switch {
		case strings.HasPrefix(b.Name(), "cua__"):
			if b.guard != pol {
				t.Errorf("%s: guard not wired", b.Name())
			}
		case strings.HasPrefix(b.Name(), "plain__"), strings.HasPrefix(b.Name(), "nopol__"):
			if b.guard != nil {
				t.Errorf("%s: unguarded server got a guard", b.Name())
			}
		}
	}
}

// --- agent integration: MCP image block → attached user image message ---

type testStore struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (s *testStore) Put(ext string, data []byte) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string][]byte{}
	}
	name := fmt.Sprintf("asset-%d%s", len(s.m)+1, ext)
	s.m[name] = append([]byte(nil), data...)
	return name, nil
}

func (s *testStore) Size(asset string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.m[asset]
	if !ok {
		return 0, os.ErrNotExist
	}
	return int64(len(d)), nil
}

func scriptedDeepSeek(t *testing.T) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		mu.Lock()
		n++
		call := n
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if call == 1 {
			io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"dsh_cua__cua_run_code","arguments":"{}"}}]}}]}`+"\n\n"+
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`+"\n\n"+
				`data: [DONE]`+"\n\n")
			return
		}
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"done"}}]}`+"\n\n"+
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n"+
			`data: [DONE]`+"\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runVisionAgent(t *testing.T, model string, bridge *Bridge) []deepseek.Message {
	t.Helper()
	srv := scriptedDeepSeek(t)
	reg := tools.New().Add(bridge)
	ag, err := agent.New(agent.Config{
		Client:         deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:          model,
		Tools:          reg,
		MaxTurns:       4,
		ImageLoader:    func(asset string) (string, error) { return "data:image/png;base64," + asset, nil },
		ToolImages:     true,
		ToolImageStore: &testStore{},
	})
	if err != nil {
		t.Fatal(err)
	}
	for ev := range ag.Prompt(context.Background(), "take a screenshot") {
		if e, ok := ev.(agent.ErrorEvent); ok {
			t.Fatalf("agent error: %v", e.Err)
		}
	}
	return ag.Messages()
}

func TestMCPImage_AgentAttachesUserMessage(t *testing.T) {
	def := mcp.ToolDef{Name: "cua_run_code", InputSchema: json.RawMessage(`{"type":"object"}`)}
	bridge := newBridgeClient(t, def, "dsh_cua__cua_run_code", func(_ string, _ map[string]any) mcp.CallToolResult {
		return mcp.CallToolResult{Content: []mcp.ContentBlock{
			{Type: "text", Text: "clicked"},
			imageBlock(t, testPNG(t)),
		}}
	})
	h := runVisionAgent(t, deepseek.ModelV41Flash, bridge)
	// user, assistant(tool_call), tool, user(image), assistant
	if len(h) != 5 {
		t.Fatalf("history len %d: %+v", len(h), h)
	}
	if !strings.HasSuffix(h[2].Content, "\n[image attached in the next message · 2x2]") {
		t.Errorf("tool result = %q", h[2].Content)
	}
	img := h[3]
	if !agent.IsToolImageMessage(img) || len(img.Images) != 1 {
		t.Fatalf("image message = %+v", img)
	}
	want := "[image: mcp:test-server/cua_run_code — from dsh_cua__cua_run_code call_1, attached natively · 2x2 · "
	if !strings.HasPrefix(img.Content, want) {
		t.Errorf("marker = %q, want prefix %q", img.Content, want)
	}
	if ids := agent.ToolImageCallIDs(img); len(ids) != 1 || ids[0] != "call_1" {
		t.Errorf("ToolImageCallIDs = %v", ids)
	}
}

func TestMCPImage_NonVisionModelDeclines(t *testing.T) {
	def := mcp.ToolDef{Name: "cua_run_code", InputSchema: json.RawMessage(`{"type":"object"}`)}
	bridge := newBridgeClient(t, def, "dsh_cua__cua_run_code", func(_ string, _ map[string]any) mcp.CallToolResult {
		return mcp.CallToolResult{Content: []mcp.ContentBlock{{Type: "text", Text: "clicked"}, imageBlock(t, testPNG(t))}}
	})
	h := runVisionAgent(t, "deepseek-v4-pro", bridge)
	if len(h) != 4 {
		t.Fatalf("non-vision history len %d: %+v", len(h), h)
	}
	if !strings.HasSuffix(h[2].Content, "\n[image not attached: the current model cannot view images]") {
		t.Errorf("tool result = %q", h[2].Content)
	}
}
