package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/internal/tools/read"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// --- fakes -----------------------------------------------------------------

type call struct{ id, name, args string }

// scriptServer answers request n with turns[n] (the last one repeats) and
// records every request body.
type scriptServer struct {
	*httptest.Server
	mu     sync.Mutex
	bodies [][]byte
}

func newScriptServer(t *testing.T, turns ...string) *scriptServer {
	t.Helper()
	s := &scriptServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		n := len(s.bodies)
		s.bodies = append(s.bodies, b)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, turns[min(n, len(turns)-1)])
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *scriptServer) body(i int) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bodies[i]
}

// count is how many requests reached the server so far.
func (s *scriptServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

func toolCallsSSE(calls ...call) string {
	var tcs []string
	for i, c := range calls {
		args, _ := json.Marshal(c.args)
		tcs = append(tcs, fmt.Sprintf(`{"index":%d,"id":%q,"type":"function","function":{"name":%q,"arguments":%s}}`, i, c.id, c.name, args))
	}
	return `data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[` + strings.Join(tcs, ",") + `]}}]}` + "\n\n" +
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}` + "\n\ndata: [DONE]\n\n"
}

func textSSE(text string) string {
	return fmt.Sprintf(`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":%q}}]}`, text) + "\n\n" +
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"
}

// imgTool stands in for read: read-only, offers the candidate configured
// for its path to whatever sink the ctx carries, returns a fixed line.
type imgTool struct {
	name    string
	cands   map[string]tools.ImageCandidate
	jitter  bool
	fail    map[string]bool
	mu      sync.Mutex
	sawSink []bool
}

func (t *imgTool) Name() string            { return t.name }
func (t *imgTool) Description() string     { return "img" }
func (t *imgTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t *imgTool) ReadOnly() bool          { return true }
func (t *imgTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var a struct{ Path string }
	_ = json.Unmarshal(raw, &a)
	if t.jitter {
		time.Sleep(time.Duration(rand.IntN(3)) * time.Millisecond)
	}
	sink := tools.ImageSinkFrom(ctx)
	t.mu.Lock()
	t.sawSink = append(t.sawSink, sink != nil)
	t.mu.Unlock()
	if c, ok := t.cands[a.Path]; ok && sink != nil {
		c.Path = a.Path
		if sink.Decline != "" {
			c = tools.ImageCandidate{Path: a.Path, Reason: sink.Decline}
		}
		sink.Put(c)
	}
	if t.fail[a.Path] {
		return "", errors.New("boom")
	}
	return a.Path + ": PNG image — read returns text only; the pixels are not shown.", nil
}

type memStore struct {
	mu    sync.Mutex
	sizes map[string]int64
	err   error
}

func (s *memStore) Put(ext string, data []byte) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:6]) + ext
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sizes == nil {
		s.sizes = map[string]int64{}
	}
	s.sizes[name] = int64(len(data))
	return name, nil
}

func (s *memStore) Size(asset string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.sizes[asset]
	if !ok {
		return 0, os.ErrNotExist
	}
	return n, nil
}

func tinyPNG(t *testing.T) []byte {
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

func cand(w, h int, payload string) tools.ImageCandidate {
	return tools.ImageCandidate{Data: []byte(payload), Ext: ".png", Width: w, Height: h, OrigW: w, OrigH: h}
}

func loader(asset string) (string, error) { return "data:image/png;base64," + asset, nil }

func readArgs(p string) string { b, _ := json.Marshal(map[string]string{"path": p}); return string(b) }

// imgAgent builds a vision-model agent over srv with the given tools.
func imgAgent(t *testing.T, srv *scriptServer, store ToolImageStore, ts ...tools.Tool) *Agent {
	t.Helper()
	reg := tools.New()
	for _, tl := range ts {
		reg.Add(tl)
	}
	ag, err := New(Config{
		Client:         deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:          deepseek.ModelV41Flash,
		Tools:          reg,
		MaxTurns:       6,
		ImageLoader:    loader,
		ToolImages:     true,
		ToolImageStore: store,
	})
	if err != nil {
		t.Fatal(err)
	}
	return ag
}

type run struct {
	events []Event
	errs   []error
}

func runPrompt(ctx context.Context, ag *Agent, text string) run {
	var r run
	for ev := range ag.Prompt(ctx, text) {
		r.events = append(r.events, ev)
		if e, ok := ev.(ErrorEvent); ok {
			r.errs = append(r.errs, e.Err)
		}
	}
	return r
}

type wireMsg struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content"`
	ToolCallID string          `json:"tool_call_id"`
}

func wireMessages(t *testing.T, body []byte) []json.RawMessage {
	t.Helper()
	var b struct {
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(body, &b); err != nil {
		t.Fatal(err)
	}
	return b.Messages
}

// --- tests -----------------------------------------------------------------

// Three calls in one batch (image, plain, image): one user message after
// the tool messages, images in CALL order, status lines on the image
// results only, the event before the batch's MessageStarts, the image only
// on the user message on the wire, and request N+1 extending request N.
func TestToolImages_BatchAttachesInCallOrder(t *testing.T) {
	srv := newScriptServer(t,
		toolCallsSSE(call{"c1", "read", readArgs("/a.png")}, call{"c2", "read", readArgs("/b.txt")}, call{"c3", "read", readArgs("/c.png")}),
		textSSE("two images"))
	tool := &imgTool{name: "read", jitter: true, cands: map[string]tools.ImageCandidate{
		"/a.png": cand(10, 20, "AAAA"), "/c.png": {Data: []byte("CC"), Ext: ".jpg", Width: 1568, Height: 784, OrigW: 3136, OrigH: 1568},
	}}
	store := &memStore{}
	ag := imgAgent(t, srv, store, tool)
	r := runPrompt(context.Background(), ag, "look")
	if len(r.errs) > 0 {
		t.Fatal(r.errs)
	}
	h := ag.Messages()
	// system-less: user, assistant, tool×3, user(image), assistant
	if len(h) != 7 {
		t.Fatalf("history len %d: %+v", len(h), h)
	}
	if want := "\n[image attached in the next message · 10x20]"; !strings.HasSuffix(h[2].Content, want) {
		t.Errorf("tool 1 = %q", h[2].Content)
	}
	if strings.Contains(h[3].Content, "[image") {
		t.Errorf("plain result got a status line: %q", h[3].Content)
	}
	if want := "\n[image attached in the next message · 1568x784 · downscaled from 3136x1568]"; !strings.HasSuffix(h[4].Content, want) {
		t.Errorf("tool 3 = %q", h[4].Content)
	}
	img := h[5]
	if !IsToolImageMessage(img) || len(img.Images) != 2 {
		t.Fatalf("image message %+v", img)
	}
	wantContent := "[image: /a.png — from read c1, attached natively · 10x20 · 4 bytes]\n[image: /c.png — from read c3, attached natively · 1568x784 · 2 bytes]"
	if img.Content != wantContent {
		t.Errorf("markers:\n%q\nwant\n%q", img.Content, wantContent)
	}
	if !strings.HasSuffix(img.Images[0].Asset, ".png") || !strings.HasSuffix(img.Images[1].Asset, ".jpg") {
		t.Errorf("order/assets %+v", img.Images)
	}
	// The writer's markers read back to the calls in Images order — the
	// pairing ACP session/load rebuilds tool-card images from.
	if ids := ToolImageCallIDs(img); len(ids) != 2 || ids[0] != "c1" || ids[1] != "c3" {
		t.Errorf("ToolImageCallIDs = %q, want [c1 c3]", ids)
	}
	for _, m := range h {
		if m.Role == deepseek.RoleTool && len(m.Images) > 0 {
			t.Fatal("a tool message carries images")
		}
	}
	// Events: two verdicts, both before the first tool MessageStart.
	var verdicts int
	for _, ev := range r.events {
		switch e := ev.(type) {
		case ToolImageAttached:
			verdicts++
			if !e.Attached || e.Asset == "" {
				t.Errorf("verdict %+v", e)
			}
		case MessageStart:
			if e.Message.Role == deepseek.RoleTool && verdicts != 2 {
				t.Errorf("tool MessageStart before the verdicts (%d)", verdicts)
			}
		}
	}
	if verdicts != 2 {
		t.Errorf("verdicts = %d", verdicts)
	}
	// Wire: request 2 holds request 1's messages as a strict prefix; only
	// the user message carries array content with image_url.
	m1, m2 := wireMessages(t, srv.body(0)), wireMessages(t, srv.body(1))
	for i := range m1 {
		if !bytes.Equal(m1[i], m2[i]) {
			t.Fatalf("message %d changed between requests:\n%s\n%s", i, m1[i], m2[i])
		}
	}
	for _, raw := range m2 {
		var m wireMsg
		_ = json.Unmarshal(raw, &m)
		isArray := bytes.HasPrefix(m.Content, []byte("["))
		if isArray != (m.Role == deepseek.RoleUser && bytes.Contains(m.Content, []byte("image_url"))) || (isArray && m.Role != deepseek.RoleUser) {
			t.Errorf("unexpected wire shape for %s: %s", m.Role, m.Content)
		}
	}
	if !bytes.Contains(m2[len(m2)-1], []byte(`"image_url"`)) {
		t.Errorf("last wire message lacks the image: %s", m2[len(m2)-1])
	}
}

// The real read tool through the agent, plus the hard rule: a session that
// reads no image sends byte-identical requests with the feature on or off.
func TestToolImages_RealReadAndTextOnlyBytesUnchanged(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pol, err := permission.New(dir, permission.PrefDeny)
	if err != nil {
		t.Fatal(err)
	}
	bodies := func(on bool) [][]byte {
		srv := newScriptServer(t, toolCallsSSE(call{"c1", "read", readArgs(filepath.Join(dir, "a.txt"))}), textSSE("ok"))
		ag := imgAgent(t, srv, &memStore{}, read.New(pol))
		ag.cfg.ToolImages = on
		if r := runPrompt(context.Background(), ag, "read it"); len(r.errs) > 0 {
			t.Fatal(r.errs)
		}
		return [][]byte{srv.body(0), srv.body(1)}
	}
	on, off := bodies(true), bodies(false)
	for i := range on {
		if !bytes.Equal(on[i], off[i]) {
			t.Fatalf("request %d differs with read-vision on:\n%s\n%s", i, on[i], off[i])
		}
	}
	// And a real PNG through the real read tool attaches.
	pngPath := filepath.Join(dir, "red.png")
	if err := os.WriteFile(pngPath, tinyPNG(t), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := newScriptServer(t, toolCallsSSE(call{"c1", "read", readArgs(pngPath)}), textSSE("red"))
	ag := imgAgent(t, srv, &memStore{}, read.New(pol))
	runPrompt(context.Background(), ag, "colour?")
	h := ag.Messages()
	if !IsToolImageMessage(h[len(h)-2]) || !strings.HasSuffix(h[len(h)-3].Content, "[image attached in the next message · 2x2]") {
		t.Fatalf("real read: %q / %q", h[len(h)-3].Content, h[len(h)-2].Content)
	}
}

// Feature off: tools see NO sink — even when an outer agent's sink rides
// the ctx (the subagent case) — and results stay untouched.
func TestToolImages_OffClearsOuterSink(t *testing.T) {
	srv := newScriptServer(t, toolCallsSSE(call{"c1", "read", readArgs("/a.png")}), textSSE("ok"))
	tool := &imgTool{name: "read", cands: map[string]tools.ImageCandidate{"/a.png": cand(1, 1, "x")}}
	ag := imgAgent(t, srv, &memStore{}, tool)
	ag.cfg.ToolImages = false
	var outer []tools.ImageCandidate
	ctx := tools.WithImageSink(context.Background(), &tools.ImageSink{Put: func(c tools.ImageCandidate) { outer = append(outer, c) }})
	runPrompt(ctx, ag, "x")
	if len(outer) != 0 || len(tool.sawSink) != 1 || tool.sawSink[0] {
		t.Fatalf("outer sink leaked: outer=%d saw=%v", len(outer), tool.sawSink)
	}
	h := ag.Messages()
	if strings.Contains(h[2].Content, "[image") || len(h) != 4 {
		t.Fatalf("history %+v", h)
	}
}

// Non-vision model and missing loader/store: a clear status line, no
// image message. /model back to a vision model attaches again; /model to
// a non-vision model later strips the image on the wire but keeps the
// marker text.
func TestToolImages_CapabilityGateAndModelSwitch(t *testing.T) {
	srv := newScriptServer(t,
		toolCallsSSE(call{"c1", "read", readArgs("/a.png")}), textSSE("can't see"),
		toolCallsSSE(call{"c2", "read", readArgs("/a.png")}), textSSE("red"),
		textSSE("still here"))
	tool := &imgTool{name: "read", cands: map[string]tools.ImageCandidate{"/a.png": cand(4, 4, "PNG!")}}
	ag := imgAgent(t, srv, &memStore{}, tool)
	ag.SetModel("deepseek-v4-pro") // not in the vision table
	runPrompt(context.Background(), ag, "1")
	h := ag.Messages()
	if !strings.HasSuffix(h[2].Content, "\n[image not attached: the current model cannot view images]") || len(h) != 4 {
		t.Fatalf("non-vision: %+v", h)
	}
	ag.SetModel(deepseek.ModelV41Flash)
	runPrompt(context.Background(), ag, "2")
	h = ag.Messages()
	if !IsToolImageMessage(h[len(h)-2]) {
		t.Fatalf("vision model did not attach: %+v", h[len(h)-2])
	}
	ag.SetModel("deepseek-v4-pro")
	runPrompt(context.Background(), ag, "3")
	last := srv.body(len(srv.bodies) - 1)
	if bytes.Contains(last, []byte("image_url")) || !bytes.Contains(last, []byte(`from read c2, attached natively`)) {
		t.Fatalf("non-vision request must strip the image but keep the marker: %s", last)
	}

	// Missing store.
	srv2 := newScriptServer(t, toolCallsSSE(call{"c1", "read", readArgs("/a.png")}), textSSE("ok"))
	ag2 := imgAgent(t, srv2, nil, tool)
	runPrompt(context.Background(), ag2, "x")
	if h := ag2.Messages(); !strings.HasSuffix(h[2].Content, "[image not attached: this session has no image store]") {
		t.Fatalf("no store: %q", h[2].Content)
	}
}

// Five images in one concurrent batch: always the FIRST FOUR in call
// order, whatever order the goroutines finish in.
func TestToolImages_BatchLimitDeterministic(t *testing.T) {
	cands := map[string]tools.ImageCandidate{}
	var calls []call
	for i := 1; i <= 5; i++ {
		p := fmt.Sprintf("/%d.png", i)
		cands[p] = cand(i, i, strings.Repeat("x", i))
		calls = append(calls, call{fmt.Sprintf("c%d", i), "read", readArgs(p)})
	}
	for rep := 0; rep < 25; rep++ {
		srv := newScriptServer(t, toolCallsSSE(calls...), textSSE("ok"))
		ag := imgAgent(t, srv, &memStore{}, &imgTool{name: "read", jitter: true, cands: cands})
		runPrompt(context.Background(), ag, "x")
		h := ag.Messages()
		img := h[7]
		if len(img.Images) != 4 || !strings.Contains(img.Content, "/1.png") || strings.Contains(img.Content, "/5.png") {
			t.Fatalf("rep %d: %+v", rep, img)
		}
		if !strings.HasSuffix(h[6].Content, "[image not attached: per-turn limit (4) reached — read the rest next turn]") {
			t.Fatalf("rep %d: 5th = %q", rep, h[6].Content)
		}
	}
}

// The session budget is folded from the transcript, human images
// included: 19 prior images leave room for exactly one more; a byte
// budget overflow refuses too.
func TestToolImages_SessionBudgetFoldedFromHistory(t *testing.T) {
	store := &memStore{}
	var prior []deepseek.Message
	for i := 0; i < 19; i++ {
		asset, _ := store.Put(".png", []byte(fmt.Sprintf("human-%d", i)))
		prior = append(prior, deepseek.Message{Role: deepseek.RoleUser, Content: "[image: h — attached natively]", Images: []deepseek.ImagePart{{Asset: asset}}},
			deepseek.Message{Role: deepseek.RoleAssistant, Content: "ok"})
	}
	srv := newScriptServer(t, toolCallsSSE(call{"c1", "read", readArgs("/a.png")}, call{"c2", "read", readArgs("/b.png")}), textSSE("ok"))
	tool := &imgTool{name: "read", cands: map[string]tools.ImageCandidate{"/a.png": cand(1, 1, "a"), "/b.png": cand(1, 1, "b")}}
	reg := tools.New().Add(tool)
	ag, err := New(Config{Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)), Model: deepseek.ModelV41Flash,
		Tools: reg, ImageLoader: loader, ToolImages: true, ToolImageStore: store, InitialMessages: prior})
	if err != nil {
		t.Fatal(err)
	}
	runPrompt(context.Background(), ag, "x")
	h := ag.Messages()
	n := len(h)
	if !strings.HasSuffix(h[n-4].Content, "[image attached in the next message · 1x1]") ||
		!strings.HasSuffix(h[n-3].Content, "[image not attached: session image budget exhausted — /compact or start a new session]") ||
		len(h[n-2].Images) != 1 {
		t.Fatalf("budget:\n%q\n%q\n%+v", h[n-4].Content, h[n-3].Content, h[n-2])
	}

	// Bytes: one prior image near the cap.
	big := &memStore{}
	asset, _ := big.Put(".png", []byte("seed"))
	big.sizes[asset] = maxSessionImageBytes
	srv2 := newScriptServer(t, toolCallsSSE(call{"c1", "read", readArgs("/a.png")}), textSSE("ok"))
	ag2, _ := New(Config{Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv2.URL)), Model: deepseek.ModelV41Flash,
		Tools: reg, ImageLoader: loader, ToolImages: true, ToolImageStore: big,
		InitialMessages: []deepseek.Message{{Role: deepseek.RoleUser, Content: "[image: h — attached natively]", Images: []deepseek.ImagePart{{Asset: asset}}}, {Role: deepseek.RoleAssistant, Content: "ok"}}})
	runPrompt(context.Background(), ag2, "x")
	if h := ag2.Messages(); !strings.Contains(h[len(h)-2].Content, "session image budget exhausted") {
		t.Fatalf("byte budget: %q", h[len(h)-2].Content)
	}
}

// A store failure and a failed call: no attachment, the store error is the
// reason, the failed call's result is its error text only.
func TestToolImages_StoreFailureAndToolError(t *testing.T) {
	srv := newScriptServer(t, toolCallsSSE(call{"c1", "read", readArgs("/a.png")}, call{"c2", "read", readArgs("/bad.png")}), textSSE("ok"))
	tool := &imgTool{name: "read", cands: map[string]tools.ImageCandidate{"/a.png": cand(1, 1, "a"), "/bad.png": cand(1, 1, "b")},
		fail: map[string]bool{"/bad.png": true}}
	ag := imgAgent(t, srv, &memStore{err: errors.New("disk full")}, tool)
	runPrompt(context.Background(), ag, "x")
	h := ag.Messages()
	if !strings.HasSuffix(h[2].Content, "[image not attached: could not store the image: disk full]") {
		t.Errorf("store failure: %q", h[2].Content)
	}
	if h[3].Content != ToolErrorPrefix+"boom" {
		t.Errorf("failed call: %q", h[3].Content)
	}
	if len(h) != 5 {
		t.Errorf("no image message expected: %+v", h)
	}
}

// Esc mid-batch: whatever landed, the history is consistent — every
// "attached" status line is followed by the image message, no orphan
// tool calls, and a follow-up request is legal.
func TestToolImages_CancelMidBatchKeepsHistoryConsistent(t *testing.T) {
	for rep := 0; rep < 10; rep++ {
		srv := newScriptServer(t, toolCallsSSE(call{"c1", "read", readArgs("/a.png")}, call{"c2", "slow_read", "{}"}, call{"c3", "read", readArgs("/b.png")}), textSSE("ok"))
		tool := &imgTool{name: "read", jitter: true, cands: map[string]tools.ImageCandidate{"/a.png": cand(1, 1, "a"), "/b.png": cand(2, 2, "b")}}
		slow := &slowReadTool{latency: time.Second}
		ag := imgAgent(t, srv, &memStore{}, tool, slow)
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			for slow.called.Load() == 0 {
				time.Sleep(time.Millisecond)
			}
			cancel()
		}()
		runPrompt(ctx, ag, "x")
		h := ag.Messages()
		assertNoOrphanToolCalls(t, h)
		for i, m := range h {
			if m.Role == deepseek.RoleTool && strings.Contains(m.Content, "[image attached in the next message") {
				j := i
				for j < len(h) && h[j].Role == deepseek.RoleTool {
					j++
				}
				if j >= len(h) || !IsToolImageMessage(h[j]) {
					t.Fatalf("rep %d: status promises an image the history lacks: %+v", rep, h)
				}
			}
		}
		// The next request after the cancel is well-formed.
		if r := runPrompt(context.Background(), ag, "again"); len(r.errs) > 0 {
			t.Fatalf("follow-up after cancel: %v", r.errs)
		}
	}
}

// Resume: the image message round-trips through the session JSON shape
// (Asset only, plain-string content), is recognised afterwards, and its
// image counts against the budget of the resumed agent.
func TestToolImages_ResumeRoundTrip(t *testing.T) {
	srv := newScriptServer(t, toolCallsSSE(call{"c1", "read", readArgs("/a.png")}), textSSE("ok"), textSSE("again"))
	store := &memStore{}
	tool := &imgTool{name: "read", cands: map[string]tools.ImageCandidate{"/a.png": cand(3, 3, "abc")}}
	ag := imgAgent(t, srv, store, tool)
	runPrompt(context.Background(), ag, "x")
	raw, err := json.Marshal(ag.Messages())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("data:image")) {
		t.Fatal("session form leaked a data URL")
	}
	var back []deepseek.Message
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	ag2, _ := New(Config{Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)), Model: deepseek.ModelV41Flash,
		ImageLoader: loader, ToolImages: true, ToolImageStore: store, InitialMessages: back})
	if n, b := ag2.historyImageBudget(); n != 1 || b != 3 {
		t.Fatalf("resumed budget = %d images / %d bytes", n, b)
	}
	runPrompt(context.Background(), ag2, "what colour was it")
	if last := srv.body(len(srv.bodies) - 1); !bytes.Contains(last, []byte(`"image_url"`)) {
		t.Fatalf("resumed request lost the image: %s", last)
	}
}

func TestIsToolImageMessage(t *testing.T) {
	for _, tc := range []struct {
		m    deepseek.Message
		want bool
	}{
		{deepseek.Message{Role: "user", Content: "[image: /a.png — from read call_1, attached natively · 1x1 · 3 bytes]"}, true},
		{deepseek.Message{Role: "user", Content: "[image: /a.png — from read call_1, attached natively · 1x1 · 3 bytes]\n[image: /b.png — from read call_2, attached natively · 2 bytes]\n\n[Mode: yolo]"}, true},
		{deepseek.Message{Role: "user", Content: "[image: shot.png — attached natively · 1x1 · 3 bytes]"}, false}, // human attachment
		{deepseek.Message{Role: "user", Content: "look at [image: x — from read c, attached natively]"}, false},
		{deepseek.Message{Role: "tool", Content: "[image: /a.png — from read call_1, attached natively]"}, false},
		{deepseek.Message{Role: "user", Content: "continue"}, false},
	} {
		if got := IsToolImageMessage(tc.m); got != tc.want {
			t.Errorf("%q: got %v", tc.m.Content, got)
		}
	}
}

// Marker → call id, one slot per marker line (positions stay aligned with
// Images even when a marker is unreadable).
func TestToolImageCallIDs(t *testing.T) {
	for _, tc := range []struct {
		content string
		want    []string
	}{
		{"[image: /a.png — from read call_1, attached natively · 1x1 · 3 bytes]", []string{"call_1"}},
		{"[image: /a.png — from read call_1, attached natively · 1x1 · 3 bytes]\n[image: /b.png — from read toolu_2, attached natively · 2 bytes]\n\n[Mode: yolo]", []string{"call_1", "toolu_2"}},
		// A path that itself contains the infix cannot shift the id.
		{"[image: /x — from y/a.png — from read c9, attached natively · 3 bytes]", []string{"c9"}},
		// Unreadable second marker keeps its (empty) slot.
		{"[image: /a.png — from read c1, attached natively]\n[image: /b.png — from read, attached natively]", []string{"c1", ""}},
		{"[image: shot.png — attached natively · 1x1 · 3 bytes]", nil}, // human attachment
	} {
		got := ToolImageCallIDs(deepseek.Message{Role: "user", Content: tc.content})
		if fmt.Sprint(got) != fmt.Sprint(tc.want) || len(got) != len(tc.want) {
			t.Errorf("%q: got %q, want %q", tc.content, got, tc.want)
		}
	}
}

func TestStatusLine_Prefixes(t *testing.T) {
	for _, s := range []string{
		statusLine(ToolImageAttached{Attached: true, Width: 3, Height: 4, OrigW: 3, OrigH: 4}),
		statusLine(ToolImageAttached{Attached: true}),
		statusLine(ToolImageAttached{Reason: "x"}),
	} {
		if !strings.HasPrefix(s, "[image ") || !strings.HasSuffix(s, "]") {
			t.Errorf("status line %q breaks the wire family", s)
		}
	}
	if s := statusLine(ToolImageAttached{Attached: true}); s != "[image attached in the next message]" {
		t.Errorf("no-dims: %q", s)
	}
}

// A budget already spent at batch start declines up front, so the tool
// skips the decode (the sink carries Decline) instead of decoding for
// nothing.
func TestToolImages_ExhaustedBudgetDeclinesBeforeDecode(t *testing.T) {
	store := &memStore{}
	asset, _ := store.Put(".png", []byte("seed"))
	store.sizes[asset] = maxSessionImageBytes
	srv := newScriptServer(t, toolCallsSSE(call{"c1", "read", readArgs("/a.png")}), textSSE("ok"))
	var declined string
	probe := &declineProbe{seen: &declined}
	ag, _ := New(Config{Client: deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)), Model: deepseek.ModelV41Flash,
		Tools: tools.New().Add(probe), ImageLoader: loader, ToolImages: true, ToolImageStore: store,
		InitialMessages: []deepseek.Message{{Role: deepseek.RoleUser, Content: "[image: h — attached natively]", Images: []deepseek.ImagePart{{Asset: asset}}}, {Role: deepseek.RoleAssistant, Content: "ok"}}})
	runPrompt(context.Background(), ag, "x")
	if declined != reasonBudget {
		t.Fatalf("decline = %q", declined)
	}
	if h := ag.Messages(); !strings.HasSuffix(h[len(h)-2].Content, "[image not attached: "+reasonBudget+"]") {
		t.Fatalf("status: %q", h[len(h)-2].Content)
	}
}

type declineProbe struct{ seen *string }

func (declineProbe) Name() string            { return "read" }
func (declineProbe) Description() string     { return "probe" }
func (declineProbe) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (p declineProbe) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	if s := tools.ImageSinkFrom(ctx); s != nil {
		*p.seen = s.Decline
		s.Put(tools.ImageCandidate{Path: "/a.png", Reason: s.Decline})
	}
	return "/a.png: PNG image", nil
}
