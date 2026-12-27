package agent

// Mid-turn compaction (midturn.go, docs/design/midturn-compact.md). The
// fake backend tells the summariser apart from main requests (DeepSeek's
// Summarise is non-streaming; a second-tier lane streams it, so its prompt
// text decides there), scripts each main request, and
// the test lane answers CompactCommit with the real compact.InPlaceMidTurn
// — so the layout asserted is the one a lane really builds.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm/provider/openai"
)

// mtStep scripts one main request.
type mtStep struct {
	tool     string // non-empty: answer with a call to "read" carrying this id
	text     string // else: answer with this text and finish=stop
	prompt   int    // usage.prompt_tokens of this answer
	status   int    // non-zero: answer with this HTTP status instead
	errBody  string // body for status answers
	reasonin string // reasoning_content streamed before the call
}

type mtBackend struct {
	srv *httptest.Server

	mu         sync.Mutex
	steps      []mtStep
	main       [][]deepseek.Message // messages of every main request
	mainRaw    [][]byte
	summaries  int
	sumStatus  int           // non-zero: summariser answers this status
	sumBlock   chan struct{} // non-nil: summariser blocks until closed or the request dies
	sumEntered chan struct{} // closed when the summariser request arrives (once)
}

func newMTBackend(t *testing.T, steps ...mtStep) *mtBackend {
	t.Helper()
	b := &mtBackend{steps: steps, sumEntered: make(chan struct{})}
	var once sync.Once
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req struct {
			Stream   bool               `json:"stream"`
			Messages []deepseek.Message `json:"messages"`
		}
		_ = json.Unmarshal(raw, &req)
		if !req.Stream || strings.Contains(string(raw), "Summarise the conversation so far") {
			b.mu.Lock()
			b.summaries++
			status, block := b.sumStatus, b.sumBlock
			b.mu.Unlock()
			once.Do(func() { close(b.sumEntered) })
			if block != nil {
				select {
				case <-block:
				case <-r.Context().Done():
					return
				}
			}
			if status != 0 {
				w.WriteHeader(status)
				io.WriteString(w, `{"error":{"message":"summariser down"}}`)
				return
			}
			if req.Stream {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"SUMMARY\"}}]}\n\n"+
					"data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"+
					"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":50,\"completion_tokens\":5,\"total_tokens\":55}}\n\ndata: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"s","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"SUMMARY"},"finish_reason":"stop"}],"usage":{"prompt_tokens":50,"completion_tokens":5,"total_tokens":55}}`)
			return
		}
		b.mu.Lock()
		n := len(b.main)
		b.main = append(b.main, req.Messages)
		b.mainRaw = append(b.mainRaw, raw)
		var st mtStep
		if n < len(b.steps) {
			st = b.steps[n]
		} else {
			st = mtStep{text: "done", prompt: 10}
		}
		b.mu.Unlock()
		if st.status != 0 {
			w.WriteHeader(st.status)
			io.WriteString(w, st.errBody)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		var lines []string
		if st.reasonin != "" {
			lines = append(lines, fmt.Sprintf(`data: {"choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":%q}}]}`, st.reasonin), "")
		}
		if st.tool != "" {
			lines = append(lines,
				fmt.Sprintf(`data: {"choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":%q,"type":"function","function":{"name":"read","arguments":"{}"}}]}}]}`, st.tool), "",
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`, "")
		} else {
			lines = append(lines,
				fmt.Sprintf(`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":%q}}]}`, st.text), "",
				`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, "")
		}
		lines = append(lines,
			fmt.Sprintf(`data: {"choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":5,"total_tokens":%d}}`, st.prompt, st.prompt+5), "",
			`data: [DONE]`, "")
		io.WriteString(w, strings.Join(lines, "\n"))
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *mtBackend) mainRequests() [][]deepseek.Message {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([][]deepseek.Message(nil), b.main...)
}

func (b *mtBackend) summaryCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.summaries
}

type mtOpts struct {
	secondTier bool // drive the round through an llm.Provider (openai-compatible) instead of pkg/deepseek
	model      string
	system     string
	reply      string // the read tool's result
	at         int
	timeout    time.Duration
	unarmed    bool
	autoCont   bool
	maxTokens  int
	hooks      *hooks.Registry
	maxTurns   int
}

func newMTAgent(t *testing.T, b *mtBackend, o mtOpts) *Agent {
	t.Helper()
	if o.model == "" {
		o.model = deepseek.ModelV41Flash
	}
	if o.reply == "" {
		o.reply = "file body"
	}
	cfg := Config{
		Client:       deepseek.New(deepseek.WithAPIKey("test"), deepseek.WithBaseURL(b.srv.URL), quickRetries()),
		Model:        o.model,
		SystemPrompt: o.system,
		Tools:        tools.New().Add(&stubTool{name: "read", schema: `{"type":"object"}`, reply: o.reply}),
		AutoContinue: o.autoCont,
		MaxTokens:    o.maxTokens,
		MaxTurns:     o.maxTurns,
	}
	if o.secondTier {
		cfg.Client = nil
		cfg.Provider = openai.NewCompatible("test", b.srv.URL)
	}
	if o.hooks != nil {
		cfg.Hooks = o.hooks
	}
	ag, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if !o.unarmed {
		at := o.at
		ag.SetMidTurnCompact(&MidTurnCompact{At: func(string) int { return at }, SummariseTimeout: o.timeout})
	}
	return ag
}

// mtRun is what a lane saw.
type mtRun struct {
	starts   []CompactStart
	commits  []CompactCommit
	ends     []CompactEnd
	turns    int
	errs     []error
	sawEnd   bool
	archives []string
}

// runMT drives one Prompt with a lane that answers CompactCommit the way
// cmd/seek's ACP lane does (compact.InPlaceMidTurn, Ack by archive != nil).
// onCommit, when non-nil, runs before the lane compacts (a test's hook to
// cancel the turn mid-handshake).
func runMT(t *testing.T, ctx context.Context, ag *Agent, prompt string, onCommit func()) mtRun {
	t.Helper()
	t.Setenv("SEEK_SESSIONS_DIR", t.TempDir())
	store, err := session.NewStore()
	if err != nil {
		t.Fatal(err)
	}
	live := session.New(ag.Model(), "/tmp", "sys", false, false)
	var r mtRun
	for ev := range ag.Prompt(ctx, prompt) {
		switch e := ev.(type) {
		case CompactStart:
			r.starts = append(r.starts, e)
			e.Ready()
		case CompactCommit:
			r.commits = append(r.commits, e)
			if onCommit != nil {
				onCommit()
			}
			cont := compact.MidTurnContinue(e.Request, ag.ModeReminder())
			cont.Images, cont.Files = e.Images, e.Files
			archive, err := compact.InPlaceMidTurn(live, store, ag, e.Summary, cont, e.TailFrom)
			if archive == nil {
				e.Ack(err)
				continue
			}
			r.archives = append(r.archives, archive.ID)
			e.Ack(nil)
		case CompactEnd:
			r.ends = append(r.ends, e)
		case TurnStart:
			r.turns++
		case ErrorEvent:
			r.errs = append(r.errs, e.Err)
		case AgentEnd:
			r.sawEnd = true
		}
	}
	return r
}

func roles(msgs []deepseek.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		switch m.Role {
		case deepseek.RoleSystem:
			b.WriteString("S")
		case deepseek.RoleUser:
			b.WriteString("U")
		case deepseek.RoleAssistant:
			b.WriteString("A")
		case deepseek.RoleTool:
			b.WriteString("T")
		}
	}
	return b.String()
}

// Acceptance 1: the round crosses the trigger at its 2nd model call; one
// summary; the 3rd request is the compacted layout; the round ends normally.
func TestMidTurn_CompactsAndContinuesSameRound(t *testing.T) {
	b := newMTBackend(t,
		mtStep{tool: "c1", prompt: 1000},
		mtStep{tool: "c2", prompt: 6000, reasonin: "why c2"},
		mtStep{text: "all done", prompt: 300},
	)
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 5000})
	r := runMT(t, context.Background(), ag, "build the thing", nil)

	if len(r.errs) != 0 || !r.sawEnd {
		t.Fatalf("errs=%v sawEnd=%v", r.errs, r.sawEnd)
	}
	if got := b.summaryCount(); got != 1 {
		t.Fatalf("summaries = %d, want 1", got)
	}
	if len(r.starts) != 1 || len(r.commits) != 1 || len(r.ends) != 1 || r.ends[0].Err != nil {
		t.Fatalf("events: starts=%d commits=%d ends=%+v", len(r.starts), len(r.commits), r.ends)
	}
	// The reading was ~6000 against a tiny message history: the remainder
	// (what requests carry besides messages) must survive into Estimate.
	if r.ends[0].Estimate < 5000 || r.ends[0].Estimate > r.starts[0].Used+1000 {
		t.Fatalf("CompactEnd.Estimate = %d, want the measured overhead kept (used %d)", r.ends[0].Estimate, r.starts[0].Used)
	}
	if !strings.Contains(r.commits[0].Request, "build the thing") {
		t.Fatalf("Request = %q", r.commits[0].Request)
	}
	reqs := b.mainRequests()
	if len(reqs) != 3 {
		t.Fatalf("main requests = %d, want 3", len(reqs))
	}
	third := reqs[2]
	if got := roles(third); got != "SUAUAT" {
		t.Fatalf("3rd request layout = %s, want SUAUAT", got)
	}
	if !strings.HasPrefix(third[1].Content, compact.BootstrapUserPrefix+"SUMMARY") {
		t.Fatalf("bootstrap = %q", third[1].Content)
	}
	if MachineUserKind(third[3]) != MachineCompactMidTurn || !strings.Contains(third[3].Content, "build the thing") {
		t.Fatalf("continuation = %q", third[3].Content)
	}
	if third[4].ToolCalls[0].ID != "c2" || third[4].ReasoningContent != "why c2" {
		t.Fatalf("tail assistant = %+v", third[4])
	}
	if third[5].ToolCallID != "c2" {
		t.Fatalf("tail tool result = %+v", third[5])
	}
	if r.turns != 3 {
		t.Fatalf("TurnStart = %d, want 3", r.turns)
	}
	assertNoOrphanToolCalls(t, ag.Messages())
}

// Acceptance 2: the reading counts the tool results just appended — a
// small usage followed by a huge result compacts before the next request.
func TestMidTurn_ReadingCountsAppendedBatch(t *testing.T) {
	b := newMTBackend(t,
		mtStep{tool: "c1", prompt: 100},
		mtStep{text: "ok", prompt: 100},
	)
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 5000, reply: strings.Repeat("x", 40000)})
	r := runMT(t, context.Background(), ag, "go", nil)
	if len(r.commits) != 1 {
		t.Fatalf("commits = %d, want 1 (usage 105 + ~10k-token result must trip 5000)", len(r.commits))
	}
}

// Acceptance 3: the window cap applies to KNOWN models only; eff <= 0 is off.
func TestMidTurn_EffectiveThreshold(t *testing.T) {
	mk := func(model string, at, maxTokens int) int {
		ag, err := New(Config{Client: deepseek.New(deepseek.WithAPIKey("k")), Model: model, MaxTokens: maxTokens})
		if err != nil {
			t.Fatal(err)
		}
		return ag.midTurnThreshold(&midTurnState{cfg: &MidTurnCompact{At: func(string) int { return at }}})
	}
	if got := mk("gpt-4o", 350000, 0); got <= 0 || got >= 128000 {
		t.Fatalf("known 128k model, at 350k: eff = %d, want capped under the window", got)
	}
	if got := mk("mystery-model-xyz", 350000, 0); got != 350000 {
		t.Fatalf("unknown model: eff = %d, want 350000 (no cap on the 128k fallback)", got)
	}
	if got := mk("gpt-4o", 0, 0); got != 0 {
		t.Fatalf("at 0: eff = %d, want off", got)
	}
}

// Acceptance 5: attempts are capped and a failure stops the Prompt's tries.
func TestMidTurn_SummaryFailureStopsAttempts(t *testing.T) {
	b := newMTBackend(t,
		mtStep{tool: "c1", prompt: 6000},
		mtStep{tool: "c2", prompt: 7000},
		mtStep{tool: "c3", prompt: 8000},
		mtStep{tool: "c4", prompt: 9000},
		mtStep{text: "done", prompt: 9500},
	)
	b.sumStatus = http.StatusInternalServerError
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 5000})
	r := runMT(t, context.Background(), ag, "go", nil)
	if !r.sawEnd || len(r.errs) != 0 {
		t.Fatalf("round did not complete: errs=%v", r.errs)
	}
	if len(r.starts) != 1 || len(r.ends) != 1 || r.ends[0].Err == nil {
		t.Fatalf("starts=%d ends=%+v, want exactly one failed attempt", len(r.starts), r.ends)
	}
	if len(r.commits) != 0 {
		t.Fatal("a failed summary must not reach the lane")
	}
}

func TestMidTurn_AttemptCapAndTailTooBig(t *testing.T) {
	b := newMTBackend(t,
		mtStep{tool: "c1", prompt: 6000}, // turn 0: compaction #1
		mtStep{tool: "c2", prompt: 100},  // turn 1: compaction helped
		mtStep{tool: "c3", prompt: 6000}, // turn 2: compaction #2 (gap 2)
		mtStep{tool: "c4", prompt: 6000}, // turn 3: still over right after → stop
		mtStep{tool: "c5", prompt: 6000}, // turn 4: stopped, no attempt
		mtStep{text: "done", prompt: 6000},
	)
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 5000})
	r := runMT(t, context.Background(), ag, "go", nil)
	if got := b.summaryCount(); got != 2 {
		t.Fatalf("summaries = %d, want 2", got)
	}
	if !r.sawEnd || len(r.errs) != 0 {
		t.Fatalf("errs=%v", r.errs)
	}
}

// Acceptance 6: a hung summariser is bounded by SummariseTimeout; the round
// continues uncompacted.
func TestMidTurn_SummariseTimeout(t *testing.T) {
	b := newMTBackend(t, mtStep{tool: "c1", prompt: 6000}, mtStep{text: "done", prompt: 6000})
	b.sumBlock = make(chan struct{})
	defer close(b.sumBlock)
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 5000, timeout: 200 * time.Millisecond})
	start := time.Now()
	r := runMT(t, context.Background(), ag, "go", nil)
	if time.Since(start) > 10*time.Second {
		t.Fatal("summariser timeout not applied")
	}
	if len(r.ends) != 1 || r.ends[0].Err == nil || !r.sawEnd || len(r.errs) != 0 {
		t.Fatalf("ends=%+v sawEnd=%v errs=%v", r.ends, r.sawEnd, r.errs)
	}
	if got := len(b.mainRequests()); got != 2 {
		t.Fatalf("main requests = %d, want 2 (round continued)", got)
	}
}

// Acceptance 4 (agent side): a cancel during the summary leaves the
// agent's history exactly as it was.
func TestMidTurn_CancelDuringSummaryLeavesHistory(t *testing.T) {
	b := newMTBackend(t, mtStep{tool: "c1", prompt: 6000}, mtStep{text: "done", prompt: 10})
	b.sumBlock = make(chan struct{})
	defer close(b.sumBlock)
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 5000})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-b.sumEntered; cancel() }()
	r := runMT(t, ctx, ag, "go", nil)
	if len(r.commits) != 0 {
		t.Fatal("cancelled summary reached the lane")
	}
	if got := roles(ag.Messages()); got != "SUAT" {
		t.Fatalf("history = %s, want the uncompacted SUAT", got)
	}
}

// A cancel that lands while the lane is inside the commit must NOT release
// the round early: the lane is resetting the agent's history right then,
// and a loop that ran on would race it (and report "failed" for a
// compaction that happened). The round waits for the Ack, which the lane
// always sends, and the outcome is reported as it really was.
func TestMidTurn_CancelDuringCommitWaitsForAck(t *testing.T) {
	b := newMTBackend(t, mtStep{tool: "c1", prompt: 6000}, mtStep{text: "done", prompt: 10})
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 5000})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := runMT(t, ctx, ag, "go", func() {
		cancel()
		time.Sleep(50 * time.Millisecond) // the loop, were it released, would run now
	})
	if len(r.ends) != 1 || r.ends[0].Err != nil {
		t.Fatalf("ends = %+v, want one successful CompactEnd", r.ends)
	}
	if got := roles(ag.Messages()); !strings.HasPrefix(got, "SUAUAT") {
		t.Fatalf("history = %s, want the compacted layout", got)
	}
}

// A lane that never answers CompactStart: the summary must not be sent
// (it would outrun the PreCompact hook), and ctx still frees the round.
func TestMidTurn_CancelWhileLaneNeverReady(t *testing.T) {
	b := newMTBackend(t, mtStep{tool: "c1", prompt: 6000}, mtStep{text: "done", prompt: 10})
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 5000})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	done := make(chan []Event, 1)
	go func() {
		var evs []Event
		for ev := range ag.Prompt(ctx, "go") {
			evs = append(evs, ev)
		}
		done <- evs
	}()
	var evs []Event
	select {
	case evs = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("round hung on an unanswered CompactStart despite ctx cancel")
	}
	b.mu.Lock()
	n := b.summaries
	b.mu.Unlock()
	if n != 0 {
		t.Fatalf("summaries = %d, want 0 before Ready", n)
	}
	var end *CompactEnd
	for _, ev := range evs {
		if e, ok := ev.(CompactEnd); ok {
			end = &e
		}
	}
	if end == nil || end.Err == nil {
		t.Fatalf("want CompactEnd with the cancel error, got %+v", end)
	}
	if got := roles(ag.Messages()); got != "SUAT" {
		t.Fatalf("history = %s, want SUAT untouched", got)
	}
}

// Acceptance 7: arming without firing changes no main-request byte, and an
// unarmed agent emits no compaction events.
func TestMidTurn_UnarmedAndUnfiredBytesIdentical(t *testing.T) {
	script := []mtStep{{tool: "c1", prompt: 100}, {tool: "c2", prompt: 200}, {text: "done", prompt: 300}}
	run := func(unarmed bool) ([][]byte, mtRun) {
		b := newMTBackend(t, script...)
		ag := newMTAgent(t, b, mtOpts{system: "sys", at: 1_000_000, unarmed: unarmed})
		r := runMT(t, context.Background(), ag, "go", nil)
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.mainRaw, r
	}
	armed, ra := run(false)
	plain, rp := run(true)
	if len(armed) != len(plain) {
		t.Fatalf("request counts %d vs %d", len(armed), len(plain))
	}
	for i := range armed {
		if string(armed[i]) != string(plain[i]) {
			t.Fatalf("request %d differs between armed-unfired and unarmed:\n%s\n---\n%s", i, armed[i], plain[i])
		}
	}
	if len(ra.starts)+len(rp.starts) != 0 {
		t.Fatal("compaction events without a crossing")
	}
}

// Acceptance 10: a human message injected mid-round is part of Request and
// survives the compaction (it lands after the compacted tail).
func TestMidTurn_InjectedMessageSurvivesAndIsQuoted(t *testing.T) {
	b := newMTBackend(t,
		mtStep{tool: "c1", prompt: 100},
		mtStep{tool: "c2", prompt: 6000},
		mtStep{text: "done", prompt: 100},
	)
	reg := hooks.NewRegistry()
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 5000, hooks: reg})
	q := &queueOnPostTurn{at: 0, text: "also update the README", ag: ag}
	reg.Register(q)
	r := runMT(t, context.Background(), ag, "build it", nil)
	if len(r.commits) != 1 {
		t.Fatalf("commits = %d", len(r.commits))
	}
	if req := r.commits[0].Request; !strings.Contains(req, "build it") || !strings.Contains(req, "also update the README") {
		t.Fatalf("Request = %q, want prompt + injected text", req)
	}
	if !strings.Contains(b.mainRequests()[2][3].Content, "also update the README") {
		t.Fatal("injected text missing from the continuation turn")
	}
}

// Acceptance 12: overflow fallback — a 400 context-length rejection is
// compacted and re-issued once; a second overflow surfaces; 5xx and a
// non-overflow 400 never compact.
const overflowBody = `{"error":{"message":"This model's maximum context length is 131072 tokens","type":"invalid_request_error"}}`

func TestMidTurn_OverflowFallbackRetriesOnce(t *testing.T) {
	b := newMTBackend(t,
		mtStep{tool: "c1", prompt: 100},
		mtStep{status: 400, errBody: overflowBody},
		mtStep{text: "done", prompt: 100},
	)
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 1_000_000})
	r := runMT(t, context.Background(), ag, "go", nil)
	if len(r.errs) != 0 || !r.sawEnd {
		t.Fatalf("errs=%v", r.errs)
	}
	if got := b.summaryCount(); got != 1 {
		t.Fatalf("summaries = %d, want 1", got)
	}
	if r.turns != 2 {
		t.Fatalf("TurnStart = %d, want 2 (the retry is the same logical turn)", r.turns)
	}
	if got := roles(b.mainRequests()[2]); got != "SUAUAT" {
		t.Fatalf("retried request layout = %s", got)
	}
}

// Acceptance 12 (second tier): an openai-compatible 400 overflow reaches
// isMainRequestOverflow as *llm.HTTPStatusError and takes the same
// compact-and-retry path.
func TestMidTurn_OverflowFallbackSecondTier(t *testing.T) {
	b := newMTBackend(t,
		mtStep{tool: "c1", prompt: 100},
		mtStep{status: 400, errBody: overflowBody},
		mtStep{text: "done", prompt: 100},
	)
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 1_000_000, model: "gpt-4o", secondTier: true})
	r := runMT(t, context.Background(), ag, "go", nil)
	if len(r.errs) != 0 || !r.sawEnd {
		t.Fatalf("errs=%v", r.errs)
	}
	if got := b.summaryCount(); got != 1 {
		t.Fatalf("summaries = %d, want 1", got)
	}
	if got := roles(b.mainRequests()[2]); got != "SUAUAT" {
		t.Fatalf("retried request layout = %s", got)
	}
}

// A 413 is "too big" whatever its body says — the common one names no
// context window at all.
func TestMidTurn_Overflow413WithoutOverflowWords(t *testing.T) {
	b := newMTBackend(t,
		mtStep{tool: "c1", prompt: 1},
		mtStep{status: 413, errBody: "Request Entity Too Large"},
		mtStep{text: "done", prompt: 100},
	)
	// The history must be what is big: a ~1.4-1.9k-token tool result
	// against a 2000 trigger — near it, but not over it after the round.
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 2000, reply: strings.Repeat("big file body ", 400)})
	r := runMT(t, context.Background(), ag, "go", nil)
	if len(r.errs) != 0 || b.summaryCount() != 1 {
		t.Fatalf("errs=%v summaries=%d, want a compact-and-retry", r.errs, b.summaryCount())
	}
}

// A bare 413 on a SMALL history is about bytes (an attachment, a proxy
// limit): compacting would lose the history and the retry would 413 again.
func TestMidTurn_Bare413OnSmallHistoryDoesNotCompact(t *testing.T) {
	b := newMTBackend(t,
		mtStep{tool: "c1", prompt: 100},
		mtStep{status: 413, errBody: "Request Entity Too Large"},
	)
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 1_000_000})
	r := runMT(t, context.Background(), ag, "go", nil)
	if b.summaryCount() != 0 || len(r.errs) == 0 {
		t.Fatalf("summaries=%d errs=%v, want no compaction and the 413 surfaced", b.summaryCount(), r.errs)
	}
}

func TestMidTurn_OverflowTwiceSurfaces(t *testing.T) {
	b := newMTBackend(t,
		mtStep{tool: "c1", prompt: 100},
		mtStep{status: 400, errBody: overflowBody},
		mtStep{status: 400, errBody: overflowBody},
	)
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 1_000_000})
	r := runMT(t, context.Background(), ag, "go", nil)
	if len(r.errs) == 0 {
		t.Fatal("second overflow must surface")
	}
	if got := b.summaryCount(); got != 1 {
		t.Fatalf("summaries = %d, want 1", got)
	}
}

func TestMidTurn_OverflowWordsWithoutOverflowStatusDoNotCompact(t *testing.T) {
	for _, st := range []mtStep{
		{status: 500, errBody: `{"error":{"message":"input too long for upstream buffer"}}`},
		{status: 400, errBody: `{"error":{"message":"invalid tool schema"}}`},
	} {
		b := newMTBackend(t, mtStep{tool: "c1", prompt: 100}, st, st, st)
		ag := newMTAgent(t, b, mtOpts{system: "sys", at: 1_000_000})
		runMT(t, context.Background(), ag, "go", nil)
		if got := b.summaryCount(); got != 0 {
			t.Fatalf("status %d: summaries = %d, want 0", st.status, got)
		}
	}
}

// Acceptance 10 (tailFrom): compaction → a tool round → a text round with
// auto-continue → overflow. The fallback's tail index must be relative to
// the NEW history — with and without a system prompt.
func TestMidTurn_TailIndexSurvivesCompactionThenOverflow(t *testing.T) {
	for _, sys := range []string{"sys", ""} {
		t.Run(fmt.Sprintf("system=%q", sys), func(t *testing.T) {
			b := newMTBackend(t,
				mtStep{tool: "c1", prompt: 6000},           // turn 0: compaction #1
				mtStep{tool: "c2", prompt: 100},            // turn 1: clears justCompacted, tail → c2
				mtStep{text: "partial", prompt: 100},       // turn 2: auto-continue appends a user turn
				mtStep{status: 400, errBody: overflowBody}, // turn 3: overflow → compaction #2
				mtStep{text: "finished", prompt: 100},      // retry
			)
			ag := newMTAgent(t, b, mtOpts{system: sys, at: 5000, autoCont: true, maxTurns: 6})
			r := runMT(t, context.Background(), ag, "go", nil)
			if len(r.archives) != 2 {
				t.Fatalf("archives = %d (ends %+v, errs %v), want 2", len(r.archives), r.ends, r.errs)
			}
			// Main requests: c1, c2, partial, overflow, then the retry
			// (auto-continue keeps the round going after it, up to MaxTurns).
			reqs := b.mainRequests()
			if len(reqs) < 5 {
				t.Fatalf("main requests = %d, want >= 5", len(reqs))
			}
			last := reqs[4]
			want := "UAUATAU" // bootstrap, ack, continuation, c2, result, "partial", auto-continue
			if sys != "" {
				want = "S" + want
			}
			if got := roles(last); got != want {
				t.Fatalf("retried request layout = %s, want %s", got, want)
			}
			assertNoOrphanToolCalls(t, ag.Messages())
		})
	}
}

// Acceptance 15: the summariser prompt is a side-channel request (no main
// prefix cache rides on it), but it is still a prompt — rewording it must
// be a deliberate, reviewed change.
func TestSummariserPrompt_Pinned(t *testing.T) {
	const want = "Summarise the conversation so far into a compact briefing that lets a fresh assistant pick up where we left off:\n" +
		"- The user's overall goal and any constraints they mentioned.\n" +
		"- Key files, commands, or decisions made — name them explicitly.\n" +
		"- The task in progress right now: what was just done, and the single next action to take.\n" +
		"- Outstanding questions or remaining steps.\n" +
		"\n" +
		"Keep it under ~400 words. Bullet points where they help. Do not narrate that you are summarising; output only the briefing."
	if summariserPrompt != want {
		t.Fatalf("summariserPrompt drifted:\n%s", summariserPrompt)
	}
}

type rewriteHook struct{}

func (rewriteHook) OnPrePrompt(_ context.Context, in hooks.PrePromptIn) (hooks.PrePromptOut, error) {
	return hooks.PrePromptOut{UserText: in.UserText + " (rewritten)"}, nil
}

// The prompt's user message is summarised away, and the summary is text
// only: the continuation must quote the text the model was really given
// (after PrePrompt hooks) and carry the prompt's images and files.
func TestMidTurn_ContinuationKeepsAttachmentsAndHookText(t *testing.T) {
	b := newMTBackend(t, mtStep{tool: "c1", prompt: 6000}, mtStep{text: "done", prompt: 10})
	reg := hooks.NewRegistry()
	reg.Register(rewriteHook{})
	ag := newMTAgent(t, b, mtOpts{system: "sys", at: 5000, hooks: reg})
	ag.cfg.ImageLoader = func(asset string) (string, error) { return "data:image/png;base64," + asset, nil }
	t.Setenv("SEEK_SESSIONS_DIR", t.TempDir())
	store, err := session.NewStore()
	if err != nil {
		t.Fatal(err)
	}
	live := session.New(ag.Model(), "/tmp", "sys", false, false)
	img := []deepseek.ImagePart{{Asset: "ab12cd34ef56.png"}}
	files := []deepseek.FilePart{{FileID: "file-1"}}
	var commit CompactCommit
	for ev := range ag.PromptFiles(context.Background(), "match this", img, files) {
		switch e := ev.(type) {
		case CompactStart:
			e.Ready()
		case ErrorEvent:
			t.Fatalf("round failed: %v", e.Err)
		case CompactCommit:
			commit = e
			cont := compact.MidTurnContinue(e.Request, ag.ModeReminder())
			cont.Images, cont.Files = e.Images, e.Files
			if _, err := compact.InPlaceMidTurn(live, store, ag, e.Summary, cont, e.TailFrom); err != nil {
				t.Fatal(err)
			}
			e.Ack(nil)
		}
	}
	if !strings.Contains(commit.Request, "match this (rewritten)") {
		t.Fatalf("Request = %q, want the hook-rewritten prompt", commit.Request)
	}
	cont := ag.Messages()[3]
	if MachineUserKind(cont) != MachineCompactMidTurn || len(cont.Images) != 1 || len(cont.Files) != 1 {
		t.Fatalf("continuation kind=%v images=%d files=%d", MachineUserKind(cont), len(cont.Images), len(cont.Files))
	}
}
