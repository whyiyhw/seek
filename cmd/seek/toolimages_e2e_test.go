package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/internal/tools/read"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// End to end on the butler lane (docs/prd/feature-read-vision.md §9 E2E,
// against a fake backend): `seek -p --json` reads ./red.png → a tool_image
// line, tool_end unchanged, the image on the next request; the session is
// saved as JSONL, reloaded, and the resumed request re-sends the same
// image bytes from the asset library even after the file on disk is gone.
func TestE2E_ReadVision_JSONLaneAndResume(t *testing.T) {
	t.Setenv("SEEK_HOME", t.TempDir())
	proj := t.TempDir()
	var pngBuf bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+3] = 255, 255
	}
	_ = png.Encode(&pngBuf, img)
	pngPath := filepath.Join(proj, "red.png")
	if err := os.WriteFile(pngPath, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	wantURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes())

	var (
		mu     sync.Mutex
		bodies []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		n := len(bodies)
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 0 {
			args, _ := json.Marshal(`{"path":` + strconv.Quote(pngPath) + `}`)
			io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read","arguments":`+string(args)+`}}]}}]}`+"\n\n"+
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"Red"}}]}`+"\n\n"+
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)

	pol, err := permission.New(proj, permission.PrefDeny)
	if err != nil {
		t.Fatal(err)
	}
	newAgent := func(initial []deepseek.Message) *agent.Agent {
		ag, err := agent.New(agent.Config{
			Client:          deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
			Model:           deepseek.ModelV41Flash,
			SystemPrompt:    "sys",
			Tools:           tools.New().Add(tools.WithRepeatGuard(read.New(pol), tools.NewRepeatGuard())),
			InitialMessages: initial,
			ImageLoader:     imageAssetsLoader(proj),
			ToolImages:      true,
			ToolImageStore:  toolImageStore(proj),
		})
		if err != nil {
			t.Fatal(err)
		}
		return ag
	}
	store, err := session.NewStore()
	if err != nil {
		t.Fatal(err)
	}
	sess := session.New(deepseek.ModelV41Flash, proj, "sys", false, false)

	ag := newAgent(nil)
	lines := captureRunJSONStdout(t, func() error {
		return runJSON(context.Background(), ag, cache.New(), deepseek.ModelV41Flash,
			false, false, "read ./red.png and name its colour in one word", nil, nil, sess, store, nil, endCompact{})
	})
	var toolEnd, toolImg *jsonLine
	for i := range lines {
		switch lines[i].Type {
		case "tool_end":
			toolEnd = &lines[i]
		case "tool_image":
			toolImg = &lines[i]
		case "error":
			t.Fatalf("error line: %+v", lines[i])
		}
	}
	if toolImg == nil || !toolImg.Attached || toolImg.ID != "call_1" || toolImg.Name != "read" || toolImg.Path != pngPath ||
		toolImg.Width != 64 || toolImg.Height != 64 || toolImg.Bytes != pngBuf.Len() || toolImg.Asset == "" {
		t.Fatalf("tool_image line = %+v", toolImg)
	}
	if toolEnd == nil || !strings.HasSuffix(toolEnd.Result, "— read returns text only; the pixels are not shown.") {
		t.Fatalf("tool_end must carry the tool's own text unchanged: %+v", toolEnd)
	}
	if len(bodies) != 2 || !strings.Contains(bodies[1], wantURL) || strings.Contains(bodies[0], "image_url") {
		t.Fatalf("request 2 must carry the image (and request 1 not): %d requests", len(bodies))
	}

	// Resume from the saved JSONL after the original file is gone.
	if err := os.Remove(pngPath); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	var imgMsgs int
	for _, m := range loaded.Messages {
		if agent.IsToolImageMessage(m) {
			imgMsgs++
			if len(m.Images) != 1 || m.Images[0].Asset != toolImg.Asset || m.Images[0].URL != "" {
				t.Fatalf("persisted image part %+v", m.Images)
			}
		}
	}
	if imgMsgs != 1 {
		t.Fatalf("image messages after load = %d", imgMsgs)
	}
	ag2 := newAgent(loaded.Messages)
	captureRunJSONStdout(t, func() error {
		return runJSON(context.Background(), ag2, cache.New(), deepseek.ModelV41Flash,
			false, false, "what colour was it", nil, nil, loaded, store, nil, endCompact{})
	})
	if len(bodies) != 3 || !strings.Contains(bodies[2], wantURL) {
		t.Fatal("resumed request must re-send the same image bytes from the asset library")
	}
	// The resumed request extends the saved session's last request byte
	// for byte (prefix cache across resume).
	msgsOf := func(body string) []json.RawMessage {
		var b struct {
			Messages []json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal([]byte(body), &b); err != nil {
			t.Fatal(err)
		}
		return b.Messages
	}
	m1, m2 := msgsOf(bodies[1]), msgsOf(bodies[2])
	if len(m2) <= len(m1) {
		t.Fatalf("resumed request has %d messages, saved had %d", len(m2), len(m1))
	}
	for i := range m1 {
		if !bytes.Equal(m1[i], m2[i]) {
			t.Fatalf("message %d differs after resume:\n%s\n%s", i, m1[i], m2[i])
		}
	}
}

// A not-attached verdict carries only the reason — no asset/size fields.
func TestToolImageLine_NotAttached(t *testing.T) {
	l := toolImageLine(agent.ToolImageAttached{CallID: "c", Name: "read", Path: "/x.png", Width: 9, Height: 9, Reason: "the current model cannot view images"})
	b, _ := json.Marshal(l)
	if got := string(b); got != `{"type":"tool_image","id":"c","name":"read","reason":"the current model cannot view images","path":"/x.png"}` {
		t.Fatalf("line = %s", got)
	}
}
