package main

import (
	"strings"
	"unicode/utf8"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/pkg/agent"
)

// Main-lane thought coalescing (card c_dyhkjm).
//
// Paseo (main-connection.ts ~2036) accumulates agent_thought_chunk text per
// (kind, messageId), so the client never needs one frame per model token.
// Before this pump the ACP loop emitted one agent_thought_chunk per
// MessageDelta{Reasoning} / ToolDelta — 672177 frames / 134 MB out of 171 MB
// outbound bytes on a 14 h sample, while the text itself was 10.9 MB.
//
// acpThoughtPump is the main-lane sibling of subagentProgressPump
// (subagent_progress.go): same coalescing shape (newline, 160-byte soft
// threshold), but with two differences that make the merge transparent:
//   - the text is emitted VERBATIM (no TrimSpace, newline kept), so
//     concatenating the frames equals concatenating the raw deltas;
//   - the Prompt loop flushes the pump before every non-delta event, so
//     tool_call boundaries, mode updates, usage updates and turn end keep
//     their wire order relative to the thought text.
type acpThoughtPump struct {
	emit func(text string) // writes one agent_thought_chunk frame
	buf  strings.Builder
	key  string // identity of what is buffered ("" = model reasoning, "tool:<id>" = streaming tool)
}

// acpThoughtChunk is the soft flush threshold in bytes — the same value as
// subagentProgressChunk (160), kept as its own named constant because the two
// pumps serve different wire consumers.
const acpThoughtChunk = 160

// newACPThoughtPump returns a pump that hands each coalesced chunk to emit.
func newACPThoughtPump(emit func(text string)) *acpThoughtPump {
	return &acpThoughtPump{emit: emit}
}

// acpThoughtDelta reports whether an agent event is thought-channel material
// (the model's reasoning delta, or a streaming tool's CoT/answer delta) and
// returns its pump key + raw text. ok=false events go through acpUpdate.
func acpThoughtDelta(ev agent.Event) (key, delta string, ok bool) {
	switch e := ev.(type) {
	case agent.MessageDelta:
		if !e.Reasoning {
			return "", "", false
		}
		return "model", e.Delta, true
	case agent.ToolDelta:
		return "tool:" + e.CallID, e.Delta, true
	}
	return "", "", false
}

// acpThoughtChunkUpdate is the agent_thought_chunk wire shape — byte-for-byte
// the same as acpUpdate's reasoning/ToolDelta branches produced.
func acpThoughtChunkUpdate(sessionID, text string) acp.SessionUpdate {
	return acp.SessionUpdate{SessionID: sessionID, Update: map[string]any{
		"sessionUpdate": "agent_thought_chunk",
		"content":       map[string]any{"type": "text", "text": text},
	}}
}

// write accumulates one delta. key distinguishes interleaved streams (a
// streaming tool's CoT vs the model's reasoning): a key change flushes first
// so two streams never merge into one frame.
func (p *acpThoughtPump) write(key, delta string) {
	if p == nil || delta == "" || p.emit == nil {
		return
	}
	if p.buf.Len() > 0 && p.key != key {
		p.flush()
	}
	p.key = key
	p.buf.WriteString(delta)
	p.drain()
}

// drain emits complete lines (newline included) and 160-byte threshold
// chunks. No trimming: emitted chunks concatenate back to the exact input.
func (p *acpThoughtPump) drain() {
	for {
		b := p.buf.String()
		if len(b) == 0 {
			return
		}
		nl := strings.IndexByte(b, '\n')
		if nl < 0 && len(b) < acpThoughtChunk {
			return
		}
		cut := acpThoughtChunk
		if nl >= 0 && nl+1 <= cut {
			cut = nl + 1
		}
		if cut >= len(b) {
			// The whole buffer is one line (or exactly at the threshold).
			p.emitText(b)
			p.buf.Reset()
			return
		}
		// Threshold cut: back up to a rune boundary so a multi-byte rune
		// (Chinese is 3 bytes) is never split into a U+FFFD on the wire.
		for cut > 1 && !utf8.RuneStart(b[cut]) {
			cut--
		}
		p.emitText(b[:cut])
		p.buf.Reset()
		p.buf.WriteString(b[cut:])
	}
}

// flush emits whatever text is pending and empties the buffer. Called at
// every non-delta event (tool_call boundary, state change, turn end) and
// once when the event stream closes — before any termination frame.
func (p *acpThoughtPump) flush() {
	if p == nil || p.emit == nil || p.buf.Len() == 0 {
		return
	}
	p.emitText(p.buf.String())
	p.buf.Reset()
	p.key = ""
}

// pending reports how many bytes are still buffered (tests / accounting).
func (p *acpThoughtPump) pending() int {
	if p == nil {
		return 0
	}
	return p.buf.Len()
}

func (p *acpThoughtPump) emitText(text string) {
	if text == "" || p.emit == nil {
		return
	}
	p.emit(text)
}
