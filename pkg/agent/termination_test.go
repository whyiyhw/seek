package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm"
)

// termination_test.go pins the turn-termination contract (c_vfgeam):
// which event shapes end a prompt, in what order, and with what
// classification inputs — the invariants the ACP stopReason layer
// consumes (AgentEnd.Finish for the length/refusal mapping, the
// advisory-ErrorEvent-before-AgentEnd shape for drain-then-classify,
// panic containment for observability of the internal_error path).

// sseServer serves one canned SSE body for every request.
func sseServer(t *testing.T, lines ...string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		io.WriteString(w, strings.Join(lines, "\n"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestPrompt_LengthTruncationIsAdvisory: finish_reason=length emits the
// truncation NOTICE as an ErrorEvent but the turn still completes —
// TurnEnd and AgentEnd follow, and AgentEnd.Finish carries "length" as
// the typed classification input. This ordering (notice … AgentEnd,
// close after AgentEnd) is what the ACP backend's drain logic relies on
// to tell the advisory notice from a fatal error.
func TestPrompt_LengthTruncationIsAdvisory(t *testing.T) {
	srv := sseServer(t,
		`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"partial answ"}}]}`,
		``,
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`,
		``,
		`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
		``,
		`data: [DONE]`,
		``,
	)
	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
	})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	var end AgentEnd
	for ev := range ag.Prompt(context.Background(), "hi") {
		switch e := ev.(type) {
		case ErrorEvent:
			if !strings.Contains(e.Err.Error(), "finish_reason=length") {
				t.Fatalf("unexpected error event: %v", e.Err)
			}
			order = append(order, "notice")
		case TurnEnd:
			order = append(order, "turn_end")
		case AgentEnd:
			end = e
			order = append(order, "agent_end")
		}
	}
	if strings.Join(order, ",") != "notice,turn_end,agent_end" {
		t.Fatalf("event order = %v, want notice,turn_end,agent_end (advisory: the turn completes)", order)
	}
	if end.Finish != "length" {
		t.Fatalf("AgentEnd.Finish = %q, want length", end.Finish)
	}
}

// TestPrompt_LengthTruncationNoticeNamesNoCommand pins the wording rule of
// card c_bhoej5: the notice is rendered by EVERY lane, and a slash verb only
// exists on some of them. Naming one sent ACP users (Paseo, whose command
// inventory holds skills only) to a button their client never had while their
// context sat at 100%. The notice may name moves that work everywhere —
// "continue", "a new conversation" — and no "/…" at all.
func TestPrompt_LengthTruncationNoticeNamesNoCommand(t *testing.T) {
	srv := sseServer(t,
		`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"partial answ"}}]}`,
		``,
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"length"}]}`,
		``,
		`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
		``,
		`data: [DONE]`,
		``,
	)
	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
	})
	if err != nil {
		t.Fatal(err)
	}
	var notice string
	for ev := range ag.Prompt(context.Background(), "hi") {
		if e, ok := ev.(ErrorEvent); ok {
			notice = e.Err.Error()
		}
	}
	if notice == "" {
		t.Fatal("no truncation notice")
	}
	if strings.Contains(notice, "/compact") || strings.Contains(notice, "/clear") || strings.Contains(notice, "/new") {
		t.Fatalf("notice names a slash command: %q", notice)
	}
	if strings.Contains(notice, "/") {
		t.Fatalf("notice carries any slash token: %q", notice)
	}
	for _, want := range []string{"incomplete", "continue", "new conversation"} {
		if !strings.Contains(notice, want) {
			t.Fatalf("notice = %q, want it to offer %q", notice, want)
		}
	}
}

// TestPrompt_AgentEndFinishCarriesSecondTierVocabulary: the
// second-tier lanes pass provider stop reasons through verbatim, so
// Anthropic's truncation arrives as "max_tokens" — the length family's
// second spelling — and a normal stop stays "stop".
func TestPrompt_AgentEndFinishCarriesSecondTierVocabulary(t *testing.T) {
	for _, finish := range []string{"max_tokens", "stop"} {
		prov := &fakeUsageProvider{events: []llm.Event{
			llm.TextDelta{Delta: "hi"},
			llm.TurnDone{FinishReason: finish},
		}}
		ag, err := New(Config{Provider: prov, Model: "glm-5.3"})
		if err != nil {
			t.Fatal(err)
		}
		var end AgentEnd
		for ev := range ag.Prompt(context.Background(), "hello") {
			if e, ok := ev.(AgentEnd); ok {
				end = e
			}
		}
		if end.Finish != finish {
			t.Errorf("finish %q: AgentEnd.Finish = %q (must pass through verbatim)", finish, end.Finish)
		}
	}
}

// TestPrompt_PlaceholderTurnCarriesEmptyFinish: the per-turn classification
// (card c_jxwsfz) — a turn whose only content is the in-band placeholder
// marker reports FinishEmptyResponse on TurnEnd while AgentEnd.Finish keeps
// the upstream vocabulary ("stop"), so the ACP stopReason mapping and the
// hooks' PostTurn contract are untouched. MaxTurns is 2 so the placeholder's
// self-heal continuation can actually run: with MaxTurns=1 the loop would be
// cut by the bound before the second call (Finish would be max_turns, and
// rightly so — the model never answered).
func TestPrompt_PlaceholderTurnCarriesEmptyFinish(t *testing.T) {
	placeholderSSE := strings.Join([]string{
		// reasoning streamed, then the response ends with no content: the
		// reasoning-only shape the card reproduces with a small max-tokens.
		`data: {"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"thinking..."}}]}`,
		``,
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		``,
		`data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")
	answerSSE := strings.Join([]string{
		`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"recovered"}}]}`,
		``,
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		``,
		`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")
	srv := newScriptServer(t, placeholderSSE, answerSSE)
	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
		MaxTurns:     2,
	})
	if err != nil {
		t.Fatal(err)
	}
	var (
		turnEnds []TurnEnd
		end      AgentEnd
	)
	for ev := range ag.Prompt(context.Background(), "hi") {
		switch e := ev.(type) {
		case ErrorEvent:
			t.Fatalf("placeholder turn must self-heal, not error: %v", e.Err)
		case TurnEnd:
			turnEnds = append(turnEnds, e)
		case AgentEnd:
			end = e
		}
	}
	if len(turnEnds) != 2 {
		t.Fatalf("TurnEnd count = %d, want 2: %+v", len(turnEnds), turnEnds)
	}
	if turnEnds[0].Finish != FinishEmptyResponse {
		t.Errorf("TurnEnd[0].Finish = %q, want %q", turnEnds[0].Finish, FinishEmptyResponse)
	}
	if end.Finish != "stop" {
		t.Errorf("AgentEnd.Finish = %q, want the upstream %q (agent-level vocabulary unchanged)", end.Finish, "stop")
	}
}

// panickingTool explodes mid-Execute — the contained path under test.
type panickingTool struct{ name string }

func (p *panickingTool) Name() string            { return p.name }
func (p *panickingTool) Description() string     { return "test tool " + p.name }
func (p *panickingTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (p *panickingTool) Execute(_ context.Context, _ json.RawMessage) (string, error) {
	panic("tool exploded")
}

// TestPrompt_ToolPanicContained: a panicking tool must degrade to a
// failed tool call, not kill the process (tools run on dispatch
// goroutines of their own, so the prompt goroutine's recover never
// sees it). The model receives the error as the tool result, the loop
// continues, and the prompt still terminates with an AgentEnd — the
// precondition for the ACP layer to classify anything at all.
func TestPrompt_ToolPanicContained(t *testing.T) {
	// Turn 1 requests the panicking tool; turn 2 answers after the
	// failed tool result comes back.
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if n == 1 {
			io.WriteString(w, strings.Join([]string{
				`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"boom","arguments":"{}"}}]}}]}`,
				``,
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
				``,
				`data: {"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
			return
		}
		io.WriteString(w, strings.Join([]string{
			`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"recovered"}}]}`,
			``,
			`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			``,
			`data: {"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":4,"total_tokens":24}}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer srv.Close()
	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
		Tools:        tools.New().Add(&panickingTool{name: "boom"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	var toolErr error
	var end AgentEnd
	sawEnd := false
	for ev := range ag.Prompt(context.Background(), "hi") {
		switch e := ev.(type) {
		case ToolExecEnd:
			if e.Name == "boom" {
				toolErr = e.Err
			}
		case AgentEnd:
			end = e
			sawEnd = true
		}
	}
	if !sawEnd {
		t.Fatal("no AgentEnd — the prompt never terminated observably")
	}
	if toolErr == nil || !strings.Contains(toolErr.Error(), "tool boom panicked") {
		t.Fatalf("tool error = %v, want the contained panic", toolErr)
	}
	if end.Turns != 2 {
		t.Fatalf("turns = %d, want the loop to continue past the failed tool", end.Turns)
	}
}

// panickingProvider explodes inside ChatStream — the main-loop path.
type panickingProvider struct{}

func (panickingProvider) ChatStream(context.Context, llm.ChatRequest) (<-chan llm.Event, error) {
	panic("provider exploded")
}
func (panickingProvider) Name() string { return "panic" }

// TestPrompt_MainLoopPanicRecovered: a panic above the tool layer (the
// streaming/assembly path runs on the prompt goroutine itself) used to
// take the whole process down — an unattended ACP client's silent
// death. Recovered, it is a first-class ErrorEvent the ACP layer
// classifies as internal_error with the stack in the detail.
func TestPrompt_MainLoopPanicRecovered(t *testing.T) {
	ag, err := New(Config{Provider: panickingProvider{}, Model: "glm-5.3"})
	if err != nil {
		t.Fatal(err)
	}
	var gotErr error
	sawEnd := false
	for ev := range ag.Prompt(context.Background(), "hi") {
		switch e := ev.(type) {
		case ErrorEvent:
			gotErr = e.Err
		case AgentEnd:
			sawEnd = true
		}
	}
	if gotErr == nil || !strings.Contains(gotErr.Error(), "recovered from panic: provider exploded") {
		t.Fatalf("error = %v, want the recovered panic as an ErrorEvent", gotErr)
	}
	if sawEnd {
		t.Fatal("a recovered panic is fatal — AgentEnd must not follow")
	}
}

// --- round-level safety bounds (Config.MaxTotalTokens / MaxWallClock) -----

// roundStopLog is the handful of events these tests assert on.
type roundStopLog struct {
	turnEnds []TurnEnd
	end      AgentEnd
	sawEnd   bool
	errs     []error
}

// collectRound drains ag.Prompt and keeps what the round-bound tests read.
func collectRound(ctx context.Context, ag *Agent, text string) roundStopLog {
	var r roundStopLog
	for ev := range ag.Prompt(ctx, text) {
		switch e := ev.(type) {
		case TurnEnd:
			r.turnEnds = append(r.turnEnds, e)
		case AgentEnd:
			r.end = e
			r.sawEnd = true
		case ErrorEvent:
			r.errs = append(r.errs, e.Err)
		}
	}
	return r
}

// budgetToolTurnSSE is ONE tool-call turn billed at prompt+completion
// tokens (total_tokens carries the sum, as DeepSeek sends it).
func budgetToolTurnSSE(id string, prompt, completion int) string {
	total := prompt + completion
	return fmt.Sprintf(`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":%q,"type":"function","function":{"name":"read","arguments":"{\"path\":\"hello.txt\"}"}}]}}]}`+"\n\n"+
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`+"\n\n"+
		`data: {"choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}`+"\n\n"+
		`data: [DONE]`+"\n\n", id, prompt, completion, total)
}

// budgetTextTurnSSE is ONE final-answer turn billed at prompt+completion.
func budgetTextTurnSSE(text string, prompt, completion int) string {
	total := prompt + completion
	return fmt.Sprintf(`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":%q}}]}`+"\n\n"+
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n"+
		`data: {"choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}}`+"\n\n"+
		`data: [DONE]`+"\n\n", text, prompt, completion, total)
}

// TestPrompt_TokenBudgetStopsAtTurnBoundary: after a tool round pushes the
// round's cumulative usage to Config.MaxTotalTokens, the loop stops before
// paying for another model call. The stop is PLANNED — no ErrorEvent, the
// settled turns keep their TurnEnd, the history is a legal continuation
// (assistant tool_calls paired with tool results), and both AgentEnd.Finish
// and the Stop hook report FinishTokenBudget.
func TestPrompt_TokenBudgetStopsAtTurnBoundary(t *testing.T) {
	srv := newScriptServer(t,
		budgetToolTurnSSE("c1", 10, 5),  // 15 — under the 40 budget
		budgetToolTurnSSE("c2", 15, 10), // 25 → cumulative 40 = budget: stop here
		budgetTextTurnSSE("must not be requested", 50, 5),
	)
	rec := &recordingHook{}
	hreg := hooks.NewRegistry()
	hreg.Register(rec)
	ag, err := New(Config{
		Client:         deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:          deepseek.ModelV41Flash,
		SystemPrompt:   "sys",
		Tools:          tools.New().Add(&stubTool{name: "read", schema: `{"type":"object"}`, reply: "x"}),
		MaxTotalTokens: 40,
		Hooks:          hreg,
	})
	if err != nil {
		t.Fatal(err)
	}
	r := collectRound(context.Background(), ag, "loop")
	if len(r.errs) > 0 {
		t.Fatalf("a planned budget stop must not emit ErrorEvent: %v", r.errs)
	}
	if !r.sawEnd {
		t.Fatal("no AgentEnd")
	}
	if r.end.Finish != FinishTokenBudget {
		t.Fatalf("AgentEnd.Finish = %q, want %q", r.end.Finish, FinishTokenBudget)
	}
	if r.end.Turns != 2 || r.end.ToolCalls != 2 {
		t.Errorf("AgentEnd = turns %d / toolcalls %d, want 2/2", r.end.Turns, r.end.ToolCalls)
	}
	if got := usageTokens(r.end.Usage); got != 40 {
		t.Errorf("cumulative usage = %d, want 40", got)
	}
	if len(r.turnEnds) != 2 {
		t.Fatalf("TurnEnd count = %d, want 2 (both tool turns settled)", len(r.turnEnds))
	}
	for i, te := range r.turnEnds {
		if te.ToolCalls != 1 || te.Finish != "tool_calls" {
			t.Errorf("TurnEnd[%d] = %+v, want one tool call / finish tool_calls", i, te)
		}
	}
	if got := srv.count(); got != 2 {
		t.Errorf("model requests = %d, want 2 (stop happens BEFORE the next call is paid for)", got)
	}
	assertNoOrphanToolCalls(t, ag.Messages())
	if stops := stopEntries(rec); len(stops) != 1 || stops[0] != "stop:turns=2:finish=token_budget" {
		t.Errorf("Stop hook = %v, want one stop:turns=2:finish=token_budget", stops)
	}
}

// TestPrompt_TokenBudgetFinalAnswerCrossingLineSettles: the bound is checked
// at turn BOUNDARIES. A final answer turn that starts under the budget and
// ends over it still settles normally — AgentEnd.Finish is the model's own
// finish ("stop"), not token_budget, because that turn WAS the answer.
func TestPrompt_TokenBudgetFinalAnswerCrossingLineSettles(t *testing.T) {
	srv := newScriptServer(t,
		budgetToolTurnSSE("c1", 10, 5),          // 15
		budgetTextTurnSSE("the answer", 30, 10), // 40 → cumulative 55 > 20
		budgetTextTurnSSE("must not be requested", 1, 1),
	)
	ag, err := New(Config{
		Client:         deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:          deepseek.ModelV41Flash,
		SystemPrompt:   "sys",
		Tools:          tools.New().Add(&stubTool{name: "read", schema: `{"type":"object"}`, reply: "x"}),
		MaxTotalTokens: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	var text string
	var r roundStopLog
	for ev := range ag.Prompt(context.Background(), "answer me") {
		switch e := ev.(type) {
		case MessageDelta:
			if !e.Reasoning {
				text += e.Delta
			}
		case TurnEnd:
			r.turnEnds = append(r.turnEnds, e)
		case AgentEnd:
			r.end, r.sawEnd = e, true
		case ErrorEvent:
			r.errs = append(r.errs, e.Err)
		}
	}
	if len(r.errs) > 0 {
		t.Fatalf("unexpected ErrorEvent: %v", r.errs)
	}
	if !r.sawEnd {
		t.Fatal("no AgentEnd")
	}
	if text != "the answer" {
		t.Errorf("streamed text = %q, want the final answer", text)
	}
	if r.end.Finish != "stop" {
		t.Errorf("AgentEnd.Finish = %q, want stop (the answer turn crossed the line but settled)", r.end.Finish)
	}
	if r.end.Turns != 2 {
		t.Errorf("Turns = %d, want 2", r.end.Turns)
	}
	if got := srv.count(); got != 2 {
		t.Errorf("model requests = %d, want 2", got)
	}
}

// stopEntries returns the recordingHook's stop:* tags.
func stopEntries(rec *recordingHook) []string {
	var out []string
	for _, e := range rec.Events() {
		if strings.HasPrefix(e, "stop:") {
			out = append(out, e)
		}
	}
	return out
}

// TestPrompt_WallClockCutsInFlightCall: Config.MaxWallClock derives a
// deadline from the caller's ctx, so a stalled model call is cut at the
// bound and reported as FinishWallClock — a planned stop (no ErrorEvent),
// not a caller cancel.
func TestPrompt_WallClockCutsInFlightCall(t *testing.T) {
	block := make(chan struct{})
	t.Cleanup(func() { close(block) })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"partial"}}]}`+"\n\n")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-block:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)

	rec := &recordingHook{}
	hreg := hooks.NewRegistry()
	hreg.Register(rec)
	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:        deepseek.ModelV41Flash,
		MaxWallClock: 80 * time.Millisecond,
		Hooks:        hreg,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan roundStopLog, 1)
	go func() { done <- collectRound(context.Background(), ag, "long job") }()
	var r roundStopLog
	select {
	case r = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("round did not stop at MaxWallClock — deadline not wired into the model call")
	}
	if len(r.errs) > 0 {
		t.Fatalf("a planned wall-clock stop must not emit ErrorEvent: %v", r.errs)
	}
	if !r.sawEnd || r.end.Finish != FinishWallClock {
		t.Fatalf("AgentEnd = %+v (saw %v), want Finish %q", r.end, r.sawEnd, FinishWallClock)
	}
	if stops := stopEntries(rec); len(stops) != 1 || stops[0] != "stop:turns=0:finish=wall_clock" {
		t.Errorf("Stop hook = %v, want one stop:turns=0:finish=wall_clock", stops)
	}
	assertNoOrphanToolCalls(t, ag.Messages())
}

// TestPrompt_WallClockAfterSlowToolStopsAtBoundary: the deadline also cuts a
// tool that respects ctx; the tool round still settles (the failed result is
// committed, so history stays a legal continuation) and the boundary check
// reports FinishWallClock before another model call is made.
func TestPrompt_WallClockAfterSlowToolStopsAtBoundary(t *testing.T) {
	srv := newScriptServer(t,
		budgetToolTurnSSE("c1", 10, 5),
		budgetTextTurnSSE("must not be requested", 1, 1),
	)
	// Replace the canned tool name with the slow read tool by giving the
	// tool the name the SSE calls ("read").
	slow := &slowReadTool{latency: 2 * time.Second}
	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:        deepseek.ModelV41Flash,
		Tools:        tools.New().Add(renamedTool{Tool: slow, name: "read"}),
		MaxWallClock: 60 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	r := collectRound(context.Background(), ag, "slow")
	if len(r.errs) > 0 {
		t.Fatalf("unexpected ErrorEvent: %v", r.errs)
	}
	if !r.sawEnd || r.end.Finish != FinishWallClock {
		t.Fatalf("AgentEnd = %+v, want Finish %q", r.end, FinishWallClock)
	}
	if r.end.Turns != 1 || r.end.ToolCalls != 1 {
		t.Errorf("Turns/ToolCalls = %d/%d, want 1/1", r.end.Turns, r.end.ToolCalls)
	}
	if got := srv.count(); got != 1 {
		t.Errorf("model requests = %d, want 1 (no new call after the timer expired)", got)
	}
	assertNoOrphanToolCalls(t, ag.Messages())
}

// renamedTool renames a Tool for a test (lets slowReadTool stand in for the
// "read" the canned SSE calls).
type renamedTool struct {
	tools.Tool
	name string
}

func (t renamedTool) Name() string { return t.name }

// TestPrompt_CallerCancelStaysCanceled: a caller-side cancel — Esc or an
// outer deadline — keeps the canceled path (Finish empty, not
// FinishWallClock), even when MaxWallClock is set.
func TestPrompt_CallerCancelStaysCanceled(t *testing.T) {
	for _, tc := range []struct {
		name   string
		ctx    func() (context.Context, context.CancelFunc)
		cancel string // how to trigger: "cancel" or "deadline"
	}{
		{"user cancel", func() (context.Context, context.CancelFunc) {
			return context.WithCancel(context.Background())
		}, "cancel"},
		{"caller deadline", func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 60*time.Millisecond)
		}, "deadline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			block := make(chan struct{})
			t.Cleanup(func() { close(block) })
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"partial"}}]}`+"\n\n")
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				select {
				case <-block:
				case <-r.Context().Done():
				}
			}))
			t.Cleanup(srv.Close)

			rec := &recordingHook{}
			hreg := hooks.NewRegistry()
			hreg.Register(rec)
			ag, err := New(Config{
				Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
				Model:        deepseek.ModelV41Flash,
				MaxWallClock: 5 * time.Second, // must NOT be the cause
				Hooks:        hreg,
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := tc.ctx()
			defer cancel()
			done := make(chan roundStopLog, 1)
			go func() { done <- collectRound(ctx, ag, "long job") }()
			if tc.cancel == "cancel" {
				time.Sleep(40 * time.Millisecond)
				cancel()
			}
			var r roundStopLog
			select {
			case r = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("round did not stop after caller cancel/deadline")
			}
			if !r.sawEnd {
				t.Fatal("no AgentEnd")
			}
			if r.end.Finish != "" {
				t.Errorf("AgentEnd.Finish = %q, want empty on the canceled path", r.end.Finish)
			}
			if stops := stopEntries(rec); len(stops) != 1 || stops[0] != "stop:turns=0:finish=canceled" {
				t.Errorf("Stop hook = %v, want one stop:turns=0:finish=canceled", stops)
			}
		})
	}
}

// TestUsageTokens_FallsBackToHalvesWhenTotalIsZero: a lane that reports
// prompt/completion but leaves total_tokens zero must still count toward
// Config.MaxTotalTokens — the budget cannot be bypassed by a partial
// usage struct.
func TestUsageTokens_FallsBackToHalvesWhenTotalIsZero(t *testing.T) {
	u := deepseek.Usage{PromptTokens: 30, CompletionTokens: 12}
	if got := usageTokens(u); got != 42 {
		t.Errorf("usageTokens(%+v) = %d, want 42", u, got)
	}
	if got := usageTokens(deepseek.Usage{PromptTokens: 30, CompletionTokens: 12, TotalTokens: 42}); got != 42 {
		t.Errorf("usageTokens with total = %d, want 42", got)
	}
}

// TestNew_RoundBoundDefaults: <= 0 fills the built-in safety defaults (the
// same rule MaxTurns uses); an explicit positive value is kept.
func TestNew_RoundBoundDefaults(t *testing.T) {
	prov := &fakeUsageProvider{}
	ag, err := New(Config{Provider: prov, Model: "glm-5.3"})
	if err != nil {
		t.Fatal(err)
	}
	if ag.cfg.MaxTotalTokens != defaultMaxTotalTokens || ag.cfg.MaxWallClock != defaultMaxWallClock {
		t.Errorf("defaults = %d / %s, want %d / %s",
			ag.cfg.MaxTotalTokens, ag.cfg.MaxWallClock, defaultMaxTotalTokens, defaultMaxWallClock)
	}
	ag2, err := New(Config{Provider: prov, Model: "glm-5.3", MaxTotalTokens: 7, MaxWallClock: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if ag2.cfg.MaxTotalTokens != 7 || ag2.cfg.MaxWallClock != time.Second {
		t.Errorf("explicit bounds overridden: %d / %s", ag2.cfg.MaxTotalTokens, ag2.cfg.MaxWallClock)
	}
}

// TestPrompt_MaxTurnsExhaustedReportsFinish: when every iteration of
// Config.MaxTurns ends in a tool round (or a continuation) and the loop
// falls off the end, the round was CUT by the bound. AgentEnd.Finish must
// say FinishMaxTurns — not the last tool turn's upstream "tool_calls",
// which made a cut round indistinguishable from a finished one on every
// consumer that classifies by Finish (ACP stopReason, --json agent_end,
// TUI/print notices). No ErrorEvent: a planned stop, history stays legal.
func TestPrompt_MaxTurnsExhaustedReportsFinish(t *testing.T) {
	srv := newScriptServer(t,
		budgetToolTurnSSE("c1", 10, 5),
		budgetToolTurnSSE("c2", 10, 5),
		budgetTextTurnSSE("must not be requested", 1, 1),
	)
	rec := &recordingHook{}
	hreg := hooks.NewRegistry()
	hreg.Register(rec)
	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
		Tools:        tools.New().Add(&stubTool{name: "read", schema: `{"type":"object"}`, reply: "x"}),
		MaxTurns:     2,
		Hooks:        hreg,
	})
	if err != nil {
		t.Fatal(err)
	}
	r := collectRound(context.Background(), ag, "loop")
	if len(r.errs) > 0 {
		t.Fatalf("a MaxTurns stop must not emit ErrorEvent: %v", r.errs)
	}
	if !r.sawEnd {
		t.Fatal("no AgentEnd")
	}
	if r.end.Finish != FinishMaxTurns {
		t.Fatalf("AgentEnd.Finish = %q, want %q (the bound that cut the round, not the last tool turn's tool_calls)", r.end.Finish, FinishMaxTurns)
	}
	if r.end.Turns != 2 || r.end.ToolCalls != 2 {
		t.Errorf("AgentEnd = turns %d / toolcalls %d, want 2/2", r.end.Turns, r.end.ToolCalls)
	}
	if len(r.turnEnds) != 2 {
		t.Fatalf("TurnEnd count = %d, want 2 (both tool turns settled)", len(r.turnEnds))
	}
	for i, te := range r.turnEnds {
		if te.Finish != "tool_calls" {
			t.Errorf("TurnEnd[%d].Finish = %q, want the upstream per-turn tool_calls", i, te.Finish)
		}
	}
	if got := srv.count(); got != 2 {
		t.Errorf("model requests = %d, want 2 (MaxTurns is the bound)", got)
	}
	assertNoOrphanToolCalls(t, ag.Messages())
	// The Stop hook and AgentEnd.Finish tell one story.
	if stops := stopEntries(rec); len(stops) != 1 || stops[0] != "stop:turns=2:finish=max_turns" {
		t.Errorf("Stop hook = %v, want one stop:turns=2:finish=max_turns", stops)
	}
	if got := ag.MaxTurns(); got != 2 {
		t.Errorf("MaxTurns() = %d, want 2", got)
	}
}

// TestPrompt_MaxTurnsFinalAnswerSettles: a model that settles on the LAST
// allowed iteration produced the answer — AgentEnd.Finish is its own
// "stop", not max_turns. Only falling off the end without settling is a
// bound stop.
func TestPrompt_MaxTurnsFinalAnswerSettles(t *testing.T) {
	srv := newScriptServer(t,
		budgetToolTurnSSE("c1", 10, 5),
		budgetTextTurnSSE("the answer", 20, 4),
		budgetTextTurnSSE("must not be requested", 1, 1),
	)
	ag, err := New(Config{
		Client:       deepseek.New(deepseek.WithAPIKey("t"), deepseek.WithBaseURL(srv.URL)),
		Model:        deepseek.ModelV41Flash,
		SystemPrompt: "sys",
		Tools:        tools.New().Add(&stubTool{name: "read", schema: `{"type":"object"}`, reply: "x"}),
		MaxTurns:     2,
	})
	if err != nil {
		t.Fatal(err)
	}
	r := collectRound(context.Background(), ag, "answer")
	if len(r.errs) > 0 {
		t.Fatalf("unexpected ErrorEvent: %v", r.errs)
	}
	if !r.sawEnd || r.end.Finish != "stop" {
		t.Fatalf("AgentEnd = %+v, want Finish stop (the answer settled on the last allowed turn)", r.end)
	}
	if r.end.Turns != 2 {
		t.Errorf("Turns = %d, want 2", r.end.Turns)
	}
}

// TestNew_MaxTurnsFillsDefault: MaxTurns() reports the effective bound —
// the built-in 200 when Config.MaxTurns was <= 0.
func TestNew_MaxTurnsFillsDefault(t *testing.T) {
	prov := &fakeUsageProvider{}
	ag, err := New(Config{Provider: prov, Model: "glm-5.3"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ag.MaxTurns(); got != 200 {
		t.Errorf("default MaxTurns() = %d, want 200", got)
	}
}
