package main

// c_a4k65o — read-vision images on ACP tool cards, through the REAL
// binary: `seek acp` against a fake chat backend that answers the first
// request with read calls on PNG files and every later one with text.
//
//	① vision lane (DeepSeek, deepseek-flash), two reads in ONE batch → each
//	  toolCallId gets its own image content item, decoded bytes == the
//	  stored asset, after (never before) the call's closing update.
//	② session/load in a fresh process rebuilds the same items from the
//	  transcript; with the assets deleted the load still succeeds, images
//	  skipped with a stderr note.
//	③ non-vision model / read.view_images=false → no image item anywhere.
//
// Sandbox-only: httptest backend + temp SEEK_HOME/HOME, no keys, no
// network.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// writeSolidPNG writes a solid w×h PNG and returns its bytes.
func writeSolidPNG(t *testing.T, path string, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// readBatchBackend answers a request with no tool result yet by calling
// read on each path (one batch), and anything after with plain text.
func readBatchBackend(t *testing.T, paths ...string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		if !strings.Contains(string(body), `"role":"tool"`) {
			var tcs []string
			for i, p := range paths {
				args, _ := json.Marshal(`{"path":` + strconv.Quote(p) + `}`)
				tcs = append(tcs, fmt.Sprintf(`{"index":%d,"id":"call_%d","type":"function","function":{"name":"read","arguments":%s}}`, i, i, args))
			}
			_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[`+strings.Join(tcs, ",")+`]}}]}`+"\n\n"+
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"seen"}}]}`+"\n\n"+
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2}}`+"\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return srv
}

// visionLaneEnv pins the child to the DeepSeek lane on a vision model.
func visionLaneEnv(url string) []string {
	return []string{"SEEK_ACP_PROVIDER=deepseek", "SEEK_ACP_MODEL=deepseek-flash",
		"DEEPSEEK_API_KEY=e2e-key", "DEEPSEEK_BASE_URL=" + url, "GLM_API_KEY="}
}

// cardFrame is one tool_call / tool_call_update as the client sees it.
type cardFrame struct {
	SessionUpdate string          `json:"sessionUpdate"`
	ToolCallID    string          `json:"toolCallId"`
	Status        string          `json:"status"`
	Content       json.RawMessage `json:"content"`
}

type cardImage struct{ data, mime string }

// images decodes a frame's image content items (ACP ToolCallContent
// `{type:"content", content:{type:"image", data, mimeType}}`).
func (f cardFrame) images(t *testing.T) []cardImage {
	t.Helper()
	if len(f.Content) == 0 {
		return nil
	}
	var items []struct {
		Type    string `json:"type"`
		Content struct {
			Type     string `json:"type"`
			Data     string `json:"data"`
			MimeType string `json:"mimeType"`
		} `json:"content"`
	}
	if err := json.Unmarshal(f.Content, &items); err != nil {
		t.Fatalf("content is not a ToolCallContent list: %s (%v)", f.Content, err)
	}
	var out []cardImage
	for _, it := range items {
		if it.Type == "content" && it.Content.Type == "image" {
			out = append(out, cardImage{it.Content.Data, it.Content.MimeType})
		}
	}
	return out
}

// collectCards reads frames until the response with id arrives and
// returns every tool card frame before it, in wire order.
func collectCards(t *testing.T, c *acpChild, id string) []cardFrame {
	t.Helper()
	var cards []cardFrame
	c.waitWhere(t, "response "+id, 90*time.Second, func(m map[string]json.RawMessage) bool {
		if rawEq(m["id"], id) {
			if len(m["error"]) > 0 {
				t.Fatalf("response %s error: %s", id, m["error"])
			}
			return true
		}
		if !rawEq(m["method"], "session/update") {
			return false
		}
		var p struct {
			Update cardFrame `json:"update"`
		}
		if json.Unmarshal(m["params"], &p) == nil &&
			(p.Update.SessionUpdate == "tool_call" || p.Update.SessionUpdate == "tool_call_update") {
			cards = append(cards, p.Update)
		}
		return false
	})
	return cards
}

// lastContentImages is what a content-replacing client shows on the card
// once the stream is done: the images of the LAST frame for that call
// that carried content.
func lastContentImages(t *testing.T, cards []cardFrame, callID string) []cardImage {
	t.Helper()
	var last *cardFrame
	for i := range cards {
		if cards[i].ToolCallID == callID && len(cards[i].Content) > 0 {
			last = &cards[i]
		}
	}
	if last == nil {
		return nil
	}
	return last.images(t)
}

func storedAssets(t *testing.T, seekHome string) map[string][]byte {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(seekHome, "projects", "*", "assets", "*"))
	out := map[string][]byte{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out[f] = b
	}
	return out
}

func pixelOf(t *testing.T, raw []byte) color.NRGBA {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("card image is not a PNG: %v", err)
	}
	return color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
}

func TestACPToolImageE2E_LiveBatchReplayAndMissingAsset(t *testing.T) {
	workDir := t.TempDir()
	red, blue := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 255}
	pa, pb := filepath.Join(workDir, "red.png"), filepath.Join(workDir, "blue.png")
	writeSolidPNG(t, pa, red)
	writeSolidPNG(t, pb, blue)
	srv := readBatchBackend(t, pa, pb)

	c := startACPChild(t, srv.URL, workDir, visionLaneEnv(srv.URL)...)
	sid := c.handshake(t, workDir)
	c.rpc(t, 3, "session/prompt", map[string]any{"sessionId": sid, "prompt": []map[string]string{{"type": "text", "text": "look at both"}}})
	live := collectCards(t, c, "3")

	assets := storedAssets(t, workDir)
	if len(assets) != 2 {
		t.Fatalf("stored assets = %d, want 2 (one per read)\nstderr:\n%s", len(assets), c.stderrText())
	}
	isStored := func(raw []byte) bool {
		for _, b := range assets {
			if bytes.Equal(b, raw) {
				return true
			}
		}
		return false
	}
	liveData := map[string]string{}
	for callID, want := range map[string]color.NRGBA{"call_0": red, "call_1": blue} {
		imgs := lastContentImages(t, live, callID)
		if len(imgs) != 1 {
			t.Fatalf("%s: card shows %d images, want 1; frames %+v", callID, len(imgs), live)
		}
		if imgs[0].mime != "image/png" {
			t.Fatalf("%s: mimeType %q", callID, imgs[0].mime)
		}
		raw, err := base64.StdEncoding.DecodeString(imgs[0].data)
		if err != nil {
			t.Fatalf("%s: data is not base64: %v", callID, err)
		}
		if !isStored(raw) {
			t.Fatalf("%s: card bytes are not a stored asset", callID)
		}
		if got := pixelOf(t, raw); got != want {
			t.Fatalf("%s: card shows colour %v, want %v (image on the wrong card)", callID, got, want)
		}
		liveData[callID] = imgs[0].data
		// The image comes AFTER the call's closing update, never before.
		closed, imaged := -1, -1
		for i, f := range live {
			if f.ToolCallID != callID {
				continue
			}
			if f.Status == "completed" && closed < 0 {
				closed = i
			}
			if len(f.images(t)) > 0 && imaged < 0 {
				imaged = i
			}
		}
		if closed < 0 || imaged < closed {
			t.Fatalf("%s: closing update at %d, image at %d — image must follow the close", callID, closed, imaged)
		}
	}

	// ② replay in a fresh process: the same items, from the transcript.
	c2 := startACPChild(t, srv.URL, workDir, visionLaneEnv(srv.URL)...)
	c2.rpc(t, 1, "initialize", map[string]any{"protocolVersion": 1})
	c2.waitWhere(t, "initialize response", 60*time.Second, func(m map[string]json.RawMessage) bool { return rawEq(m["id"], "1") })
	c2.rpc(t, 2, "session/load", map[string]any{"sessionId": sid, "cwd": workDir, "mcpServers": []any{}})
	replay := collectCards(t, c2, "2")
	for callID, data := range liveData {
		imgs := lastContentImages(t, replay, callID)
		if len(imgs) != 1 || imgs[0].data != data || imgs[0].mime != "image/png" {
			t.Fatalf("%s: replayed card images = %d (same bytes: %v), want the live item", callID, len(imgs), len(imgs) == 1 && imgs[0].data == data)
		}
	}

	// Missing assets: the load still succeeds, cards keep their text.
	for f := range assets {
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
	}
	c3 := startACPChild(t, srv.URL, workDir, visionLaneEnv(srv.URL)...)
	c3.rpc(t, 1, "initialize", map[string]any{"protocolVersion": 1})
	c3.waitWhere(t, "initialize response", 60*time.Second, func(m map[string]json.RawMessage) bool { return rawEq(m["id"], "1") })
	c3.rpc(t, 2, "session/load", map[string]any{"sessionId": sid, "cwd": workDir, "mcpServers": []any{}})
	gone := collectCards(t, c3, "2")
	var completed int
	for _, f := range gone {
		if len(f.images(t)) > 0 {
			t.Fatalf("image item replayed for a deleted asset: %+v", f)
		}
		if f.SessionUpdate == "tool_call_update" && f.Status == "completed" {
			completed++
		}
	}
	if completed != 2 {
		t.Fatalf("replayed closing updates = %d, want 2", completed)
	}
	if !strings.Contains(c3.stderrText(), "acp: replay: tool image") {
		t.Fatalf("missing asset must leave a stderr note; stderr:\n%s", c3.stderrText())
	}
}

// ③ Nothing to show when the model never saw the image.
func TestACPToolImageE2E_NoImageWhenNotViewed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		env    func(url string) []string
		config string
	}{
		// The harness default: GLM lane, non-vision e2e-model.
		{name: "non-vision model", env: func(string) []string { return nil }},
		{name: "view_images=false", env: visionLaneEnv, config: `{"read":{"view_images":false}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workDir := t.TempDir()
			p := filepath.Join(workDir, "red.png")
			writeSolidPNG(t, p, color.NRGBA{255, 0, 0, 255})
			if tc.config != "" {
				if err := os.WriteFile(filepath.Join(workDir, "config.json"), []byte(tc.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			srv := readBatchBackend(t, p)
			c := startACPChild(t, srv.URL, workDir, tc.env(srv.URL)...)
			sid := c.handshake(t, workDir)
			c.rpc(t, 3, "session/prompt", map[string]any{"sessionId": sid, "prompt": []map[string]string{{"type": "text", "text": "look"}}})
			cards := collectCards(t, c, "3")
			var closed bool
			for _, f := range cards {
				if len(f.images(t)) > 0 {
					t.Fatalf("image item on a card the model never viewed: %+v", f)
				}
				closed = closed || (f.ToolCallID == "call_0" && f.Status == "completed")
			}
			if !closed {
				t.Fatalf("read card never closed: %+v\nstderr:\n%s", cards, c.stderrText())
			}
			if n := len(storedAssets(t, workDir)); n != 0 {
				t.Fatalf("stored %d assets for an image the model never viewed", n)
			}
		})
	}
}
