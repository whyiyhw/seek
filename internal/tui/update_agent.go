package tui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/whyiyhw/seek/internal/compact"
	"github.com/whyiyhw/seek/internal/i18n"
	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/suggester"
	"github.com/whyiyhw/seek/internal/titlesug"
	"github.com/whyiyhw/seek/internal/uitrace"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// completionRe extracts "completion <number>" from a tool's result
// text. It originated with the think tool (retired 2026-11-22), whose
// formatResult produced:
//
//	usage: prompt 956, completion 2345, cache hit 0 / miss 956
//
// No shipped tool emits that line today; the parse stays because the
// completion-token display path is generic (harmless no-op on other
// results) — subtraction candidate if nothing re-adopts the format.
var completionRe = regexp.MustCompile(`completion (\d+)`)

// handleStreamEnd is the streamEndMsg case lifted out of Update(). It
// finalises a stream (clears live buffers, persists session, restores
// the user's last prompt on cancel) and then dispatches a queued or
// steered message if one is waiting. Returns batched cmds for Println
// output (interrupt notice, queue/steer marker) plus any submit-driven
// cmds when a queued message auto-fires.
// sessionNotifyCmd returns a best-effort command that pings the configured
// push webhook with a "session.completed" event when an interactive turn
// finished naturally after running at least Options.SessionNotifySeconds.
// Returns nil when interactive notify is off (no webhook / seconds<=0), the
// turn was Esc-cancelled, the start time is unset, or the turn was shorter
// than the gate. The POST runs off the UI thread inside a tea.Cmd and has
// its own timeout; the webhook dispatcher filters by each webhook's events
// list, so only webhooks subscribed to session.completed receive it.
func (m Model) sessionNotifyCmd(wasCanceled bool) tea.Cmd {
	if m.opts.Webhook == nil || m.opts.SessionNotifySeconds <= 0 || wasCanceled {
		return nil
	}
	if m.streamStartTime.IsZero() {
		return nil
	}
	elapsed := time.Since(m.streamStartTime)
	if elapsed < time.Duration(m.opts.SessionNotifySeconds)*time.Second {
		return nil
	}
	wh := m.opts.Webhook
	ctx := m.opts.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	title := fmt.Sprintf("seek: task finished in %s", elapsed.Round(time.Second))
	body := sessionNotifyBody(m.promptHistory)
	return func() tea.Msg {
		wh(ctx, "session.completed", title, body)
		return nil
	}
}

// sessionNotifyBody summarises which task finished, from the last submitted
// prompt (first line, trimmed, capped). Generic fallback when none recorded.
func sessionNotifyBody(history []string) string {
	if len(history) == 0 {
		return "Your seek task finished."
	}
	last := history[len(history)-1]
	if i := strings.IndexByte(last, '\n'); i >= 0 {
		last = last[:i]
	}
	last = strings.TrimSpace(last)
	// Truncate by RUNE, not byte — prompts are often Chinese, and a
	// byte-slice would split a multi-byte rune into mojibake.
	const max = 160
	if r := []rune(last); len(r) > max {
		last = string(r[:max-1]) + "…"
	}
	return "Task: " + last
}

func (m Model) handleStreamEnd(msg streamEndMsg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	m.streaming = false
	m.stream = nil
	m.input.Focus()
	// Stream ended — turn count / cache ratio changed; pick a new
	// placeholder so the user sees a fresh hint when the input
	// blinks back into focus.
	m.refreshPlaceholder()
	// Snapshot the current agent state into the session and
	// persist. Failures are logged via a system Println rather
	// than fatal — losing a save is annoying but shouldn't tear
	// down the TUI.
	m.persistSession()
	if m.cancelStream != nil {
		m.cancelStream()
		m.cancelStream = nil
	}
	// If the user pressed Esc, commit a visible interrupt notice
	// so it's clear something was aborted (any partial assistant
	// text already in m.curContent is still committable, but for
	// simplicity we drop it — the next prompt can re-ask).
	wasCanceled := m.userCanceled
	if m.userCanceled {
		cmds = append(cmds, m.appendHistory(styleMuted.Render("  ↰ interrupted")))
		m.userCanceled = false
	}
	// Any injection the agent accepted but the round ended before
	// committing dies here too: the agent's endTurnSession already
	// cleared its queue, so this is only the UI echo.
	m.injectedPreview = ""
	// 柱 M interactive extension: ping the configured push webhook when a
	// long interactive turn finishes (you walked away → phone buzzes).
	// Best-effort, off the UI thread; skipped on Esc-cancel and short turns.
	if cmd := m.sessionNotifyCmd(wasCanceled); cmd != nil {
		cmds = append(cmds, cmd)
	}
	// At this point all completed messages are already in
	// scrollback (committed during MessageEnd/ToolExecEnd). Clear
	// any residual live state.
	m.curContent = ""
	m.curReasoning = ""
	m.activeTools = nil
	// Restore the user's last submitted prompt into the textarea
	// after an Esc-cancelled stream, so they can edit and re-send.
	// Only when the textarea is still empty — the Esc handler may
	// have already restored queuedText into it.
	// Also skip when the user is in setup/review entry mode — restoring
	// a prior chat prompt into the API-key or branch-name field would
	// leak conversation text into config or git state.
	if wasCanceled && !m.setupKeyEntry && !m.reviewBranchEntry && m.input.Value() == "" && len(m.promptHistory) > 0 {
		m.input.SetValue(m.promptHistory[len(m.promptHistory)-1])
	}

	// Queue / steer dispatch — exactly one of these fires per
	// streamEndMsg, in priority order.
	//
	// pendingSteerText: set by Alt+Enter during the previous
	// stream; that path already called cancelStream(), so we
	// arrive here promptly. Repair() is implicit — the agent
	// loop's invariant check already dropped the half-baked
	// turn before we got here.
	//
	// queuedText: set by Enter during the previous stream. Only
	// auto-fires when the stream ended naturally (not via Esc),
	// otherwise the user's "Esc stops everything" expectation
	// would be violated.
	// Queue / steer dispatch — exactly one of these fires per
	// streamEndMsg, in priority order. We capture submit()'s
	// new Model so the streaming=true / streamStartTime reset
	// it performs isn't lost when this case returns.
	switch {
	case m.pendingSteerText != "":
		text := m.pendingSteerText
		m.pendingSteerText = ""
		m.queuedText = "" // a steer supersedes any queue
		m.traceEvent(uitrace.EventDeliver, "steer", len(text))
		cmds = append(cmds, m.appendHistory(styleMuted.Render("  ↪ steered")))
		newM, cmd := m.submit(text)
		cmds = append(cmds, cmd)
		return newM, tea.Batch(cmds...)
	case m.queuedText != "":
		text := m.queuedText
		m.queuedText = ""
		m.traceEvent(uitrace.EventDeliver, "queue", len(text))
		cmds = append(cmds, m.appendHistory(styleMuted.Render("  ↪ "+truncateOneLine(text, 60))))
		newM, cmd := m.submit(text)
		cmds = append(cmds, cmd)
		return newM, tea.Batch(cmds...)
	}

	// /goal loop (M-goal.2): a turn just finished while a goal is active.
	// Esc clears the goal (Esc stops everything); otherwise judge this
	// turn off the UI thread — the verdict (goalVerdictMsg) continues or
	// stops the loop. Fires only when no queue/steer auto-submitted above.
	if m.goalActive {
		if wasCanceled {
			m.clearGoal()
			m.persistSession() // clear Goal on disk so -resume won't re-arm
			cmds = append(cmds, m.appendHistory(styleMuted.Render("  ■ goal canceled")))
		} else {
			m.goalTurns++
			m.goalLastTurnTools = m.toolCalls - m.goalToolsBase
			cmds = append(cmds, m.appendHistory(styleMuted.Render(fmt.Sprintf("  🎯 goal turn %d done — judging…", m.goalTurns))))
			cmds = append(cmds, m.goalJudgeCmd())
			return m, tea.Batch(cmds...) // verdict drives the next turn; skip suggestion
		}
	}

	// v4 柱 D suggested-reply: spawn side-channel prediction off the
	// bubbletea thread. Fires only at "at rest, ready for next user
	// input" (no queue / steer auto-fired above). PRD §3 triggers
	// gate further inside scheduleSuggestion.
	//
	// Auto-compact runs FIRST and, when it fires, returns immediately:
	// the summariser is about to rewrite the history, so scheduling a
	// prediction against the old one would just be dropped on arrival
	// (scheduleSuggestion's turn check). It also never fires alongside a
	// queue/steer/goal — those mean another turn is already on its way,
	// and that turn's own stream-end re-checks the same threshold.
	if cmd, notice := m.maybeAutoCompact(wasCanceled); cmd != nil {
		cmds = append(cmds, m.appendHistory(styleMuted.Render("  "+notice)), cmd)
		return m, tea.Batch(cmds...)
	}

	if cmd := m.scheduleSuggestion(wasCanceled); cmd != nil {
		cmds = append(cmds, cmd)
	}

	// Auto-title: once per session, on the first NATURAL stream end
	// (never on Esc — the user stopped mid-task, the opening intent may
	// be all we have but the turn wasn't completed). Fires at "at rest"
	// like the suggestion, after queue/steer/goal/auto-compact have had
	// their chance to return early. Best-effort, off the UI thread.
	if cmd := m.scheduleTitle(wasCanceled); cmd != nil {
		cmds = append(cmds, cmd)
	}

	_ = msg
	return m, tea.Batch(cmds...)
}

// scheduleTitle builds the one-shot auto-title Cmd. Returns nil when:
//
//   - auto-title is off (no TitleSuggester wired)
//   - no session/store to persist into (--no-save)
//   - the session already carries a generated title (fresh one-shot)
//   - a generation is already in flight (titleRequested gate)
//   - the turn was Esc-cancelled (no completed turn to name)
//   - the transcript has no user message yet
//
// The gate is set HERE (scheduling time), not in the result handler, so
// two streamEndMsg before the first result lands cannot double-fire.
func (m *Model) scheduleTitle(wasCanceled bool) tea.Cmd {
	if m.opts.TitleSuggester == nil || m.opts.Session == nil || m.opts.Store == nil || m.opts.Agent == nil {
		return nil
	}
	if wasCanceled || m.titleRequested || m.opts.Session.Title != "" {
		return nil
	}
	history := m.opts.Agent.Messages()
	if len(history) == 0 {
		return nil
	}
	m.titleRequested = true // set before returning the Cmd — one per session
	gen := m.opts.TitleSuggester
	root := m.opts.Ctx
	sid := m.opts.Session.ID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(root, titlesug.GenerateTimeout)
		defer cancel()
		return titleReadyMsg{SID: sid, Title: gen(ctx, history)}
	}
}

// autoCompactAt resolves the configured trigger for the LIVE model (a
// /model switch changes the window, so a fraction-configured trigger
// moves with it). 0 = off.
func (m Model) autoCompactAt() int {
	if m.opts.AutoCompactAt == nil {
		return 0
	}
	return m.opts.AutoCompactAt(m.opts.Model)
}

// contextUsed returns the current context size in tokens — the last
// completed turn's prompt+completion, i.e. what the status bar's ctx%
// reads. Zero before any turn has landed this run (a resumed session
// starts at zero even with a large history: the trigger needs one turn
// of real measurement, which is the honest reading).
func (m Model) contextUsed() int {
	if m.opts.Tracker == nil {
		return 0
	}
	u := m.opts.Tracker.Last()
	return u.PromptTokens + u.CompletionTokens
}

// maybeAutoCompact starts an automatic compaction when the turn that
// just ended left the context at or above the configured trigger.
// Returns (nil, "") when nothing fires.
//
// Deliberately narrow: only at TRUE REST (no queued/steered message, no
// active /goal loop, no user Esc), because the summariser rewrites the
// agent's history — running it underneath a turn that is already being
// dispatched would swap the history out from under that turn.
//
// The fork-snapshot semantics of /compact are inherited unchanged, so an
// automatic compaction never destroys history: the pre-compact session
// stays on disk and the child session carries the summary.
func (m *Model) maybeAutoCompact(wasCanceled bool) (tea.Cmd, string) {
	if wasCanceled || m.streaming || m.compacting {
		return nil, ""
	}
	at := m.autoCompactAt()
	if at <= 0 || m.opts.Agent == nil {
		return nil, ""
	}
	// No persistence = no snapshot = an automatic compaction would
	// destroy the only copy of the history. Manual /compact stays
	// available there (the user asked for it, knowing --no-save); the
	// unattended path does not get to make that call.
	if m.opts.Session == nil || m.opts.Store == nil {
		return nil, ""
	}
	// Another turn is already lined up — its own stream-end re-checks.
	if m.queuedText != "" || m.pendingSteerText != "" || m.goalActive {
		return nil, ""
	}
	// ≤ 2 messages is [system, maybe one user msg]: nothing to summarise.
	msgs := len(m.opts.Agent.Messages())
	if msgs <= 2 {
		return nil, ""
	}
	// The last compaction just happened and nothing has been added since
	// (a user message and an assistant reply are +2). Re-summarising the
	// freshly-compacted pair would pay a full request per turn for no
	// gain.
	if m.compactedMsgs > 0 && msgs <= m.compactedMsgs+2 {
		return nil, ""
	}
	used := m.contextUsed()
	if used < at {
		return nil, ""
	}
	m.compacting = true
	return startCompactCmd(m, "auto"), fmt.Sprintf(
		"ctx %s ≥ auto-compact at %s — compacting (snapshot preserved)…",
		formatTokensK(used), formatTokensK(at))
}

// scheduleSuggestion returns a tea.Cmd that runs the suggester's
// side-channel prediction off the bubbletea thread and surfaces the
// result via suggestionReadyMsg. Returns nil when prediction
// shouldn't fire (PRD docs/prd/archive/feature-suggested-reply.md §3):
//
//   - no suggester configured (—no-suggest)
//   - no agent / no history
//   - stream was user-canceled (Esc)
//   - input box already has text (user beat the prediction)
//   - last assistant turn was a tool dispatch (no text to predict from)
func (m Model) scheduleSuggestion(wasCanceled bool) tea.Cmd {
	if m.opts.Suggester == nil || m.opts.Agent == nil {
		return nil
	}
	if wasCanceled {
		return nil
	}
	if m.input.Value() != "" {
		return nil
	}
	history := m.opts.Agent.Messages()
	if len(history) == 0 {
		return nil
	}
	last := history[len(history)-1]
	if last.Role != deepseek.RoleAssistant || len(last.ToolCalls) > 0 {
		return nil
	}
	// Pre-flight heuristic gate: skip the prediction call entirely
	// when the assistant turn doesn't look like it invites a user
	// response (no question mark, no multi-choice markers, no
	// intent-eliciting phrases). Saves an API call AND saves the
	// user from a placeholder the model would have padded out
	// from nothing on an obviously-finished turn.
	// PRD docs/prd/archive/feature-suggested-reply.md §3 + dogfood follow-up.
	if !suggester.ShouldPredict(last.Content) {
		return nil
	}
	turn := len(history)
	sug := m.opts.Suggester
	ctxRoot := m.opts.Ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctxRoot, suggester.PredictionTimeout)
		defer cancel()
		text := sug.Suggest(ctx, history)
		return suggestionReadyMsg{Text: text, Turn: turn}
	}
}

// submit kicks off an agent.Prompt for the given user text. Before
// streaming begins we commit the user's message to scrollback via
// tea.Println so it survives in native terminal history.
//
// We derive a cancelable context from opts.Ctx so Esc can cancel the
// in-flight call without tearing down the outer SIGINT context.
func (m Model) submit(text string) (tea.Model, tea.Cmd) {
	m.promptHistory = append(m.promptHistory, text)
	m.historyIdx = -1
	m.savedDraft = ""

	// v4 柱 D: clear the suggested-reply state on submit. The
	// PredictedNext field on the prior assistant message is already
	// persisted (via attachPredictedNext fired on suggestionReadyMsg
	// arrival); the TUI placeholder is per-turn UX and resets to
	// empty for the next turn.
	m.suggestedReply = ""
	m.suggestedReplyValid = false

	m.curContent = ""
	m.curReasoning = ""
	m.activeTools = nil
	m.lastAssistantText = "" // reset per turn for the /goal judge
	m.userCanceled = false
	m.streaming = true
	m.streamStartTime = time.Now()
	m.streamDeltaBytes = 0
	// Leave the textarea focused — the user may want to type a
	// queue/steer message during the stream (see handleKey's
	// streaming branch on KeyEnter).

	ctx, cancel := context.WithCancel(m.opts.Ctx)
	m.cancelStream = cancel

	// feature-vision: route image references at submit time. The hook
	// gets the CURRENT model (a mid-session /model switch changes the
	// answer), and never errors — failures arrive as in-band notes.
	var images []deepseek.ImagePart
	if m.opts.ExpandInput != nil {
		text, images = m.opts.ExpandInput(m.opts.Model, text)
	}

	// feature-deepseek-app-api F3: route document references at the
	// same submit station, one step after images (file markers append
	// after image markers). The hook uploads inline — the parse fee
	// and file_id settle before the prompt leaves; it never errors.
	var files []deepseek.FilePart
	if m.opts.ExpandFiles != nil {
		text, files = m.opts.ExpandFiles(ctx, m.opts.Model, text)
	}

	var ch <-chan agent.Event
	if len(files) > 0 {
		// Optional sibling interface (see filePrompter): a fake agent
		// without document support still compiles; its files (which
		// its tests never produce) simply don't ride.
		if fp, ok := m.opts.Agent.(filePrompter); ok {
			ch = fp.PromptFiles(ctx, text, images, files)
		} else {
			ch = m.opts.Agent.Prompt(ctx, text, images...)
		}
	} else {
		ch = m.opts.Agent.Prompt(ctx, text, images...)
	}
	m.stream = ch

	printUser := renderUserBlock(text, m.width)
	pcmd := (&m).appendHistory(printUser)
	return m, tea.Batch(pcmd, waitForAgentEvent(ch))
}

// applyAgentEvent updates Model state for an agent event and returns
// any tea.Cmds needed to commit content to scrollback. Pointer receiver
// so we can mutate m without returning a copy.
func (m *Model) applyAgentEvent(ev agent.Event) []tea.Cmd {
	var cmds []tea.Cmd

	switch e := ev.(type) {
	case agent.AgentStart:
		// no UI change; per-turn timing bookkeeping belongs to TurnStart
	case agent.TurnStart:
		// Open the LLM-time span for this turn. Closed at the assistant
		// MessageEnd (the stream is done); defensively at TurnEnd /
		// AgentEnd / ErrorEvent for paths that never emit one.
		m.turnStart = time.Now()
		m.turnFirstTok = false
		m.turnClock = time.Now()
	case agent.MessageStart:
		// A new message is starting — discard any residual live state
		// from a prior failed attempt (e.g. stream_error that triggered
		// an agent-level retry of the same turn).
		m.curContent = ""
		m.curReasoning = ""
		m.chunked = false

	case agent.InjectedMessage:
		// Something landed at a turn boundary inside the CURRENT round
		// (pkg/agent/inject.go, guidance.go). Source decides the
		// rendering: a human break-in deserves the same `▌ you` block a
		// submitted prompt gets; a machine hint is a muted one-liner, not
		// something that looks like the user typed it.
		if e.Source == agent.InjectedSourceGuidance {
			m.traceGuidance(e.Rule, len(e.Message.Content))
			cmds = append(cmds, m.appendHistory(renderMachineNote(string(agent.MachineGuidance), e.Message.Content)))
			break
		}
		m.injectedPreview = ""
		cmds = append(cmds, m.appendHistory(renderUserBlock(e.Message.Content, m.width)))
		cmds = append(cmds, m.appendHistory(styleMuted.Render("  ↪ inserted at turn boundary "+fmt.Sprint(e.Index))))

	case agent.MessageDelta:
		// First token of the turn — the time-to-first-byte signal.
		// Counts reasoning and content deltas alike (the first byte the
		// model produced, whatever it is) and once per turn: a retried
		// stream re-emits deltas under the same TurnStart.
		if !m.turnFirstTok && !m.turnStart.IsZero() {
			m.turnFirstTok = true
			m.firstTokSum += time.Since(m.turnStart)
			m.firstTokN++
		}
		if e.Reasoning {
			m.curReasoning += e.Delta
		} else {
			m.curContent += e.Delta
			// Long-reply chunking: once the live block would exceed the
			// terminal height, commit what has streamed so far and keep
			// the live region short. Prevents the inline-renderer freeze
			// on replies taller than the screen (see shouldChunkCommit).
			if m.shouldChunkCommit() {
				cmds = append(cmds, m.commitChunk())
			}
		}
		// Count reasoning AND content bytes: the estimate must track the
		// final Usage.CompletionTokens, which includes reasoning tokens.
		// Counting only content froze the ↓~Xtok indicator for the whole
		// thinking phase of effort:max turns.
		m.streamDeltaBytes += len(e.Delta)

	case agent.MessageEnd:
		if e.Message.Role == deepseek.RoleAssistant {
			// Close the LLM-time span: the assistant stream is done and
			// what follows (tool dispatch) is agent-side work, not model
			// time. Tool-result MessageEnds skip this branch entirely.
			if !m.turnStart.IsZero() {
				m.llmTime += time.Since(m.turnStart)
				m.turnStart = time.Time{}
			}
			// renderAssistantBlock also returns "" for empty content
			// (defense in depth), but we skip the append at the caller
			// so cmds doesn't grow with a nil entry — the
			// "pure tool-call turn → no scrollback commit" contract
			// asserted by TestApplyAgentEvent_PureToolCallTurnSkipsCommit.
			// The `↳ tool(...)` lines committed via ToolExecEnd already
			// convey what happened on a silent reasoning round.
			// Capture for the /goal judge: the latest assistant text is
			// fed in as "the latest work" at this turn's stream-end.
			// e.Message.Content is the FULL assembled message — m.curContent
			// holds only the final segment after chunking, and can be
			// EMPTY when the last delta itself triggered commitChunk, so
			// the capture must not sit inside the curContent branch.
			// Pure tool-call turns (empty content) keep the previous
			// value — blanking it would starve the judge.
			if e.Message.Content != "" {
				m.lastAssistantText = e.Message.Content
			}
			if m.curContent != "" {
				label := "▸ seek"
				if m.chunked {
					label = "▸ seek (续)"
				}
				// Reasoning from the assembled message, not m.curReasoning:
				// chunk commits discard it (see commitChunk), so the final
				// segment is where the single "reasoning hidden" line
				// lands — once per message, at the end.
				line := renderAssistantBlockLabel(m.curContent, e.Message.ReasoningContent, m.showReasoning, m.width, m.md, label)
				cmds = append(cmds, m.appendHistory(line))
			}
			// Always reset the live-region buffers — leaving them
			// populated would leak this turn's reasoning/content into
			// the next turn's commit and produce a confusing splice.
			m.curContent = ""
			m.curReasoning = ""
		}
		// MessageEnd for RoleTool: skip, ToolExecEnd already committed.

	case agent.ToolExecStart:
		m.activeTools = append(m.activeTools, activeTool{
			callID:  e.CallID,
			name:    e.Name,
			args:    truncateOneLine(e.Args, 80),
			started: time.Now(),
		})

	case agent.ToolDelta:
		// Streaming output from a long-running tool (none shipped
		// today — think, the last one, retired 2026-11-22). Routed
		// into the same live-region buffers the
		// chat model uses — the PARTITIONED agent dispatch keeps the
		// aliasing safe:
		//   1. chat model streams content → MessageEnd commits +
		//      clears the buffers
		//   2. then dispatch runs: read-only calls go concurrent but
		//      never stream, and every StreamingTool lands on the
		//      SEQUENTIAL stream (pinned by
		//      TestNoToolStreamsAndIsReadOnly) → at most one ToolDelta
		//      writer at a time
		//   3. ToolExecEnd clears the buffers again before the next
		//      chat turn streams in
		// NOTE: if a StreamingTool is ever marked ReadOnlyTool it
		// would enter the concurrent set, interleave its deltas with
		// siblings', and get its buffers wiped by a sibling's
		// ToolExecEnd — at that point ToolDelta routing must move to
		// a per-CallID live region keyed off m.activeTools.
		if e.Reasoning {
			m.curReasoning += e.Delta
		} else {
			m.curContent += e.Delta
			// Same long-output guard as chat content: tool-streamed
			// output (the streaming tool's final answer) grows the live block
			// row-for-row like a chat reply, and the inline-renderer
			// freeze doesn't care whose delta filled the buffer.
			if m.shouldChunkCommit() {
				cmds = append(cmds, m.commitChunk())
			}
		}

	case agent.ToolExecEnd:
		// If this was a streaming tool, the live
		// buffers hold what we showed during execution; the tool's
		// full result is about to land in scrollback as a single
		// committed line, so the live preview is now stale and would
		// bleed into the next chat turn's display.
		//
		// Unconditional clear is intentional: a non-streaming tool
		// leaves both buffers empty (nothing ever pushed via
		// ToolDelta), so the assignment is a no-op rather than a
		// bug. Cheaper than adding a "did we stream?" flag.
		m.curContent = ""
		m.curReasoning = ""
		// ToolExecEnd carries Name/Result/Err but not Args/started —
		// look both back up from the active list. We do NOT remove the
		// slot here; it stays visible (rendered with ✓ + locked
		// duration) until handleStreamEnd clears m.activeTools at the
		// end of the turn. See activeTool's doc for why.
		var (
			args             string
			duration         time.Duration
			completionTokens int
		)
		now := time.Now()
		for i, t := range m.activeTools {
			if t.callID == e.CallID {
				args = t.args
				duration = now.Sub(t.started)
				m.activeTools[i].completed = now
				m.activeTools[i].finished = true
				m.activeTools[i].failed = e.Err != nil
				if e.Result != "" {
					matches := completionRe.FindStringSubmatch(e.Result)
					if len(matches) >= 2 {
						fmt.Sscanf(matches[1], "%d", &completionTokens)
						if completionTokens > 0 {
							m.activeTools[i].completionTokens = completionTokens
						}
					}
				}
				break
			}
		}
		line := renderToolResultLine(e.Name, args, e.Result, e.Err, duration, completionTokens)
		cmds = append(cmds, m.appendHistory(line))
		// Session-total tool execution time (parallel read-only batches
		// sum overlapping durations — "time inside tools", not wall time).
		m.toolTime += duration

	case agent.ToolImageAttached:
		// read-vision verdict, one muted line under the batch's tool
		// lines — the same renderer the --resume replay uses.
		cmds = append(cmds, m.appendHistory(renderToolImageLine(toolImageSummary(e))))

	case agent.TurnEnd:
		// Defensive: the normal flow closes the LLM span at the
		// assistant MessageEnd; close here too in case a future path
		// reorders the events.
		if !m.turnStart.IsZero() {
			m.llmTime += time.Since(m.turnStart)
			m.turnStart = time.Time{}
		}
		// Wall-clock turn duration for the footer (spans tool dispatch,
		// unlike the LLM span above).
		if !m.turnClock.IsZero() {
			m.lastTurnDur = time.Since(m.turnClock)
			m.turnClock = time.Time{}
		}
		m.completionTok += e.Usage.CompletionTokens
		m.turns++
		// Lock in cost at the (model, tier) active when the turn settled
		// — see internal/cache doc. Using m.opts.Model rather than a
		// model captured at TurnStart is a deliberate small race: a
		// /model switch while the previous turn is still streaming
		// would mis-attribute that turn's cost. /model is gated to
		// non-streaming state in handleKey so the race is mostly
		// theoretical; the alternative (carry model on TurnEnd events)
		// would propagate plumbing into pkg/agent for negligible win.
		m.opts.Tracker.Record(e.Usage, m.opts.Model, pricing.CurrentTier(time.Now()))
		m.toolCalls += e.ToolCalls

	case agent.AgentEnd:
		// A canceled mid-stream turn (Esc) never reaches TurnEnd or an
		// assistant MessageEnd — close its LLM span so partial stream
		// time still counts. No-op when the last turn settled normally.
		if !m.turnStart.IsZero() {
			m.llmTime += time.Since(m.turnStart)
			m.turnStart = time.Time{}
		}
		if !m.turnClock.IsZero() {
			m.lastTurnDur = time.Since(m.turnClock)
			m.turnClock = time.Time{}
		}
		// Stats footer at turn boundary — gives the user visible
		// "checkpoints" in history for long sessions.
		cmds = append(cmds, m.appendHistory(m.renderTurnFooter()))
		switch e.Finish {
		case agent.FinishTokenBudget:
			cmds = append(cmds, m.appendHistory(styleMuted.Render(i18n.T("view.budget.token"))))
		case agent.FinishWallClock:
			cmds = append(cmds, m.appendHistory(styleMuted.Render(i18n.T("view.budget.wallclock"))))
		case agent.FinishMaxTurns:
			cmds = append(cmds, m.appendHistory(styleMuted.Render(i18n.T("view.budget.maxturns"))))
		}
		m.midTurnStart = time.Time{}

	case agent.CompactStart:
		// Mid-turn compaction (midturn.go): the agent's round is blocked on
		// this handshake. The PreCompact hook fires off the Update goroutine
		// inside the returned Cmd; Ready() releases the summariser call.
		cmds = append(cmds, m.handleMidTurnCompactStart(e)...)

	case agent.CompactCommit:
		// Synchronous on purpose: the agent waits for Ack, and the
		// fork-snapshot + Reset must finish before the round's next request.
		cmds = append(cmds, m.handleMidTurnCompactCommit(e)...)

	case agent.CompactEnd:
		cmds = append(cmds, m.handleMidTurnCompactEnd(e)...)

	case agent.ErrorEvent:
		m.lastErr = e.Err
		// Stream death without MessageEnd (non-retryable error): close
		// the LLM span the same way AgentEnd does. No-op when the error
		// arrived after the span already closed (e.g. finish="length").
		if !m.turnStart.IsZero() {
			m.llmTime += time.Since(m.turnStart)
			m.turnStart = time.Time{}
		}
		if !m.turnClock.IsZero() {
			m.lastTurnDur = time.Since(m.turnClock)
			m.turnClock = time.Time{}
		}
		cmds = append(cmds, m.appendHistory(styleErr.Render("  ! error: "+e.Err.Error())))

	case agent.ModelMigrated:
		// The provider retired the model mid-session (410) and the agent
		// re-issued the turn on the id the gateway named. The turn keeps
		// streaming; the only work here is keeping the two places the
		// model is displayed in step with what is actually being sent —
		// opts.Model (status bar + /model picker's "(current)") and the
		// host's model slot (SetModel), which also lands it in the saved
		// session header at the next save.
		m.opts.Model = e.To
		if m.opts.SetModel != nil {
			m.opts.SetModel(e.To)
		}
		cmds = append(cmds, m.appendHistory(styleMuted.Render(fmt.Sprintf(
			"  ⇄ model retired by the provider: %s → %s%s", e.From, e.To, migratedReason(e.Reason)))))

	case agent.PlanProposalApproved:
		// User approved the proposed plan via the propose tool's
		// picker. Flip into plan-execute substate: permission policy
		// becomes ModeAsk (writes prompt per call) and the mode
		// reminder switches to "plan-execute". Status bar shows
		// PLAN:EXEC in warning colour so the user can see the gate
		// is open. See PRD §2.5.
		_ = e // Steps field reserved for v2 panel rendering
		m.opts.PlanSubstate = "execute"
		if m.opts.SetPlanSubstate != nil {
			m.opts.SetPlanSubstate("execute")
		}
		cmds = append(cmds, m.appendHistory(styleMuted.Render("  ▸ plan approved — write/edit/bash now ask per call")))

	case agent.PlanProposalAdjustRequested:
		// User declined the proposed plan with optional free-text
		// feedback. Stay in plan-analyze (permission policy unchanged
		// at ModePlan). The propose tool's result string already
		// instructs the model to re-think; nothing else to wire here.
		m.opts.PlanSubstate = "analyze"
		if m.opts.SetPlanSubstate != nil {
			m.opts.SetPlanSubstate("analyze")
		}
		msg := "  ▸ plan rejected — re-thinking"
		if e.Feedback != "" {
			msg += " (feedback: " + truncateOneLine(e.Feedback, 60) + ")"
		}
		cmds = append(cmds, m.appendHistory(styleMuted.Render(msg)))

	case agent.PlanProposalCancelled:
		// User aborted /plan entirely from the propose picker. Same
		// effect as toggling /plan off manually: permission to
		// ModeAsk, mode label cleared, status bar drops the PLAN
		// badge.
		m.opts.Plan = false
		m.opts.PlanSubstate = ""
		m.opts.PlanSteps = nil
		m.opts.PlanCurrentIdx = -1
		if m.opts.SetPlan != nil {
			m.opts.SetPlan(false)
		}
		m.refreshPlaceholder()
		cmds = append(cmds, m.appendHistory(styleMuted.Render("  ▸ plan cancelled — exited /plan mode")))

	case agent.PlanStepUpdated:
		// Live task-list mutation from the `plan` tool. Mirror into
		// Options so View() can re-render the fixed task-list block
		// and the status bar can show the done/total counter. No
		// scrollback line — the rendered block IS the update; spamming
		// scrollback on every step change would drown the conversation.
		m.opts.PlanSteps = e.Steps
		m.opts.PlanCurrentIdx = e.CurrentIdx
	}

	return cmds
}

// shouldChunkCommit reports whether the assistant live block (label +
// reasoning + content) has grown past chunkThreshold rendered rows —
// i.e. continuing would exceed the terminal height and break the
// inline renderer's cursor-up positioning (the long-reply freeze: the
// screen stops showing new deltas even though the stream continues).
//
// Fence guard: while inside an unclosed ``` code block we defer the
// split so the segment boundary doesn't land mid-code-block (glamour
// would render an unterminated fence). The deferral is bounded —
// at 2x the threshold an unclosed fence can no longer stall chunking.
func (m Model) shouldChunkCommit() bool {
	if m.chunkThreshold <= 0 {
		return false
	}
	rows := 1 // label row
	if m.curReasoning != "" {
		if m.showReasoning {
			// Estimate follows the folded render shape (view.go
			// foldReasoningTail): header row + tail rows, NOT the full
			// wrapped body — the live view folds, and counting unfolded
			// rows would chunk-commit right after the first content
			// delta of a long-reasoning turn ("one-character first
			// segment" bug, the same shape-rule as hidden reasoning).
			rows += strings.Count(foldReasoningTail(m.curReasoning, m.width, m.reasoningTailRows()), "\n") + 2
		} else {
			// Hidden reasoning renders as a single placeholder line
			// ("▸ reasoning… (Ctrl+R to toggle)") — counting the full
			// reasoning body here would over-estimate the live block
			// and chunk-commit after the FIRST content delta of an
			// effort:max turn (reasoning streams first, often longer
			// than the threshold).
			rows++
		}
	}
	if m.curContent != "" {
		rows += strings.Count(wrap(m.curContent, m.width-2), "\n") + 1
	}
	if rows < m.chunkThreshold {
		return false
	}
	if unclosedFence(m.curContent) && rows < m.chunkThreshold*2 {
		return false // wait for the code block to close
	}
	return true
}

// commitChunk commits the current assistant live block to scrollback
// and resets the live buffers so streaming continues with a short live
// region. The first segment renders with "▸ seek"; later ones carry
// "▸ seek (续)" so the scrollback reads as one reply in pieces.
//
// Reasoning is deliberately NOT rendered in segments: the "▸ reasoning
// hidden — Ctrl+R to toggle" line is a streaming-only interaction hint
// (there is nothing to toggle after commit), and shown reasoning would
// blow up each segment. It lands exactly once, at the end of the final
// segment, via MessageEnd's e.Message.ReasoningContent.
func (m *Model) commitChunk() tea.Cmd {
	label := "▸ seek"
	if m.chunked {
		label = "▸ seek (续)"
	}
	line := renderAssistantBlockLabel(m.curContent, "", m.showReasoning, m.width, m.md, label)
	m.curContent = ""
	m.curReasoning = ""
	m.chunked = true
	return m.appendHistory(line)
}

// unclosedFence reports whether s contains an odd number of ``` fences
// — i.e. a code block is open at the end of s.
func unclosedFence(s string) bool {
	return strings.Count(s, "```")%2 == 1
}

// handleCompactDone reacts to the summariser's response: on success,
// forks the session to preserve the full history, then resets the
// agent to a two-message summary so the conversation can continue
// with a fresh context window.
//
// Session chain after compact:
//
//	<old-id>  (full history, preserved on disk) ← ParentID
//	<new-id>  (summary pair, active session)    → continues here
//
// The chain is traversable via --resume and visible in --list, so no
// history is ever permanently lost.
func (m *Model) handleCompactDone(msg compactDoneMsg) []tea.Cmd {
	// Clear the re-entry latch first: whichever way this compaction
	// resolved, the next stream-end is allowed to try again.
	m.compacting = false
	if msg.err == nil {
		// A 200 with a blank summary must not replace the history: the
		// --no-save branch below resets the agent itself, outside
		// ForkSnapshot's own check, so the refusal happens here for both.
		// The call was still billed, so its usage is folded in first (no
		// Seal: the history is unchanged, so ctx% keeps its reading).
		if err := compact.Usable(msg.summary); err != nil {
			if m.opts.Tracker != nil {
				m.opts.Tracker.Record(msg.usage, m.opts.Model, pricing.CurrentTier(time.Now()))
			}
			msg.err = err
		}
	}
	if msg.err != nil {
		return []tea.Cmd{m.appendHistory(styleErr.Render("  ! compact failed: " + msg.err.Error()))}
	}
	if m.opts.Agent == nil {
		return nil
	}
	// Fold the summariser's own usage into the cumulative tracker so
	// the cost line in the status bar stays honest — the compact call
	// is a real billed request. Then Seal: the summariser's prompt WAS
	// the pre-compact context, and leaving it as the most recent turn
	// pinned the status bar's ctx% at the old full-history reading
	// until the next turn. Sealing keeps the totals but re-bases ctx%
	// on the post-compact context (the first turn in the child session).
	if m.opts.Tracker != nil {
		m.opts.Tracker.Record(msg.usage, m.opts.Model, pricing.CurrentTier(time.Now()))
		m.opts.Tracker.Seal()
	}

	var snapshotID string

	// The snapshot → fork → reset → write-child dance lives in
	// internal/compact, shared with the print/json lane's process-end check.
	// It is one implementation on purpose (ordering + the bootstrap wording
	// are wire-visible); see that package's doc.
	//
	// With persistence off there is no snapshot, so there is no fork either:
	// manual /compact still replaces the history (the user asked for it,
	// knowing --no-save). Auto-compact never reaches here without a session
	// (maybeAutoCompact refuses).
	if m.opts.Session != nil && m.opts.Store != nil {
		snapshotID = m.opts.Session.ID
		child, err := compact.ForkSnapshot(m.opts.Session, m.opts.Store, m.opts.Agent, msg.summary,
			m.fillSessionHeader,
			func(child *session.Session) {
				// Adopt the fork, then zero the counters so the child's header
				// reflects only post-compact activity (fillSessionHeader reads
				// them).
				m.opts.Session = child
				m.resetSessionCounters()
			})
		if err != nil {
			// A failed snapshot Save aborts (nothing was reset — the history
			// is intact); a failed child Save leaves the run on the in-memory
			// summary pair with a stale disk copy. Both are scrollback errors,
			// same posture persistSession has always had.
			if child == nil {
				return []tea.Cmd{m.appendHistory(styleErr.Render("  ! compact failed: " + err.Error()))}
			}
			m.lastErr = err
		}
	} else {
		m.opts.Agent.Reset(compact.Bootstrap(msg.summary))
	}

	// Remember the post-compact history size so the next few turns can't
	// immediately re-trigger on the same tiny history.
	m.compactedMsgs = len(m.opts.Agent.Messages())

	var notice string
	if snapshotID != "" && m.opts.Session != nil {
		notice = fmt.Sprintf(
			"compacted: snapshot %s → continuing on %s (%d prompt + %d completion tokens)",
			snapshotID, m.opts.Session.ID,
			msg.usage.PromptTokens, msg.usage.CompletionTokens)
	} else {
		// --no-save: no fork, just report token cost.
		notice = fmt.Sprintf(
			"compacted: history replaced with summary (%d prompt + %d completion tokens)",
			msg.usage.PromptTokens, msg.usage.CompletionTokens)
	}
	// Trace the compaction as a fact: how often history gets rewritten is
	// one half of "is the context budget tuned right", and the prompt-token
	// count is what makes the answer numeric instead of anecdotal. Detail
	// names the trigger so auto vs manual stays separable; dur_ms is how
	// long the user actually waited (hook + summariser call).
	m.traceEventDur(uitrace.EventCompact, msg.trigger, 0, msg.usage.PromptTokens, msg.elapsed.Milliseconds())
	return []tea.Cmd{m.appendHistory(styleMuted.Render(notice))}
}

// fillSessionHeader is the session-header projection WITHOUT the write: it
// stamps Messages/counters/usage/model/posture onto sess. Split out of
// persistSession so the compact fork (internal/compact, which owns the
// write ordering) can stamp the same fields at the same moments.
func (m *Model) fillSessionHeader(sess *session.Session) {
	if sess == nil || m.opts.Agent == nil {
		return
	}
	sess.Messages = m.opts.Agent.Messages()
	sess.Turns = m.turns
	sess.ToolCalls = m.toolCalls
	if m.opts.Tracker != nil {
		sess.Usage = m.opts.Tracker.Cumulative()
	}
	sess.Model = m.opts.Model
	sess.Yolo = m.opts.Yolo
	// Persist the /plan toggle so -resume inherits it. Yolo was already
	// written here; Plan was not, so a session that entered /plan mid-run
	// resumed as "plan off" — the header projection of the workflow axis
	// never reflected runtime changes (c_n2k6qi §1.1, fixed here as the
	// persist side of the same wire-through gap reconstruct had).
	sess.Plan = m.opts.Plan
	sess.Effort = m.opts.Effort
	// Persist the active /goal so -resume continues it; empty when no goal
	// is running (clearGoal zeroes goalCond), which clears it on disk.
	sess.Goal = m.goalCond
}

// persistSession snapshots the agent's current state onto Options.Session
// and writes it. No-op when Session / Store / Agent is missing (ephemeral
// run / --no-save).
func (m *Model) persistSession() {
	if m.opts.Session == nil || m.opts.Store == nil || m.opts.Agent == nil {
		return
	}
	m.fillSessionHeader(m.opts.Session)
	if err := m.opts.Store.Save(m.opts.Session); err != nil {
		// Surface to scrollback so the user knows persistence broke;
		// they can keep working but should investigate before losing
		// the session.
		// We can't tea.Println from a pointer-receiver helper without
		// returning a Cmd — so just stash on lastErr and let View
		// pick it up on next render.
		m.lastErr = err
	}
}

// migratedReason renders the provider's own wording for a retired model
// as a parenthetical, or "" when it sent none. Display only; the
// phrasing is presenter prose, not wire format.
func migratedReason(reason string) string {
	reason = truncateOneLine(strings.TrimSpace(reason), 120)
	if reason == "" {
		return ""
	}
	return " (" + reason + ")"
}

// truncateOneLine collapses newlines and clips the result to n chars.
// Uses rune-level slicing so multi-byte UTF-8 characters (Chinese, emoji,
// etc.) are never split mid-sequence — see docs/pitfalls.md "s[:n] on a
// multi-byte UTF-8 string produces broken runes".
func truncateOneLine(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

func (m Model) renderTurnFooter() string {
	c := m.opts.Tracker.Last()
	// Cost is the locked-in amount from when this turn was recorded —
	// not a re-derivation against the current model/tier. Avoids the
	// "switched model mid-turn → footer shows wrong dollars" race.
	cost := pricing.FormatCost(m.opts.Tracker.LastCost())

	var cacheNote string
	if c.PromptTokens > 0 && c.PromptCacheHitTokens > 0 {
		pct := int(float64(c.PromptCacheHitTokens) / float64(c.PromptTokens) * 100)
		cacheNote = fmt.Sprintf(" (%d%% cache)", pct)
	}

	// Leading \n separates the footer from the assistant block above it
	// (appendHistory strips trailing newlines, so the blank line lands
	// between them); the ┈ prefix + · separators distinguish it from the
	// status bar's data-line language — the footer is a turn-boundary
	// checkpoint in history, not a live status row. lastTurnDur is the
	// wall-clock length of the just-finished turn (LLM + tool dispatch).
	dur := ""
	if m.lastTurnDur > 0 {
		dur = " · " + formatStreamElapsed(m.lastTurnDur)
	}
	return styleMuted.Render(fmt.Sprintf(
		"\n  ┈ turn %d · %d tools · ↑%s prompt%s · ↓%s tok · %s%s",
		m.turns, m.toolCalls,
		formatTokensK(c.PromptTokens), cacheNote,
		formatTokensK(c.CompletionTokens), cost, dur))
}
