package main

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/assets"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// testAssets stores each payload as a .png asset and returns the names
// plus the loader the lane would use (assets.Load, a data URL).
func testAssets(t *testing.T, payloads ...string) ([]string, deepseek.ImageLoader) {
	t.Helper()
	dir := t.TempDir()
	var names []string
	for _, p := range payloads {
		n, err := assets.Store(dir, "x.png", []byte(p))
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	return names, func(a string) (string, error) { return assets.Load(dir, a) }
}

func updateMap(t *testing.T, u acp.SessionUpdate) map[string]any {
	t.Helper()
	m, ok := u.Update.(map[string]any)
	if !ok {
		t.Fatalf("update %T", u.Update)
	}
	return m
}

// contentKinds lists a content list as "diff" / "image:<payload>".
func contentKinds(t *testing.T, u acp.SessionUpdate) []string {
	t.Helper()
	var out []string
	for _, it := range updateMap(t, u)["content"].([]map[string]any) {
		if it["type"] != "content" {
			out = append(out, it["type"].(string))
			continue
		}
		blk := it["content"].(map[string]any)
		raw, err := base64.StdEncoding.DecodeString(blk["data"].(string))
		if err != nil || blk["type"] != "image" || blk["mimeType"] != "image/png" {
			t.Fatalf("image item %v (%v)", blk, err)
		}
		out = append(out, "image:"+string(raw))
	}
	return out
}

// The live tracker: the image update re-sends what the card already
// showed, accumulates per call, never crosses calls, and forgets the
// batch once its tool messages start.
func TestACPToolCards_CumulativePerCallAndBatchScoped(t *testing.T) {
	names, load := testAssets(t, "one", "two", "three")
	cards := acpToolCards{}
	feed := func(ev agent.Event) {
		u, ok := acpUpdate("s", "/p", ev, nil)
		cards.observe(ev, u, ok)
	}
	// A card that already carries content (an edit's diff) keeps it.
	feed(agent.ToolExecEnd{CallID: "e1", Name: "edit", Args: `{"path":"a.go","old_string":"x","new_string":"y"}`, Result: "ok"})
	feed(agent.ToolExecEnd{CallID: "r1", Name: "read", Args: `{"path":"a.png"}`, Result: "a.png: PNG image"})

	u, ok := cards.imageUpdate(context.Background(), "s", agent.ToolImageAttached{CallID: "e1", Asset: names[0], Attached: true}, load)
	if !ok || updateMap(t, u)["sessionUpdate"] != "tool_call_update" || updateMap(t, u)["toolCallId"] != "e1" {
		t.Fatalf("image update %+v", u)
	}
	if _, has := updateMap(t, u)["status"]; has {
		t.Fatal("the image update must not restate status")
	}
	if got := contentKinds(t, u); len(got) != 2 || got[0] != "diff" || got[1] != "image:one" {
		t.Fatalf("e1 content = %v, want [diff image:one]", got)
	}
	u, _ = cards.imageUpdate(context.Background(), "s", agent.ToolImageAttached{CallID: "e1", Asset: names[1], Attached: true}, load)
	if got := contentKinds(t, u); len(got) != 3 || got[2] != "image:two" {
		t.Fatalf("second image on e1 = %v, want it appended", got)
	}
	u, _ = cards.imageUpdate(context.Background(), "s", agent.ToolImageAttached{CallID: "r1", Asset: names[2], Attached: true}, load)
	if got := contentKinds(t, u); len(got) != 1 || got[0] != "image:three" {
		t.Fatalf("r1 content = %v, want only its own image", got)
	}
	// Not attached → no update.
	if _, ok := cards.imageUpdate(context.Background(), "s", agent.ToolImageAttached{CallID: "r1", Reason: "the current model cannot view images"}, load); ok {
		t.Fatal("a declined image produced an update")
	}
	// A missing asset → no update, no panic.
	if _, ok := cards.imageUpdate(context.Background(), "s", agent.ToolImageAttached{CallID: "r1", Asset: "000000000000.png", Attached: true}, load); ok {
		t.Fatal("a missing asset produced an update")
	}
	if _, ok := cards.imageUpdate(context.Background(), "s", agent.ToolImageAttached{CallID: "r1", Asset: names[0], Attached: true}, nil); ok {
		t.Fatal("no loader must produce no update")
	}
	// The batch's tool messages start → the memory is dropped.
	feed(agent.MessageStart{Message: deepseek.Message{Role: deepseek.RoleTool, ToolCallID: "e1"}})
	if len(cards) != 0 {
		t.Fatalf("cards not cleared at the batch's tool MessageStart: %v", cards)
	}
}

func TestACPReplayToolImages(t *testing.T) {
	names, load := testAssets(t, "red", "blue")
	call := func(id string) deepseek.ToolCall {
		return deepseek.ToolCall{ID: id, Type: "function", Function: deepseek.ToolCallFunc{Name: "read", Arguments: `{"path":"/p/x.png"}`}}
	}
	imgMsg := deepseek.Message{
		Role: deepseek.RoleUser,
		Content: "[image: /p/a.png — from read c1, attached natively · 8x8 · 3 bytes]\n" +
			"[image: /p/b.png — from read c2, attached natively · 8x8 · 4 bytes]\n\n[Mode: yolo]",
		Images: []deepseek.ImagePart{{Asset: names[0]}, {Asset: names[1]}},
	}
	history := func(img deepseek.Message) []deepseek.Message {
		return []deepseek.Message{
			{Role: deepseek.RoleUser, Content: "look"},
			{Role: deepseek.RoleAssistant, ToolCalls: []deepseek.ToolCall{call("c1"), call("c2")}},
			{Role: deepseek.RoleTool, ToolCallID: "c1", Content: "a.png\n[image attached in the next message · 8x8]"},
			{Role: deepseek.RoleTool, ToolCallID: "c2", Content: "b.png\n[image attached in the next message · 8x8]"},
			img,
		}
	}
	imageUpdates := func(ups []acp.SessionUpdate) map[string][]string {
		out := map[string][]string{}
		for _, u := range ups {
			m := updateMap(t, u)
			if m["sessionUpdate"] == "user_message_chunk" && m["content"].(map[string]any)["text"] != "look" {
				t.Fatalf("tool image message replayed as a user bubble: %v", m)
			}
			if _, ok := m["content"].([]map[string]any); ok && m["sessionUpdate"] == "tool_call_update" {
				out[m["toolCallId"].(string)] = contentKinds(t, u)
			}
		}
		return out
	}

	got := imageUpdates(acpReplayUpdates("s", history(imgMsg), "/p", load))
	if len(got) != 2 || len(got["c1"]) != 1 || got["c1"][0] != "image:red" || len(got["c2"]) != 1 || got["c2"][0] != "image:blue" {
		t.Fatalf("replayed images = %v, want c1=red c2=blue", got)
	}
	// The image update follows the call's closing update (live order).
	ups := acpReplayUpdates("s", history(imgMsg), "/p", load)
	last := updateMap(t, ups[len(ups)-1])
	if last["toolCallId"] != "c2" || last["content"] == nil {
		t.Fatalf("last replayed update = %v, want c2's image", last)
	}

	// One asset missing: the other card still gets its image.
	missing := imgMsg
	missing.Images = []deepseek.ImagePart{{Asset: "000000000000.png"}, {Asset: names[1]}}
	if got := imageUpdates(acpReplayUpdates("s", history(missing), "/p", load)); len(got) != 1 || got["c2"][0] != "image:blue" {
		t.Fatalf("missing asset: %v, want only c2", got)
	}
	// Images stripped by /model, a marker/image mismatch, no loader: none.
	stripped := imgMsg
	stripped.Images = nil
	mismatch := imgMsg
	mismatch.Images = imgMsg.Images[:1]
	for name, tc := range map[string]struct {
		m    deepseek.Message
		load deepseek.ImageLoader
	}{"stripped": {stripped, load}, "mismatch": {mismatch, load}, "no loader": {imgMsg, nil}} {
		if got := imageUpdates(acpReplayUpdates("s", history(tc.m), "/p", tc.load)); len(got) != 0 {
			t.Errorf("%s: replayed images %v, want none", name, got)
		}
	}
}
