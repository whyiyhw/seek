package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/whyiyhw/seek/internal/acp"
)

// pump 级：合帧后拼接文本 == 逐帧拼接文本，且帧数大幅下降。
func TestACPThoughtPump_CoalescedTextEqualsPerDelta(t *testing.T) {
	var frames []string
	p := newACPThoughtPump(func(text string) { frames = append(frames, text) })

	var deltas []string
	add := func(key, d string) {
		deltas = append(deltas, d)
		p.write(key, d)
	}
	// 大量短 delta（典型 token 级流）、含换行、含中文多字节。
	for i := 0; i < 200; i++ {
		add("model", "思考片段")
	}
	add("model", "\nline two\n")
	for i := 0; i < 50; i++ {
		add("tool:c1", "tool output ")
	}
	add("tool:c1", "尾部")
	p.flush()

	if p.pending() != 0 {
		t.Fatalf("pending after flush = %d, want 0", p.pending())
	}
	joined := strings.Join(frames, "")
	want := strings.Join(deltas, "")
	if joined != want {
		t.Fatalf("coalesced text differs from per-delta text\n got len %d\nwant len %d", len(joined), len(want))
	}
	if len(frames) >= len(deltas)/2 {
		t.Fatalf("frames = %d vs deltas = %d, expected strong reduction", len(frames), len(deltas))
	}
	for i, f := range frames {
		if f == "" {
			t.Errorf("frame %d empty", i)
		}
		if len(f) > acpThoughtChunk {
			t.Errorf("frame %d = %d bytes, want <= %d", i, len(f), acpThoughtChunk)
		}
		if !utf8.ValidString(f) {
			t.Errorf("frame %d invalid UTF-8: %q", i, f)
		}
	}
}

// key 切换（模型 reasoning ↔ streaming tool）必须先冲刷，不能把两路流拼进一帧。
func TestACPThoughtPump_KeyChangeFlushesFirst(t *testing.T) {
	var frames []string
	p := newACPThoughtPump(func(text string) { frames = append(frames, text) })
	p.write("model", "aaa")
	p.write("tool:1", "bbb")
	p.write("model", "ccc")
	p.flush()
	if len(frames) != 3 || frames[0] != "aaa" || frames[1] != "bbb" || frames[2] != "ccc" {
		t.Fatalf("frames = %q, want [aaa bbb ccc]", frames)
	}
}

func TestACPThoughtPump_NilAndEmptyNoop(t *testing.T) {
	var p *acpThoughtPump
	p.write("model", "x")
	p.flush()
	if p.pending() != 0 {
		t.Fatal("nil pump pending != 0")
	}
	called := 0
	q := newACPThoughtPump(func(string) { called++ })
	q.write("model", "")
	q.flush()
	if called != 0 {
		t.Fatalf("empty writes emitted %d frames", called)
	}
}

func thoughtFrames(ups []acp.SessionUpdate) []string {
	var out []string
	for _, u := range ups {
		m, ok := u.Update.(map[string]any)
		if !ok || m["sessionUpdate"] != "agent_thought_chunk" {
			continue
		}
		c, _ := m["content"].(map[string]any)
		out = append(out, c["text"].(string))
	}
	return out
}

func thoughtTestKinds(ups []acp.SessionUpdate) []string {
	var out []string
	for _, u := range ups {
		switch v := u.Update.(type) {
		case map[string]any:
			out = append(out, v["sessionUpdate"].(string))
		default:
			out = append(out, acp.TurnStopSessionUpdate)
		}
	}
	return out
}

// 真实 Prompt 回环：上游 SSE 逐 token 流 reasoning_content，ACP 出站
// agent_thought_chunk 帧数必须较 token 数下降 ≥80%，且拼接文本不变。
func TestACPBackend_Prompt_ReasoningCoalescedOnTheWire(t *testing.T) {
	const chunk = "思考中" // 9 bytes
	const n = 400
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < n; i++ {
			io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"`+chunk+`"}}]}`+"\n\n")
		}
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"answer"}}]}`+"\n\n")
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		io.WriteString(w, `data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	b := stopTestBackend(t, srv.URL)

	var ups []acp.SessionUpdate
	if _, err := b.Prompt(context.Background(), acp.PromptParams{
		SessionID: "s-coalesce",
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "think"}},
	}, func(u acp.SessionUpdate) { ups = append(ups, u) }); err != nil {
		t.Fatal(err)
	}

	thoughts := thoughtFrames(ups)
	joined := strings.Join(thoughts, "")
	if want := strings.Repeat(chunk, n); joined != want {
		t.Fatalf("thought text mismatch: len %d vs want %d", len(joined), len(want))
	}
	if len(thoughts) > n/5 {
		t.Fatalf("thought frames = %d for %d deltas, want ≥80%% reduction (<= %d)", len(thoughts), n, n/5)
	}
	for i, f := range thoughts {
		if len(f) > acpThoughtChunk || !utf8.ValidString(f) {
			t.Fatalf("frame %d: %d bytes, valid=%v", i, len(f), utf8.ValidString(f))
		}
	}
	if !strings.HasSuffix(strings.Join(thoughtTestKinds(ups), ","), acp.TurnStopSessionUpdate) {
		t.Fatalf("last update is not %s: %v", acp.TurnStopSessionUpdate, thoughtTestKinds(ups))
	}
}

// 工具边界：tool_call 帧前必须先把挂起的 thought 冲刷完，tool/round 2 的
// thought 落在其后 —— 帧序与逐帧时代一致。
func TestACPBackend_Prompt_ToolBoundaryFlushesThought(t *testing.T) {
	round := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		round++
		w.Header().Set("Content-Type", "text/event-stream")
		if round == 1 {
			io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"reasoning_content":"round1-alpha "}}]}`+"\n\n")
			io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"reasoning_content":"round1-beta"}}]}`+"\n\n")
			io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"read","arguments":"{\"path\":\"x\"}"}}]}}]}`+"\n\n")
			io.WriteString(w, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`+"\n\n")
			io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"reasoning_content":"round2-gamma"}}]}`+"\n\n")
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"done"}}]}`+"\n\n")
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	b := stopTestBackend(t, srv.URL)

	var ups []acp.SessionUpdate
	if _, err := b.Prompt(context.Background(), acp.PromptParams{
		SessionID: "s-order",
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "go"}},
	}, func(u acp.SessionUpdate) { ups = append(ups, u) }); err != nil {
		t.Fatal(err)
	}
	kinds := thoughtTestKinds(ups)
	var seq []string
	for _, k := range kinds {
		if k == "agent_thought_chunk" || k == "tool_call" || k == "agent_message_chunk" || k == acp.TurnStopSessionUpdate {
			seq = append(seq, k)
		}
	}
	want := []string{"agent_thought_chunk", "tool_call", "agent_thought_chunk", "agent_message_chunk", acp.TurnStopSessionUpdate}
	if strings.Join(seq, ",") != strings.Join(want, ",") {
		t.Fatalf("frame order = %v, want %v", seq, want)
	}
	thoughts := thoughtFrames(ups)
	if strings.Join(thoughts, "") != "round1-alpha round1-betaround2-gamma" {
		t.Fatalf("thought text = %q", strings.Join(thoughts, "|"))
	}
	if thoughts[0] != "round1-alpha round1-beta" {
		t.Fatalf("round-1 thought not flushed whole before tool_call: %q", thoughts[0])
	}
}

// cancel：中途取消时挂起的尾帧在终止帧之前冲刷，终止帧之后不再有任何帧。
func TestACPBackend_Prompt_CancelFlushesTailBeforeStopFrame(t *testing.T) {
	long := strings.Repeat("alpha ", 40) // > 160B：第一帧即刻冲刷，作为取消的触发点
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"`+long+`"}}]}`+"\n\n")
		// 短于 160B 且无换行：取消前仍挂在 pump 缓冲里。
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"reasoning_content":" tail"}}]}`+"\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	b := stopTestBackend(t, srv.URL)

	var ups []acp.SessionUpdate
	sendU := func(u acp.SessionUpdate) {
		ups = append(ups, u)
		if len(ups) == 1 {
			cancel()
		}
	}
	res, err := b.Prompt(ctx, acp.PromptParams{
		SessionID: "s-cancel",
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "go"}},
	}, sendU)
	if err != nil {
		t.Fatal(err)
	}
	if res.StopReason != acp.StopCancelled {
		t.Fatalf("stop = %q, want cancelled", res.StopReason)
	}
	kinds := thoughtTestKinds(ups)
	if kinds[len(kinds)-1] != acp.TurnStopSessionUpdate {
		t.Fatalf("last frame = %s, want stop frame last: %v", kinds[len(kinds)-1], kinds)
	}
	stopCount := 0
	for _, k := range kinds {
		if k == acp.TurnStopSessionUpdate {
			stopCount++
		}
	}
	if stopCount != 1 {
		t.Fatalf("stop frames = %d, want 1", stopCount)
	}
	// long 整段在取消前已收到，超出首帧的 80B 必须补齐；" tail" 是否赶上取消不定。
	joined := strings.Join(thoughtFrames(ups), "")
	if joined != long && joined != long+" tail" {
		t.Fatalf("thought text = %d bytes, want the %d received before the cancel", len(joined), len(long))
	}
}

// 结束路径（无 cancel）：turn 正常结束后 pump 不残留半帧。
func TestACPThoughtPump_TurnEndLeavesNoResidue(t *testing.T) {
	var frames []string
	p := newACPThoughtPump(func(text string) { frames = append(frames, text) })
	p.write("model", "half-frame-without-newline")
	if p.pending() == 0 {
		t.Fatal("expected pending buffer before flush")
	}
	// Prompt 循环在 turn 取消/结束后无条件 flush（main.go Prompt loop 后）。
	p.flush()
	if p.pending() != 0 {
		t.Fatalf("pending after turn end = %d, want 0", p.pending())
	}
	if len(frames) != 1 || frames[0] != "half-frame-without-newline" {
		t.Fatalf("frames = %q", frames)
	}
}

// 回答正文（agent_message_chunk）与其它事件不走泵：帧数不变、内容逐字节同。
func TestACPBackend_Prompt_AnswerChunksUnchanged(t *testing.T) {
	const n = 12
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"think"}}]}`+"\n\n")
		for i := 0; i < n; i++ {
			io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"x"}}]}`+"\n\n")
		}
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	b := stopTestBackend(t, srv.URL)
	var ups []acp.SessionUpdate
	if _, err := b.Prompt(context.Background(), acp.PromptParams{
		SessionID: "s-answer",
		Prompt:    []acp.ContentBlock{{Type: "text", Text: "go"}},
	}, func(u acp.SessionUpdate) { ups = append(ups, u) }); err != nil {
		t.Fatal(err)
	}
	msgCount := 0
	for _, u := range ups {
		if m, ok := u.Update.(map[string]any); ok && m["sessionUpdate"] == "agent_message_chunk" {
			msgCount++
		}
	}
	if msgCount != n {
		t.Fatalf("agent_message_chunk frames = %d, want %d (answer text stays per-delta)", msgCount, n)
	}
	if got := strings.Join(thoughtFrames(ups), ""); got != "think" {
		t.Fatalf("thought text = %q, want think", got)
	}
}
