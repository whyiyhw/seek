package main

// acp_toolimage.go — read-vision on ACP tool cards (card c_a4k65o). When
// the agent views an image it read, the read call's card carries that
// image as a protocol content item, live and on session/load:
//
//	{"type":"content","content":{"type":"image","data":<base64>,"mimeType":…}}
//
// Shape checked against the SDK Paseo 0.21.1 bundles (all three zod
// generations): zToolCallContent = zContent.and({type:"content"}) with
// zContent = {content: zContentBlock}, zContentBlock ∋ zImageContent
// {data, mimeType}. The NESTED block validates. The 2026-11 "text blocks
// never validate" finding was about seek's own flat {type:"content",
// text} send, not the variant (docs/pitfalls acp-editor-headless-lanes).
//
// Ordering. ToolExecEnd fires as each call finishes, so its closing
// tool_call_update (status, rawOutput, any diff/terminal) is already on
// the wire when the batch's ToolImageAttached verdicts arrive (after
// Wait, before the batch's tool MessageStart). The image therefore rides
// its OWN later tool_call_update for that toolCallId, carrying only
// content. Clients replace a card's content wholesale when an update
// has it (Paseo mergeToolCallSnapshot, Zed update_fields) and keep it
// when an update omits it, so the image update re-sends what the card
// already showed plus the image, and nothing after it touches content.
//
// Bytes: the stored asset as the agent attached it (imgfit already capped
// it at 2 MiB), read through the SAME loader the agent re-sends history
// with — no re-encode, no second store.

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// acpImageBlock loads one stored asset as a ToolCallContent image item.
// The loader returns a data URL (assets.Load); its mime and base64 payload
// go on the wire as they are.
func acpImageBlock(load deepseek.ImageLoader, asset string) (map[string]any, error) {
	if load == nil {
		return nil, errors.New("no image store on this lane")
	}
	url, err := load(asset)
	if err != nil {
		return nil, err
	}
	rest, ok := strings.CutPrefix(url, "data:")
	mime, data, ok2 := strings.Cut(rest, ";base64,")
	if !ok || !ok2 || mime == "" || data == "" {
		return nil, fmt.Errorf("asset %s did not load as a base64 data URL", asset)
	}
	return map[string]any{
		"type":    "content",
		"content": map[string]any{"type": "image", "data": data, "mimeType": mime},
	}, nil
}

// acpToolCards remembers, for the tool batch in flight, the content list
// each card was last sent, so an image update can carry the whole list.
// Runtime rendering state only, scoped to one batch: the verdicts all
// precede the batch's tool MessageStart, which is where it is cleared.
type acpToolCards map[string][]map[string]any

// observe records a sent update's content, and clears the table once a
// batch's tool messages start (no verdict for that batch can follow).
func (c acpToolCards) observe(ev agent.Event, u acp.SessionUpdate, sent bool) {
	switch e := ev.(type) {
	case agent.ToolExecEnd:
		if !sent {
			return
		}
		if m, ok := u.Update.(map[string]any); ok {
			if content, ok := m["content"].([]map[string]any); ok {
				c[e.CallID] = content
			}
		}
	case agent.MessageStart:
		if e.Message.Role == deepseek.RoleTool {
			clear(c)
		}
	}
}

// imageUpdate turns an attached verdict into the card's image update.
// Not attached → nothing (the card keeps its text). A store that cannot
// produce the bytes is a stderr note, never a failed turn.
func (c acpToolCards) imageUpdate(sessionID string, e agent.ToolImageAttached, load deepseek.ImageLoader) (acp.SessionUpdate, bool) {
	if !e.Attached || e.Asset == "" || e.CallID == "" {
		return acp.SessionUpdate{}, false
	}
	blk, err := acpImageBlock(load, e.Asset)
	if err != nil {
		fmt.Fprintf(os.Stderr, "acp: tool image %s for %s not shown on the card: %v\n", e.Asset, e.CallID, err)
		return acp.SessionUpdate{}, false
	}
	content := append(slices.Clip(c[e.CallID]), blk)
	c[e.CallID] = content
	return acpToolImageUpdate(sessionID, e.CallID, content), true
}

func acpToolImageUpdate(sessionID, callID string, content []map[string]any) acp.SessionUpdate {
	return acp.SessionUpdate{SessionID: sessionID, Update: map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    callID,
		"content":       content,
	}}
}

// acpReplayToolImages rebuilds the live image updates from one stored
// read-vision message: marker i names the call behind Images[i]
// (agent.ToolImageCallIDs), so the transcript alone pairs them. One
// update per call, in first-marker order. Images stripped by a /model
// switch → nothing; a marker/image count mismatch or a missing asset →
// a stderr note and that image is skipped.
func acpReplayToolImages(sessionID string, m deepseek.Message, load deepseek.ImageLoader) []acp.SessionUpdate {
	if len(m.Images) == 0 {
		return nil
	}
	ids := agent.ToolImageCallIDs(m)
	if len(ids) != len(m.Images) {
		fmt.Fprintf(os.Stderr, "acp: replay: tool image message has %d markers for %d images; not shown on cards\n", len(ids), len(m.Images))
		return nil
	}
	var order []string
	byCall := map[string][]map[string]any{}
	for i, img := range m.Images {
		id := ids[i]
		if id == "" || img.Asset == "" {
			continue
		}
		blk, err := acpImageBlock(load, img.Asset)
		if err != nil {
			fmt.Fprintf(os.Stderr, "acp: replay: tool image %s for %s skipped: %v\n", img.Asset, id, err)
			continue
		}
		if _, seen := byCall[id]; !seen {
			order = append(order, id)
		}
		byCall[id] = append(byCall[id], blk)
	}
	out := make([]acp.SessionUpdate, 0, len(order))
	for _, id := range order {
		out = append(out, acpToolImageUpdate(sessionID, id, byCall[id]))
	}
	return out
}
