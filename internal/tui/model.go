// Package tui implements seek's interactive front-end as an inline
// Bubble Tea program (no alt-screen).
//
// Architecture (M4.5 — inline mode):
//
//	scrollback (terminal-native, immutable once committed)
//	├── welcome banner             ← printed once before tea starts
//	├── > user prompt              ← committed via tea.Println on submit
//	├── [tool] read main.go → ok   ← committed via tea.Println on ToolExecEnd
//	├── ▸ seek: complete reply…    ← committed via tea.Println on MessageEnd
//	└── > next prompt
//
//	live region (View(), redrawn each Update — volatile)
//	├── ↳ read("main.go") …        ← active tools, removed on completion
//	├── ▸ seek: streaming text…    ← growing assistant response
//	├── ──────────────────
//	├── > _                        ← input
//	└── status: …                  ← single status line
//
// The split lets us reuse the terminal's native scrollback for history
// (no in-memory viewport, no PgUp/PgDn juggling, mouse selection works
// across any committed content) while keeping a fixed-position input
// area and a live status line.
package tui

import (
	"context"
	"os"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/whyiyhw/seek/internal/agenttypes"
	"github.com/whyiyhw/seek/internal/askuser"
	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/checkpoint"
	"github.com/whyiyhw/seek/internal/glamour"
	"github.com/whyiyhw/seek/internal/goal"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/keymap"
	"github.com/whyiyhw/seek/internal/memory"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/internal/routines"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/skill"
	"github.com/whyiyhw/seek/internal/skilldistill"
	"github.com/whyiyhw/seek/internal/subagent"
	"github.com/whyiyhw/seek/internal/suggester"
	"github.com/whyiyhw/seek/internal/titlesug"
	"github.com/whyiyhw/seek/internal/uitrace"
	"github.com/whyiyhw/seek/internal/worktree"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/deepseek"

	"golang.org/x/term"
)

// AgentClient is the subset of *agent.Agent that the TUI actually
// calls. Defined here (consumer-side interface, Go convention) so
// tests can substitute a fakeAgent without spinning up the real HTTP
// client + event loop. *agent.Agent implements this structurally —
// production callers in cmd/seek pass `*agent.Agent` as before with
// zero changes.
//
// Keep this interface minimal — every method added here is one more
// hop the fake has to implement. Only add a method when production
// code in this package calls it; methods like SetModeLabel that are
// called from cmd/seek belong on the concrete *agent.Agent, not here.
type AgentClient interface {
	Prompt(ctx context.Context, text string, images ...deepseek.ImagePart) <-chan agent.Event
	Messages() []deepseek.Message
	Reset(history []deepseek.Message)
	Summarise(ctx context.Context) (string, deepseek.Usage, error)
	SetModel(string)
	SetEffort(string)
}

// predictionAttacher is an OPTIONAL sibling interface (CLAUDE.md
// "Sink interfaces: don't break the main contract"). The TUI's
// suggestionReadyMsg handler type-asserts and only attaches when the
// agent supports it; fake agents in tests don't need to implement it.
// *agent.Agent satisfies this structurally.
type predictionAttacher interface {
	AttachPredictedNext(text string)
}

// filePrompter is an OPTIONAL sibling interface in the same shape:
// the submit path type-asserts it only when ExpandFiles produced
// document parts (feature-deepseek-app-api F3), so fakes without
// document support keep compiling and their files simply don't ride.
// *agent.Agent satisfies this structurally.
type filePrompter interface {
	PromptFiles(ctx context.Context, text string, images []deepseek.ImagePart, files []deepseek.FilePart) <-chan agent.Event
}

// midTurnInjector is the OPTIONAL sibling interface for delivering a
// user message at the NEXT inference boundary of the in-flight round
// instead of waiting for the whole round to return (pkg/agent/inject.go).
//
// Sibling, not a new AgentClient method: the fake agents in tests are
// numerous and none of them care about injection — with the optional
// shape they keep compiling and simply take the queuedText fallback,
// which is exactly the pre-feature behaviour. *agent.Agent satisfies
// this structurally.
type midTurnInjector interface {
	// QueueUserMessage reports false when nothing is in flight or a cap
	// would be exceeded; the caller then falls back to queuedText /
	// steerStream rather than dropping the text.
	QueueUserMessage(text string) bool
}

// Options bundles everything cmd/seek hands the TUI. Hooks let in-app
// slash commands (/reset, /model, /yolo) update host-owned state.
type Options struct {
	Agent   AgentClient
	Tracker *cache.Tracker
	Model   string
	Yolo    bool
	Plan    bool
	CWD     string
	Ctx     context.Context // cancelled on SIGINT
	// ExpandInput, if set, is the submit-time image router
	// (feature-vision D4): receives the CURRENT model id (images are
	// legal only on vision models) and the raw input text; returns
	// the text with in-band marker blocks appended plus the image
	// parts to attach to the outgoing user message. nil = identity.
	ExpandInput func(model, text string) (string, []deepseek.ImagePart)

	// ExpandFiles, if set, is the submit-time document router
	// (feature-deepseek-app-api F3): same station as ExpandInput, one
	// step later — file marker blocks append after image markers. The
	// hook uploads inline, so the parse fee and file_id settle before
	// the prompt leaves; it never errors — failures arrive as in-band
	// notes. nil = identity.
	ExpandFiles func(ctx context.Context, model, text string) (string, []deepseek.FilePart)

	// GoalJudge backs the `/goal` loop (M-goal.2): after each turn it
	// assesses whether the goal condition is met. nil = `/goal` is
	// unavailable (the command reports so rather than crashing).
	GoalJudge goal.Judge

	// ResumeGoal, when non-empty, re-arms a /goal loop on startup (read
	// from the resumed session's Goal field, M-goal.3) and auto-continues
	// it. Empty for fresh sessions / no active goal.
	ResumeGoal string

	// GrabImage, if set, tries to grab an image off the OS clipboard on
	// Ctrl+V (M-imgpaste.2): returns a temp PNG path on success, or an
	// error (clipimage.ErrNoImage / ErrNoGrabber) so the TUI falls back to
	// text paste. nil = image paste disabled (text-only Ctrl+V).
	GrabImage func(context.Context) (string, error)

	// GlamourStyle is pre-detected by cmd/seek so we don't trigger an
	// OSC 11 query under bubbletea (see PRD §4.9 / pitfalls #5).
	GlamourStyle string

	// Theme is the resolved color theme: "dark" or "light" (never "auto").
	// Controls both glamour and lipgloss palettes.
	Theme string

	// ApprovalCh delivers per-call approval requests from the
	// permission policy. nil = no inline approval (e.g. --yolo at
	// startup); the TUI just won't listen.
	ApprovalCh <-chan permission.ApprovalRequest

	// AskUserCh delivers per-call ask_user requests from the
	// askuser.Policy. nil = the ask_user tool is unavailable; the
	// tool returns ErrDisabled when called.
	AskUserCh <-chan askuser.Request

	// AskUserBatchCh (v2) delivers multi-question batch requests
	// from askuser.Policy.AskBatch. Carries the full Batch and a
	// Reply channel that receives []Answer aligned by question
	// index. The TUI renders this as a stack: answered questions
	// dim out, the current one shows the active picker, pending
	// ones show as placeholders. nil = the v2 batch path is
	// unavailable (the ask_user tool's executeBatch falls back
	// to ErrDisabled).
	AskUserBatchCh <-chan askuser.BatchRequest

	// Session + Store, when both non-nil, enable auto-save: after
	// every agent stream ends the current Session snapshot is
	// persisted via Store.Save. nil for ephemeral runs (--no-save).
	Session *session.Session
	Store   *session.Store

	// Checkpoint is the v3 safety-net Manager (PRD docs/prd/
	// feature-checkpoint.md). nil for ephemeral runs / disabled.
	// The TUI uses it to back /checkpoints, /restore, /undo, /redo
	// without re-resolving the session each call.
	Checkpoint *checkpoint.Manager

	// UITrace, when non-nil, records one JSONL row per user-interaction
	// fact (boundary injection, queue, steer, withdraw, Esc, compact,
	// goal verdict) to ~/.seek/ui-trace.jsonl. nil = tracing off
	// (--no-save, tests, embedders that don't want local telemetry).
	//
	// Local-only: seek never uploads it. See internal/uitrace for why
	// this data can't be folded from the transcript — a steered message
	// and an injected one are byte-identical `user` rows on disk.
	UITrace *uitrace.Writer

	// Subagents is the v5 柱 G orchestrator (PRD docs/prd/
	// feature-subagent.md). nil in --no-save mode or when
	// session-persistence is otherwise unavailable; the /agents
	// slash command and the status-bar agent badge both gate on
	// nil-check and report "unavailable" rather than crash. Reads
	// only — the TUI does NOT call Spawn or Kill from this
	// reference in M11.0 (interactive kill lands with the picker
	// upgrade in v0.6.x dot release).
	Subagents *subagent.Manager

	// SubagentWake is the background-completion wake signal
	// (feature-orchestration PRD §4.1 D2), wired from
	// subagent.Manager.WakeCh by cmd/seek. A receive fires
	// subagentWakeMsg so the loop refreshes the agents badge and
	// prints the "background agent finished" hint — the same
	// channel-wake idiom as ObserveResultChan. nil when Subagents
	// is nil; the wake handler also nil-checks.
	SubagentWake <-chan struct{}

	// Worktrees is the v5 柱 G M11.1 worktree Manager (feature-
	// subagent.md §3.8). nil when seek runs outside a git repo
	// (cmd/seek skips Manager construction in that case) — the
	// /worktrees panel renders an "unavailable" hint rather
	// than crash. Like Subagents, this is read-only from the
	// TUI: cleanup/creation goes through enter/exit_worktree
	// tools.
	Worktrees *worktree.Manager

	// Keymap is the v3 柱 C user-customisable keybindings table
	// (PRD docs/prd/archive/feature-tui-ergonomics.md §4). nil = use the
	// hard-coded defaults from internal/keymap.NewDefault(); the TUI
	// resolves through m.keymap() which always returns non-nil so
	// existing tests don't need to construct one.
	Keymap *keymap.KeyMap

	// Suggester is the v4 柱 D side-channel predictor (PRD docs/prd/
	// feature-suggested-reply.md). nil = disabled (—no-suggest or
	// `suggest_reply: false`); the TUI silently skips spawning the
	// prediction goroutine on stream-end. Tests can leave nil; the
	// prediction integration is opt-in by Options not by default.
	Suggester *suggester.Predictor

	// TitleSuggester, when non-nil, names the session after its first
	// natural turn with ONE cheap side-channel call; the result is
	// persisted in the session header (human rename still wins). nil =
	// auto-title off (--no-title / auto_title:false / non-DeepSeek lane).
	// A func, not a *deepseek.Client, so tests inject a counting fake
	// and cmd/seek wires it to titlesug.Generate.
	TitleSuggester func(ctx context.Context, history []deepseek.Message) string

	// Skills is the loaded skill registry — used by /skills to print
	// the inventory. nil = no skills available; /skills handles that.
	Skills *skill.Set

	// SkillsDisabled freezes the skill surface for the session
	// (`seek --isolated`, judge-engine 缺口③). When true, /clear must
	// not hot-reload skills: the whole point of the switch is that no
	// skill file on this machine reaches the prompt or the registry,
	// and a reload would quietly undo it mid-session.
	SkillsDisabled bool

	// AgentTypes is the typed-agent definition registry
	// (feature-orchestration.md P2), loaded once at session start by
	// cmd/seek. Read-only from the TUI: /agents types lists it, and
	// the default /agents view appends a hint line when custom
	// (non-builtin) types exist. nil = not wired (--no-save paths);
	// /agents types reports "unavailable" rather than crash. Hot
	// reload is deliberately absent — schema bytes freeze per process
	// for the prefix cache, so type definitions load once per session.
	AgentTypes *agenttypes.Set

	// Webhook is the v6 柱 M push dispatcher (feature-mobile-push.md),
	// reused here for the interactive extension: when an interactive turn
	// runs at least SessionNotifySeconds, seek fires a "session.completed"
	// event so a configured webhook can ping the user's phone. nil = no
	// push webhooks configured. Best-effort, same contract as cron.
	Webhook routines.WebhookDispatcher

	// SessionNotifySeconds is the duration gate for the interactive push:
	// only turns lasting at least this long notify (so quick back-and-
	// forth doesn't spam). 0 = interactive notify disabled. Resolved from
	// config.SessionNotifySecondsOrDefault() (default 60) by cmd/seek.
	SessionNotifySeconds int

	// AutoCompactAt resolves the auto-compact trigger in tokens for a
	// model id, or 0 when the feature is off. A func, not a value, for
	// the same reason SessionID is: /model switches the window mid-
	// session, and a fraction-configured trigger must follow it. Wired
	// to config.Config.AutoCompactThreshold (which also honours
	// $SEEK_AUTO_COMPACT) by cmd/seek; nil = never auto-compact.
	AutoCompactAt func(model string) int

	// Hooks is the parent session's in-process hook registry
	// (feature-orchestration D15 trigger wiring). The TUI fires two
	// observers through it: PreCompact from cmdCompact (before the
	// summariser call) and Notification from the ask_user picker
	// handlers. nil = no observation (tests); every dispatch helper
	// is nil-safe.
	//
	// Both are fired inside tea.Cmds, never on the Update goroutine —
	// a shell hook may block for its full timeout, and the TUI loop
	// must stay responsive.
	Hooks *hooks.Registry

	// ProviderName, when non-empty, means a second-tier provider is active
	// (Anthropic, OpenAI, Gemini, or a compatible endpoint). The TUI
	// renders a banner warning that DeepSeek-exclusive features are disabled.
	// Empty string = DeepSeek (no banner).
	ProviderName string

	// OpenCodeModels, when set, is the live OpenCode Go catalogue: the
	// compiled baseline with any cached/refreshed snapshot installed on
	// top (internal/opencatalog). The /model picker prefers it over the
	// static table so ids added by a refresh show up without a rebuild.
	// nil = use internal/tui's compiled list.
	OpenCodeModels func() []pricing.OpenCodeGoModel

	// RefreshOpenCodeModels forces a catalogue refresh for `/model
	// refresh`; it runs inside a tea.Cmd, so it may block. nil = the
	// subcommand reports "unavailable".
	RefreshOpenCodeModels func(ctx context.Context) (int, error)

	RebuildAgent func() (*agent.Agent, error)
	SetModel     func(string)
	SetYolo      func(bool)
	// AlwaysAllowKind grants the per-Kind session allowlist behind the
	// approval prompt's "[a] always: <kind>" answer (wired to
	// permission.Policy.SetAlwaysAllow by cmd/seek). Deliberately
	// narrower than SetYolo: approving one edit must not unlock bash.
	// nil = the [a] answer degrades to allow-once.
	AlwaysAllowKind func(permission.Kind)
	// AlwaysDenyKind is [d]'s mirror of AlwaysAllowKind: deny now and
	// refuse this Kind without asking for the rest of the session
	// (wired to permission.Policy.SetAlwaysDeny). nil = [d] degrades
	// to deny-once.
	AlwaysDenyKind func(permission.Kind)
	SetPlan        func(bool)
	// SetPlanSubstate notifies the host about plan-mode substate
	// transitions triggered by the propose tool (PRD §2.5):
	//
	//   "analyze" → permission stays ModePlan, reminder = plan-analyze
	//   "execute" → permission flips to ModeAsk,   reminder = plan-execute
	//   ""        → equivalent to SetPlan(false)
	//
	// The host (cmd/seek) is responsible for the actual permission /
	// mode-label side effects; this callback is just the signal.
	// nil = no host integration (status bar still updates locally).
	SetPlanSubstate func(string)

	// PlanSubstate mirrors the live substate ("" | "analyze" |
	// "execute"). Updated by /plan (cmdPlan sets "analyze" on entry,
	// "" on exit) and by the propose tool's events flowing through
	// applyAgentEvent. Read by the status bar; only meaningful when
	// Plan=true.
	PlanSubstate string

	// PlanSteps is the live task list owned by the `plan` tool. Seeded
	// when the user approves a propose() call and mutated by every
	// plan(start|complete|skip) call. Rendered as a fixed block at
	// the top of the live region whenever non-empty; the status bar
	// shows "done/total" alongside the PLAN:EXEC badge.
	PlanSteps []agent.PlanStep
	// PlanCurrentIdx is the 0-based index of the in_progress step, or
	// -1 when no step is active.
	PlanCurrentIdx int

	// RevokePlanPreApproval is called when the user Esc's a stream
	// (or /plan-off's mid-execute) so the host can clear the
	// permission policy's per-step pre-approval flag. Without this
	// hook, an Esc'd batch step would leave the gate open across the
	// next user prompt — the user would expect that prompt to gate
	// writes again. nil = no host wiring (e.g. tests); the TUI just
	// won't call it.
	RevokePlanPreApproval func()
	// SetEffort updates the host-owned sessionEffort. The TUI mirrors the
	// new value into m.opts.Effort + Session.Effort (via persistSession)
	// so the status bar refreshes and the next save captures the choice.
	// nil disables /effort; the command surfaces an unsupported message.
	SetEffort func(string)

	// Effort mirrors the session's reasoning_effort override ("" |
	// "high" | "max"). Read by the status bar and the /effort command;
	// written by /effort through SetEffort.
	Effort string

	// MemoryProject is the M-layer handle for this session. nil = memory
	// is unavailable (e.g. --no-save, load failure); /distill surfaces a
	// helpful error instead of running.
	MemoryProject *memory.Project

	// Distiller runs the reasoner pass that turns history → candidates.
	// nil disables /distill (same effect as MemoryProject being nil).
	Distiller *memory.Distiller

	// SkillDistiller runs the /distill skill segment: history → skill
	// DRAFT candidates (feature-skill-distill M-SD1). nil (or Skills
	// nil) disables the skill segment — /distill then only distills M
	// entries, exactly as before the feature existed.
	SkillDistiller *skilldistill.Distiller

	// DraftsUserDir overrides the user skills tree the drafts area
	// lives under (<UserDir>/.drafts/). Empty = paths.UserSkills().
	// Tests inject a tempdir so draft writes never touch the real
	// ~/.seek; production leaves it empty.
	DraftsUserDir string

	// ObserveResultChan receives async memory_observe filter results
	// from background goroutines. nil = observe unavailable.
	ObserveResultChan <-chan memory.ObserveResult
}

// activeTool is one in-flight or finished tool call of the current
// turn. Finished slots are kept in the list until stream end so the
// collapsed live-status line can count them ("✓ N done") and
// ToolExecEnd can look up the slot to stamp completion fields.
//
// Rendering is a SINGLE live-status line (see View): the first
// still-running tool with a spinner + elapsed, plus done/failed
// counters — NOT one line per tool. The authoritative per-tool record
// is the `↳ name(args) → N bytes` line committed to scrollback at
// ToolExecEnd; the live line only answers "what's running now + how
// many finished". A constant one-line height is what keeps the input
// from twitching as tools complete (the old per-tool slot rendering
// achieved the same by keeping finished rows visible, at the cost of
// a growing tool zone).
type activeTool struct {
	callID           string
	name             string
	args             string
	started          time.Time
	completed        time.Time // zero = still running; set at ToolExecEnd
	completionTokens int       // set at ToolExecEnd; 0 before that
	finished         bool      // ToolExecEnd has fired for this slot
	failed           bool      // ToolExecEnd carried Err; set alongside finished
}

type Model struct {
	opts Options

	input   textarea.Model
	spinner spinner.Model

	// Live (volatile) state — everything in here gets cleared once the
	// turn commits to scrollback. View() reads only from these fields.
	curContent   string
	curReasoning string
	activeTools  []activeTool

	// Prompt history for ↑/↓. historyIdx == -1 means "at the live
	// input"; while navigating, savedDraft holds whatever the user
	// had typed before they started recalling so ↓-past-the-latest
	// restores it.
	promptHistory []string
	historyIdx    int
	savedDraft    string

	// suggestedReply is the v4 柱 D side-channel prediction of the
	// user's next message. Set by suggestionReadyMsg; cleared on
	// Tab accept, on Enter submit, or invalidated (kept in field
	// but suggestedReplyValid=false) when the user starts typing.
	// Empty string = no active suggestion.
	suggestedReply string
	// suggestedReplyValid gates rendering: true → show the muted
	// "↳ tab: ..." hint; false → suppress even if suggestedReply is
	// non-empty (we still keep the text for stats / debugging).
	suggestedReplyValid bool
	// suggestedReplyTurn is the assistant turn index this prediction
	// targets — used by Update to drop late-arriving predictions
	// when the user has already moved past that turn.
	suggestedReplyTurn int

	// titleRequested gates the one-shot auto-title: once a generation
	// Cmd has been scheduled for the current session, no later streamEnd
	// (or resumed-session Init) schedules another. Cleared when the
	// session actually changes (/clear, /branch, /compact fork) via
	// resetSessionCounters so a genuinely new session can be named.
	titleRequested bool

	stream    <-chan agent.Event
	streaming bool

	// compacting is true while an automatic /compact's summariser call is
	// in flight. It gates re-entry (a second stream-end must not start a
	// second summariser against the same history) and is cleared by
	// handleCompactDone on both the success and failure paths.
	compacting bool

	// compactedMsgs is len(Agent.Messages()) right after the last
	// successful compaction. Auto-compact refuses to fire again until at
	// least one further exchange has landed — without it a very low
	// trigger would re-summarise the just-compacted three-message history
	// on every turn, paying a full summariser request each time.
	compactedMsgs int

	// midTurnStart is when the in-flight mid-turn compaction was announced
	// (CompactStart) — the dur_ms its ui-trace row carries. Zero between
	// compactions; cleared at commit/end.
	midTurnStart time.Time

	// cancelStream cancels the context that backs the in-flight
	// agent.Prompt. Triggered by Esc; cleared on streamEndMsg.
	cancelStream context.CancelFunc
	// userCanceled distinguishes "user pressed Esc" from "stream
	// ended naturally" so streamEndMsg can print an interrupt notice.
	userCanceled bool

	// queuedText holds a user message submitted via Enter while a stream
	// is in flight. Auto-sent as the next prompt once the agent loop
	// reaches finish_reason=stop (i.e. streamEndMsg fires WITHOUT
	// userCanceled). Cleared by Esc, by being sent, or by being
	// overwritten by a subsequent Enter during the same stream.
	//
	// Since the mid-turn injection path landed (inject.go), Enter while
	// streaming first tries Agent.QueueUserMessage: if the agent accepts
	// it the text lands at the next tool-batch boundary and this field
	// is never touched. It remains the fallback for agents without that
	// capability (fakes, and any lane that doesn't implement it).
	queuedText string
	// pendingSteerText holds a user message submitted via Alt+Enter
	// while a stream is in flight. Triggers cancelStream() immediately;
	// streamEndMsg then submits this text as the next prompt — i.e.
	// the current turn is dropped (Repair() cleans any orphan tool_calls
	// in the agent's history) and the steer message replaces it.
	//
	// Alt+Enter ALSO tries the injection path first: steering by
	// discarding the turn is the expensive meaning, so it is now the
	// fallback for when the agent can't take an injection.
	pendingSteerText string

	// injectedPreview remembers the last mid-turn injection that the
	// agent accepted but has not yet reported committing. The queue hint
	// renders it so the user sees "your text is on its way in" between
	// the keystroke and the boundary. Cleared when agent.InjectedMessage
	// arrives (the text is now in history) or on Esc (abandoned).
	injectedPreview string

	// --- /goal loop state (M-goal.2) -------------------------------------
	// When goalActive, after each turn ends naturally the judge assesses
	// whether goalCond is met; if not, the next turn auto-submits a
	// Continuation. Single-agent dual of autopilot. Cleared on met / cap /
	// stall / Esc-cancel / `/goal clear`.
	goalActive bool
	goalCond   string
	goalTurns  int       // submits completed in this goal so far
	goalStalls int       // consecutive no-tool-call turns
	goalStart  time.Time // for the status-bar elapsed readout
	goalCaps   goal.Caps
	// goalToolsBase snapshots m.toolCalls at the start of the current goal
	// turn, so turnTools = m.toolCalls-base gives this turn's progress.
	goalToolsBase int
	// goalLastTurnTools is this turn's tool count, captured at stream-end
	// for the verdict handler's stall check.
	goalLastTurnTools int
	// lastAssistantText is the most recent assistant message's text,
	// captured at MessageEnd — fed to the judge as "the latest work".
	lastAssistantText string

	// pastedContent stores the full content of a multi-line paste when
	// the textarea display is folded to a placeholder. The marker text
	// stays in the input until Enter is pressed, at which point the
	// marker is replaced with pastedContent before submission.
	// Empty = not folded.
	pastedContent   string
	pastedLineCount int

	// pastedImagePath holds the temp PNG grabbed from the clipboard on
	// Ctrl+V (M-imgpaste.2). The input shows an image fold marker; on submit
	// resolvePasteInInput swaps the marker for `@<pastedImagePath>` so the
	// vision input router (ExpandInput) attaches the image natively. Empty =
	// no pending pasted image.
	pastedImagePath string

	// lastInputRunesAt records when the main textarea last received typed
	// or pasted runes. Enter within pasteEnterGap of this timestamp is
	// treated as an intra-paste newline, not submit (Windows CRLF paste).
	lastInputRunesAt time.Time

	// legacyConhostInput is true only on a legacy Windows console host
	// (conhost) — the ONE environment where the CRLF-paste Enter→newline
	// guard can fire correctly. Every terminal emulator (Windows Terminal
	// included) delivers paste via bracketed paste (a dedicated tea.PasteMsg
	// in v2) and forwards IME-commit keys to the app, so there the guard
	// can only misfire (Enter becomes a newline instead of sending — see
	// docs/pitfalls.md "Windows Terminal forwards the IME-commit Enter").
	// Detected once in New() from GOOS + terminal env vars; zero-value
	// (false) = guard off.
	legacyConhostInput bool

	// streamStartTime is set in submit() and used to compute elapsed
	// time for the live streaming indicator. Zero when not streaming.
	streamStartTime time.Time
	// streamDeltaBytes accumulates the byte length of MessageDelta
	// chunks in the current stream (reasoning AND content). Feeds the
	// "↓~Xtok" live estimate; counting only content froze the indicator
	// during the thinking phase and diverged from the final
	// Usage.CompletionTokens (which includes reasoning tokens). Reset
	// in submit().
	streamDeltaBytes int

	// chunked marks that the current assistant message has already been
	// committed to scrollback in segments (long-reply chunking). Drives
	// the "▸ seek (续)" label on subsequent segments. Reset on
	// MessageStart.
	chunked bool
	// chunkThreshold is the max rendered rows the assistant live block
	// (label + reasoning + content) may occupy before it is chunk-
	// committed to scrollback. Long replies would otherwise exceed the
	// terminal height, which breaks the inline renderer's cursor-up
	// positioning (screen freezes on an old frame — see
	// docs/pitfalls.md). Set in relayout().
	chunkThreshold int

	turns     int
	toolCalls int

	// Session timing stats, measured at event-arrival in applyAgentEvent
	// (pkg/agent events carry no timestamps). Timing is process-local by
	// construction: on --resume, turns/toolCalls are reconstructed from
	// the transcript, but wall-clock durations cannot be, so these fields
	// cover only the current run. renderExitSummary marks resumed
	// sessions so the mixed scope isn't silently presented as whole-
	// session stats.
	llmTime       time.Duration // LLM streaming time: TurnStart → assistant MessageEnd
	toolTime      time.Duration // cumulative tool execution time
	firstTokSum   time.Duration // sum of per-turn first-token latencies; avg = sum / firstTokN
	firstTokN     int           // turns with a measured first-token latency
	completionTok int           // completion tokens across turns (drives tok/s)

	// Per-turn timing bookkeeping, set by TurnStart, consumed by
	// MessageDelta / MessageEnd, zeroed when the LLM span closes.
	turnStart    time.Time // TurnStart arrival — the LLM call's start
	turnFirstTok bool      // first delta of the current turn already counted

	// turnClock is the wall-clock start of the current turn (TurnStart).
	// Unlike turnStart it is NOT cleared at the assistant MessageEnd —
	// the turn footer's per-turn duration spans the whole turn including
	// tool dispatch. Cleared at TurnEnd / AgentEnd / ErrorEvent.
	turnClock time.Time
	// lastTurnDur is the previous turn's wall-clock duration, shown in
	// the turn footer ("· 12s"). Zero before the first TurnEnd.
	lastTurnDur time.Duration

	// resumed marks a session loaded via --resume/--continue: its turn
	// and tool counts include prior runs. Set in New() when the loaded
	// session has assistant messages. Cleared by /clear (fresh session +
	// fresh tracker); survives /compact and /branch, whose children are
	// continuations of the resumed conversation.
	resumed bool

	width, height int
	ready         bool
	now           time.Time

	// clockFn, when non-nil, replaces time.Now for measurements the
	// tests must pin exactly (currently the compact duration written to
	// ui-trace). nil in production — clockNow() falls back to time.Now.
	// A field rather than a package var so stubbing stays local to one
	// test's Model and t.Parallel keeps working.
	clockFn func() time.Time

	showReasoning bool

	// bannerFrame drives the welcome-banner letter-reveal animation.
	// 0 = blank, 1 = S, 2 = SE, 3 = SEE, 4 = SEEK (full). Advanced
	// by bannerTickMsg; stops at 4. View() renders the animated
	// wordmark when turns == 0, regardless of frame.
	bannerFrame int

	// Slash-command menu state. Open when the input starts with "/" and
	// contains no space yet; refreshed in handleKey's default branch
	// after every key that reached the textarea.
	commandMenuOpen     bool
	commandMenuFiltered []command
	commandMenuSelected int

	// modelPickerOpen / etc. drive the dropdown that /model and /setup
	// share — same UI shape as the slash-command menu but scoped to
	// "pick one ID from a curated list". Two purposes use it today:
	//
	//   ""              → unused / closed
	//   "model"         → /model: candidates are model IDs of the
	//                     active provider, accept switches the model
	//   "setup-provider"→ /setup: candidates are providers, accept
	//                     moves the flow into key-entry mode
	//
	// The purpose discriminates applyModelChoice's branch.
	modelPickerOpen     bool
	modelPickerFiltered []modelChoice
	modelPickerSelected int
	pickerPurpose       string

	// Setup flow state — entered via /setup. setupKeyEntry == true
	// means the textarea is currently collecting an API key for
	// setupProvider; Enter saves to ~/.seek/config.json, Esc cancels.
	setupKeyEntry bool
	setupProvider string

	// reviewBranchEntry is set when the user selects "Type a branch name…"
	// from the /review picker. The textarea is focused; the next Enter
	// submits /code-review <typed-text> (dispatched through dispatchCommand
	// so no dedicated handler is needed). Esc cancels back to idle.
	reviewBranchEntry bool

	// reviewEffort / reviewFix / reviewComment stash the /code-review
	// effort level and flags when the picker opens (or branch-entry mode
	// is entered), so handleReviewPick and the branch-entry submit path
	// can rebuild the prompt without re-parsing. /review aliases to
	// /code-review quick, so these are always set before the picker
	// shows. reviewEffort is one of quick|thorough.
	reviewEffort  string
	reviewFix     bool
	reviewComment bool

	// pendingApproval, when non-nil, means the agent goroutine is
	// blocked on a permission decision and the TUI is showing an
	// inline y/N prompt. Reply is sent on the channel pointer (which
	// is buffered so we never block).
	pendingApproval *permission.ApprovalRequest

	// approvalDiffOffset is the scroll position (first visible diff
	// line) of the approval prompt's diff window. j/k adjust it while
	// pendingApproval is set; reset to 0 on every new approval. The
	// window itself stays maxDiffLines tall — scrolling instead of
	// expanding keeps the live region inside one terminal height (the
	// inline-renderer freeze pitfall).
	approvalDiffOffset int

	// pendingQuestion, when non-nil, means the agent goroutine is
	// blocked on an ask_user request and the TUI is showing a
	// choice picker. Mutually exclusive with pendingApproval (only
	// one tool blocks at a time). Reply travels through req.Reply,
	// which is buffered to 1 so we never deadlock the TUI on send.
	pendingQuestion *askuser.Request

	// pendingQuestionSelected tracks which option indexes the user
	// has toggled on in multi-select mode. Single-select doesn't
	// use it; Enter on the highlighted row commits via the cursor
	// index alone.
	pendingQuestionSelected map[int]bool

	// pendingQuestionCursor is the highlighted row index. Bounds:
	// [0, len(options)] — the extra slot is the auto-appended
	// "Other" row, which sits at index len(options).
	pendingQuestionCursor int

	// pendingQuestionFreeText, when true, means the user picked the
	// "Other" row and the textarea is now collecting their free-text
	// reply. Enter on the textarea sends the typed content as
	// Answer.FreeText.
	pendingQuestionFreeText bool

	// pendingBatch (v2), when non-nil, means the agent goroutine is
	// blocked on an ask_user batch request and the TUI is showing
	// the multi-question stack. Mutually exclusive with
	// pendingQuestion and pendingApproval. The per-question picker
	// state (cursor / selected / freeText) is shared with the v1
	// pendingQuestion path — Q_i's picker uses the same fields,
	// which get reset each time we advance pendingBatchIdx.
	pendingBatch *askuser.BatchRequest

	// pendingBatchIdx is the 0-indexed position of the active
	// question within pendingBatch.Batch.Questions. Range: [0, N-1]
	// where N = len(Questions). Bumped each time a question is
	// answered or cancelled; the batch completes (Reply fires)
	// when this reaches N.
	pendingBatchIdx int

	// pendingBatchAnswers accumulates answers as the user works
	// through the stack. Length always equals pendingBatchIdx
	// (entries appended after each question completes).
	pendingBatchAnswers []askuser.Answer

	// Distill review state. When distillReviewOpen is true, all keys
	// are intercepted by handleDistillKey: y saves the current
	// candidate, n drops it, e enters edit mode (distillEditing
	// true; the main input collects new content), q aborts the
	// review. distillIdx advances on y/n/e-commit; when it reaches
	// len(distillCandidates) the modal closes and a summary line
	// prints to scrollback.
	distillReviewOpen bool
	distillCandidates []memory.Candidate
	distillIdx        int
	distillSaved      int
	distillDropped    int

	// distillEditing means 'e' was pressed on the current candidate
	// and the main input area is collecting an edited content body
	// (prefilled with the candidate's current Content). Enter
	// commits (calls Project.Add with the edited content), Esc
	// cancels and returns to the y/n/e/q prompt.
	distillEditing bool

	// `s` conversion state (feature-memory-skill-bridge §3.1, M-B2).
	// converting = one reasoner round-trip is in flight (spinner
	// line; keys inert except aborts and `n` retreat). convertIdx
	// stamps which candidate owns the in-flight call — a result that
	// arrives after the review closed or advanced past it is dropped,
	// never spliced into a different candidate's turn. convertGen is
	// the generation counter that makes the drop airtight once `n`
	// retreat + a same-idx refire became possible (M-B2 rework): idx +
	// converting alone would re-admit the orphaned first call's late
	// result as if it were the refire's. converted != nil = the
	// preview state: y installs to <project>/.seek/skills, n backs out
	// to the prompt, q quits. convertNote carries the L2 GREY warning
	// into the preview render; skilled counts installs for the
	// review-done summary ("K → skill"). convertCache is the pay-once
	// cache (§3.2, 2026-11-19 拍板): completed (err==nil) conversion
	// outcomes filed by candidate idx, replayed by a later `s` on the
	// same candidate without a second reasoner call; reset whenever a
	// review opens (idx values recycle) and torn down on exit.
	distillConverting   bool
	distillConvertIdx   int
	distillConvertGen   int
	distillConverted    *skilldistill.SkillCandidate
	distillConvertNote  string
	distillSkilled      int
	distillConvertCache map[int]distillConvertEntry

	// distilling is true while the asynchronous reasoner call for
	// /distill is in-flight. View() renders a spinner line with
	// elapsed time so the user knows the TUI hasn't hung.
	distilling      bool
	distillSince    time.Time
	distillMsgCount int

	// Skill-distill review state (feature-skill-distill M-SD1). The
	// skill segment of /distill runs in parallel with the M segment;
	// its candidates are reviewed in the SAME modal flow but a
	// separate state block, because the accept action is completely
	// different (write a draft under .drafts/, never touch M) and the
	// two reviews can interleave (M still open when skill results
	// arrive → held in pendingSkillCandidates until the M review
	// closes).
	skillReviewOpen  bool
	skillCandidates  []skilldistill.SkillCandidate
	skillIdx         int
	skillSaved       int
	skillDropped     int
	skillInstalled   int // `s` direct-installs to project level (bridge M-B3)
	pendingSkill     []skilldistill.SkillCandidate
	skillDistilling  bool
	skillDistillGate string // L0 gate detail, shown on the spinner line

	// pendingMCandidates holds M-review candidates that arrived while
	// the skill review modal was open (reverse of pendingSkill; only
	// hit when the skill round-trip beats the M one).
	pendingMCandidates memoryCandidates

	// pathPicker drives the "@" file-path autocomplete dropdown.
	pathPicker pathCompleterState

	// md renders committed assistant messages as Markdown before they
	// go to scrollback. Initialised on first WindowSizeMsg.
	md      *glamour.TermRenderer
	mdWidth int

	lastErr error

	// upgradeAvailable is the tag of a newer release found by the
	// startup probe, e.g. "v0.2.0". Empty when up-to-date or the
	// probe was skipped. Surfaced in the status bar as a "new <tag>"
	// segment so the user can see they're behind without a popup.
	upgradeAvailable string

	// helpOverlayOpen means the user has invoked /help and we are showing
	// a dismissable help overlay in the live region (instead of committing
	// the help text to scrollback where it would mix with conversation).
	// helpContent holds the formatted content to display. Dismissed on
	// Esc or q; cleared on the next keypress when the overlay is open.
	helpOverlayOpen bool
	helpContent     string
}

// New constructs the initial Model. The caller should pass it to
// tea.NewProgram without tea.WithAltScreen() — inline mode is the
// load-bearing architectural decision; see Run() for the rationale.
func New(opts Options) Model {
	ta := textarea.New()
	// Initial placeholder is filled in by refreshPlaceholder() below
	// once the Model is fully assembled. We set a neutral fallback in
	// case construction errors out mid-flight.
	ta.Placeholder = "Ask seek anything — Enter sends"
	ta.Prompt = "▌ "
	ta.SetHeight(3)
	ta.SetWidth(80)
	ta.ShowLineNumbers = false
	ta.CharLimit = 0
	ta.Focus()
	// Ctrl+J inserts a newline on every platform (its own control key).
	// Shift+Enter ALSO inserts a newline, but only on terminals that can
	// deliver the modifier: v2's input layer keeps Mod on VK_RETURN
	// (Windows coninput, ultraviolet decoder.go) and parses CSI-u / kitty
	// keyboard protocol on Unix, so Shift+Enter arrives as
	// String()=="shift+enter". On terminals without modifier reporting it
	// collapses to plain Enter (String()=="enter") and submits — safe
	// degradation, identical to v1 behaviour. Ctrl+J remains the
	// guaranteed-everywhere newline. See docs/pitfalls.md "Shift+Enter is
	// indistinguishable from Enter" (resolved by the v2 migration).
	ta.KeyMap.InsertNewline.SetKeys("ctrl+j", "shift+enter")

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = lipgloss.NewStyle().Foreground(colourTool)

	m := Model{
		opts:               opts,
		input:              ta,
		spinner:            sp,
		now:                time.Now(),
		historyIdx:         -1,
		legacyConhostInput: detectLegacyConhostInput(),
	}
	// In the resume case (--resume / --continue), the loaded session
	// carries turn and tool-call counts from the prior run. Propagate
	// them to the Model so the post-/clear welcome header knows there's
	// history (m.turns > 0) and re-renders the pixel banner. Without
	// this, m.turns stays 0 even for a session with dozens of prior
	// turns, and the post-/clear branch skips the header.
	//
	// NOTE: we reconstruct turns/toolCalls from the message list rather
	// than trusting the saved Session.Turns/ToolCalls. A pre-existing
	// bug (fixed concurrently) could save corrupted counts after a
	// resume-then-one-turn cycle — the messages are always the ground
	// truth, the counters are a derived cache.
	if opts.Session != nil {
		t := 0
		tc := 0
		for _, msg := range opts.Session.Messages {
			if msg.Role == deepseek.RoleAssistant {
				t++
				// Only assistant turns can legitimately carry tool_calls
				// (DeepSeek API contract). Counting other roles' synthetic
				// ToolCalls slices would inflate the status bar's tool
				// counter for any malformed session — defensive filter
				// against corrupt input on --resume.
				tc += len(msg.ToolCalls)
			}
		}
		m.turns = t
		m.toolCalls = tc
		// A non-empty assistant history means the counts include prior
		// runs — the exit summary must label totals as resumed since
		// timing cannot be reconstructed for those runs.
		m.resumed = t > 0
	}
	// Warm-up: scan workspace once for @-completer paths. Cost is
	// O(files), capped by pathScanLimit, runs synchronously here so
	// the first "@" feels instant. For huge repos this may take a
	// couple hundred ms — acceptable on TUI startup.
	if opts.CWD != "" {
		m.pathPicker.all = scanWorkspace(opts.CWD)
	}
	// Resume an unfinished /goal loop (M-goal.3): re-arm the state here so
	// Init can auto-continue it. Gated on a judge being available.
	if opts.ResumeGoal != "" && opts.GoalJudge != nil {
		m.goalActive = true
		m.goalCond = opts.ResumeGoal
		m.goalStart = time.Now()
		m.goalCaps = goal.Caps{}.WithDefaults()
	}
	// Seed the placeholder with a state-aware hint (first-turn welcome,
	// or yolo warning if --yolo was passed).
	m.refreshPlaceholder()
	return m
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		textarea.Blink,
		tickStatusEvery(time.Minute),
		initialSizeCmd(),
		m.spinner.Tick,
	}
	if m.opts.ApprovalCh != nil {
		cmds = append(cmds, waitForApproval(m.opts.ApprovalCh))
	}
	if m.opts.AskUserCh != nil {
		cmds = append(cmds, waitForAskUser(m.opts.AskUserCh))
	}
	if m.opts.AskUserBatchCh != nil {
		cmds = append(cmds, waitForAskBatch(m.opts.AskUserBatchCh))
	}
	if m.opts.ObserveResultChan != nil {
		cmds = append(cmds, waitForObserveResult(m.opts.ObserveResultChan))
	}
	if m.opts.SubagentWake != nil {
		cmds = append(cmds, waitForSubagentWake(m.opts.SubagentWake))
	}
	if c := versionCheckCmd("whyiyhw", "seek", VersionString()); c != nil {
		cmds = append(cmds, c)
	}
	// Start the welcome-banner letter-reveal animation on a fresh
	// session. The first tick fires synchronously (delay=0) so
	// frame 0 renders immediately; subsequent ticks advance one
	// letter at a time until all four letters are revealed.
	if m.turns == 0 {
		cmds = append(cmds, tickBannerEvery(0))
	}
	// Resumed /goal loop (M-goal.3): announce it and auto-continue. The
	// notice is prominent so the user can Esc / `/goal clear` immediately
	// rather than be surprised by an autonomous turn firing on startup.
	if m.goalActive {
		cmds = append(cmds,
			tea.Println(styleMuted.Render("  🎯 resuming goal: "+truncateOneLine(m.goalCond, 60)+"   (Esc or /goal clear to stop)")),
			func() tea.Msg { return goalStartMsg{} },
		)
	}
	// Resumed session with history but no generated title: name it once
	// on startup (same side-channel as a fresh turn's stream-end). The
	// one-shot gate is set here so a later stream-end can't double-fire;
	// the result handler writes the header and persists. No-op on a
	// fresh session (turns==0) or when auto-title is off.
	if cmd := m.scheduleResumeTitle(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	// Resume replay happens BEFORE tea.NewProgram in Run() — see
	// renderReplayHistory + the Run() call site. Doing it from inside
	// Update via tea.Println triggers one redraw per message and floods
	// the screen at startup for long sessions; the pre-tea stdout
	// write lands the whole history in scrollback as one batch.
	return tea.Batch(cmds...)
}

// scheduleResumeTitle names a resumed session that has history (at least
// one assistant turn) but no generated title yet. A fresh session starts
// with turns==0 and is named on its first natural stream-end instead.
func (m *Model) scheduleResumeTitle() tea.Cmd {
	if m.opts.TitleSuggester == nil || m.opts.Session == nil || m.opts.Store == nil || m.opts.Agent == nil {
		return nil
	}
	if m.turns == 0 || m.opts.Session.Title != "" || m.titleRequested {
		return nil
	}
	history := m.opts.Agent.Messages()
	if len(history) == 0 {
		return nil
	}
	m.titleRequested = true
	gen := m.opts.TitleSuggester
	root := m.opts.Ctx
	sid := m.opts.Session.ID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(root, titlesug.GenerateTimeout)
		defer cancel()
		return titleReadyMsg{SID: sid, Title: gen(ctx, history)}
	}
}

// waitForApproval pulls one approval request off the channel and
// emits an approvalRequestMsg. Mirrors waitForAgentEvent — bubbletea's
// "one event per Cmd" polling idiom.
func waitForApproval(ch <-chan permission.ApprovalRequest) tea.Cmd {
	return func() tea.Msg {
		req, ok := <-ch
		if !ok {
			return nil
		}
		return approvalRequestMsg{req: req}
	}
}

// waitForAskUser is the ask_user counterpart of waitForApproval. Same
// "one msg per Cmd" idiom; re-armed after every reply so the next
// tool call gets picked up.
func waitForAskUser(ch <-chan askuser.Request) tea.Cmd {
	return func() tea.Msg {
		req, ok := <-ch
		if !ok {
			return nil
		}
		return askUserRequestMsg{req: req}
	}
}

// waitForAskBatch is the v2 multi-question counterpart of
// waitForAskUser. Pumps the BatchRequest channel and emits
// askUserBatchRequestMsg; the Update handler installs it as
// m.pendingBatch and starts rendering the question stack.
func waitForAskBatch(ch <-chan askuser.BatchRequest) tea.Cmd {
	return func() tea.Msg {
		req, ok := <-ch
		if !ok {
			return nil
		}
		return askUserBatchRequestMsg{req: req}
	}
}

// initialSizeCmd queries the terminal directly and emits a synthetic
// WindowSizeMsg. See pitfalls #1 — bubbletea's own first WindowSizeMsg
// can be delayed or dropped depending on the terminal.
func initialSizeCmd() tea.Cmd {
	return func() tea.Msg {
		w, h, err := term.GetSize(int(os.Stdout.Fd()))
		if err != nil || w <= 0 || h <= 0 {
			w, h = 80, 24
		}
		return tea.WindowSizeMsg{Width: w, Height: h}
	}
}

func tickStatusEvery(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return statusTickMsg{} })
}

func tickBannerEvery(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return bannerTickMsg{} })
}

// waitForAgentEvent reads one event from the agent's channel and emits
// an agentEventMsg. When the channel closes it emits streamEndMsg.
func waitForAgentEvent(ch <-chan agent.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return streamEndMsg{}
		}
		return agentEventMsg{Event: ev}
	}
}

// appendHistory commits an already-styled string to the terminal's
// native scrollback via tea.Println. Under inline mode, this is the
// entire mechanism: there is no in-app buffer; bubbletea flushes the
// Println immediately above the live region, and the line stays in
// the terminal's scrollback for the rest of the session (and after
// exit). Wheel scroll, PgUp/PgDn, and click-drag selection over the
// committed line are all the terminal's, not the app's.
//
// Trailing newlines are stripped because tea.Println adds its own
// terminating newline; leaving them in would produce a stray blank
// row above the live region after each commit.
//
// DO NOT reintroduce an in-app buffer (the old historyBuf + viewport
// shape). The previous attempt to mirror committed content inside the
// app was load-bearing under alt-screen, but under inline mode it's
// redundant with terminal scrollback AND it dragged in the manual
// scrollbackLines / floor-pin padding that caused the M3-era drift
// bugs documented in docs/pitfalls.md.
//
// Callers should `cmds = append(cmds, m.appendHistory(line))` to
// wire the returned cmd into their tea.Cmd batch. A nil result (empty
// input) is safe to append.
func (m *Model) appendHistory(line string) tea.Cmd {
	line = strings.TrimRight(line, "\n")
	if line == "" {
		return nil
	}
	return tea.Println(line)
}

// resetSessionCounters wipes the per-session counter state and streaming
// live buffers shared by every "new session bucket" entry point:
// cmdNew (/clear), handleCompactDone (/compact), and cmdBranch (/branch).
// All three reset the same fields verbatim before this helper existed —
// adding a new field that needs resetting required touching three call
// sites and forgetting one was the bug pattern (#8 in the v0.3.x review).
//
// bannerFrame is set to "fully revealed" rather than 0 so the wordmark
// doesn't replay its letter-by-letter animation on every /clear; the
// reveal is reserved for first-startup. View()'s banner gate
// (`turns == 0 && len(promptHistory) == 0`) decides whether the banner
// is rendered at all — for compact/branch it is not, because
// promptHistory survives those operations.
//
// NOT included here: promptHistory/historyIdx/savedDraft, opts.PlanSubstate.
// Those are conversation-scoped — only cmdNew (a genuinely fresh conversation)
// should reset them. Compact/branch are continuations of the same conversation
// and must keep them.
func (m *Model) resetSessionCounters() {
	m.turns = 0
	m.toolCalls = 0
	// Timing stats share the counters' lifecycle: /clear starts a fresh
	// conversation, /compact and /branch start fresh buckets — the exit
	// summary must not mix pre/post-reset timing.
	m.llmTime = 0
	m.toolTime = 0
	m.firstTokSum = 0
	m.firstTokN = 0
	m.completionTok = 0
	m.turnStart = time.Time{}
	m.turnClock = time.Time{}
	m.lastTurnDur = 0
	m.turnFirstTok = false
	m.bannerFrame = len(letterEndCols)
	m.curContent = ""
	m.curReasoning = ""
	m.activeTools = nil
	// A compact/branch/clear fork is a new session header with no title
	// yet — forget the one-shot gate so it can be named afresh.
	m.titleRequested = false
}
