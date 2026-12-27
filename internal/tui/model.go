// Package tui implements seek's interactive front-end as an inline Bubble Tea
// program (no alt-screen).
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

// AgentClient is the subset of *agent.Agent that the TUI actually calls.
//
// Only add a method when production code in this package calls it; methods
// like SetModeLabel that are called from cmd/seek belong on the concrete
// *agent.Agent, not here.
type AgentClient interface {
	Prompt(ctx context.Context, text string, images ...deepseek.ImagePart) <-chan agent.Event
	Messages() []deepseek.Message
	Reset(history []deepseek.Message)
	Summarise(ctx context.Context) (string, deepseek.Usage, error)
	SetModel(string)
	SetEffort(string)
}

// predictionAttacher is an optional interface the suggestionReadyMsg handler
// type-asserts.
type predictionAttacher interface {
	AttachPredictedNext(text string)
}

// filePrompter is an optional interface, asserted only when ExpandFiles
// produced document parts; without it the files don't ride.
type filePrompter interface {
	PromptFiles(ctx context.Context, text string, images []deepseek.ImagePart, files []deepseek.FilePart) <-chan agent.Event
}

// midTurnInjector optionally delivers a user message at the next inference
// boundary; agents without it take the queuedText fallback.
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
	// ExpandInput, if set, routes images at submit time: takes the current
	// model id and raw input, returns text with marker blocks plus image
	// parts. nil = identity.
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

	// AskUserBatchCh delivers multi-question batch requests; Reply receives
	// []Answer aligned by question index. nil = the ask_user batch path
	// returns ErrDisabled.
	AskUserBatchCh <-chan askuser.BatchRequest

	// Session + Store, when both non-nil, enable auto-save: after
	// every agent stream ends the current Session snapshot is
	// persisted via Store.Save. nil for ephemeral runs (--no-save).
	Session *session.Session
	Store   *session.Store

	// Checkpoint is the v3 safety-net Manager (PRD
	// docs/prd/feature-checkpoint.md). nil for ephemeral runs / disabled.
	Checkpoint *checkpoint.Manager

	// UITrace records user-interaction facts to local-only
	// ~/.seek/ui-trace.jsonl; these can't be folded from the transcript. nil =
	// off.
	UITrace *uitrace.Writer

	// nil in --no-save mode or without session persistence; /agents and the
	// agent badge report "unavailable".
	Subagents *subagent.Manager

	// SubagentWake signals background-subagent completion. nil when Subagents
	// is nil.
	SubagentWake <-chan struct{}

	// nil outside a git repo; the /worktrees panel renders "unavailable".
	Worktrees *worktree.Manager

	// nil = defaults; resolve through m.keymap(), which never returns nil.
	Keymap *keymap.KeyMap

	// nil = reply suggestion disabled.
	Suggester *suggester.Predictor

	// TitleSuggester names the session after its first natural turn with one
	// side-channel call. nil = auto-title off.
	TitleSuggester func(ctx context.Context, history []deepseek.Message) string

	// Skills is the loaded skill registry — used by /skills to print
	// the inventory. nil = no skills available; /skills handles that.
	Skills *skill.Set

	// When true, /clear must not hot-reload skills, or `--isolated` would be
	// undone mid-session.
	SkillsDisabled bool

	// Loaded once per session with no hot reload: schema bytes stay frozen for
	// the prefix cache. nil = /agents types reports "unavailable".
	AgentTypes *agenttypes.Set

	// nil = no push webhooks configured. Best-effort.
	Webhook routines.WebhookDispatcher

	// Only turns lasting at least this many seconds send the
	// "session.completed" push; 0 = off.
	SessionNotifySeconds int

	// A func because /model switches the context window mid-session. Returns 0
	// when off; nil = never auto-compact.
	AutoCompactAt func(model string) int

	// Fire these observers inside tea.Cmds only: a shell hook may block for
	// its full timeout. nil = no observation.
	Hooks *hooks.Registry

	// ProviderName, when non-empty, means a second-tier provider is active
	// (Anthropic, OpenAI, Gemini, or a compatible endpoint). Empty string =
	// DeepSeek (no banner).
	ProviderName string

	// Live OpenCode Go catalogue (compiled baseline plus refreshed snapshot).
	// nil = the compiled list.
	OpenCodeModels func() []pricing.OpenCodeGoModel

	// RefreshOpenCodeModels forces a catalogue refresh for `/model
	// refresh`; it runs inside a tea.Cmd, so it may block. nil = the
	// subcommand reports "unavailable".
	RefreshOpenCodeModels func(ctx context.Context) (int, error)

	RebuildAgent func() (*agent.Agent, error)
	SetModel     func(string)
	SetYolo      func(bool)
	// Deliberately narrower than SetYolo: approving one edit must not unlock
	// bash. nil = the [a] answer degrades to allow-once.
	AlwaysAllowKind func(permission.Kind)
	// AlwaysDenyKind is [d]: deny now and refuse this Kind for the rest of the
	// session. nil = [d] degrades to deny-once.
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

	PlanSubstate string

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
	// nil disables /effort.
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

	// nil (or Skills nil) disables the /distill skill segment.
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

// Finished slots are kept in the list until stream end so the collapsed
// live-status line can count them ("✓ N done") and ToolExecEnd can look up the
// slot to stamp completion fields.
//
// A constant one-line height is what keeps the input from twitching as tools
// complete (the old per-tool slot rendering achieved the same by keeping
// finished rows visible, at the cost of a growing tool zone).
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

	// historyIdx == -1 means "at the live input"; savedDraft holds the
	// in-progress text while navigating.
	promptHistory []string
	historyIdx    int
	savedDraft    string

	suggestedReply string
	// suggestedReplyValid gates rendering: true → show the muted
	// "↳ tab: ..." hint; false → suppress even if suggestedReply is
	// non-empty (we still keep the text for stats / debugging).
	suggestedReplyValid bool
	// suggestedReplyTurn is the assistant turn index this prediction
	// targets — used by Update to drop late-arriving predictions
	// when the user has already moved past that turn.
	suggestedReplyTurn int

	// One-shot auto-title gate; cleared by resetSessionCounters when the
	// session changes.
	titleRequested bool

	stream    <-chan agent.Event
	streaming bool

	// compacting gates re-entry (a second stream-end must not start a second
	// summariser against the same history) and is cleared by handleCompactDone
	// on both the success and failure paths.
	compacting bool

	// Auto-compact refuses to fire again until at least one further exchange
	// has landed — without it a very low trigger would re-summarise the
	// just-compacted three-message history on every turn, paying a full
	// summariser request each time.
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

	// Auto-sent as the next prompt once the agent loop reaches
	// finish_reason=stop (i.e. streamEndMsg fires WITHOUT userCanceled).
	// Cleared by Esc, by being sent, or by being overwritten by a subsequent
	// Enter during the same stream.
	//
	// It remains the fallback for agents without that capability (fakes, and
	// any lane that doesn't implement it).
	queuedText string
	// pendingSteerText holds a user message submitted via Alt+Enter while a
	// stream is in flight. Triggers cancelStream() immediately; streamEndMsg
	// then submits this text as the next prompt — i.e. the current turn is
	// dropped (Repair() cleans any orphan tool_calls in the agent's history)
	// and the steer message replaces it.
	pendingSteerText string

	// injectedPreview remembers the last mid-turn injection that the agent
	// accepted but has not yet reported committing. Cleared when
	// agent.InjectedMessage arrives (the text is now in history) or on Esc
	// (abandoned).
	injectedPreview string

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

	// pastedContent stores the full content of a multi-line paste when the
	// textarea display is folded to a placeholder. The marker text stays in
	// the input until Enter is pressed, at which point the marker is replaced
	// with pastedContent before submission.
	pastedContent   string
	pastedLineCount int

	// pastedImagePath holds the temp PNG grabbed from the clipboard on Ctrl+V
	// (M-imgpaste.2). The input shows an image fold marker; on submit
	// resolvePasteInInput swaps the marker for `@<pastedImagePath>` so the
	// vision input router (ExpandInput) attaches the image natively.
	pastedImagePath string

	// lastInputRunesAt records when the main textarea last received typed
	// or pasted runes. Enter within pasteEnterGap of this timestamp is
	// treated as an intra-paste newline, not submit (Windows CRLF paste).
	lastInputRunesAt time.Time

	// legacyConhostInput is true only on a legacy Windows console host
	// (conhost) — the ONE environment where the CRLF-paste Enter→newline guard
	// can fire correctly. Every terminal emulator (Windows Terminal included)
	// delivers paste via bracketed paste (a dedicated tea.PasteMsg in v2) and
	// forwards IME-commit keys to the app, so there the guard can only misfire
	// (Enter becomes a newline instead of sending — see docs/pitfalls.md
	// "Windows Terminal forwards the IME-commit Enter").
	legacyConhostInput bool

	// streamStartTime is set in submit() and used to compute elapsed
	// time for the live streaming indicator. Zero when not streaming.
	streamStartTime time.Time
	// Feeds the "↓~Xtok" live estimate; counting only content froze the
	// indicator during the thinking phase and diverged from the final
	// Usage.CompletionTokens (which includes reasoning tokens).
	streamDeltaBytes int

	chunked bool
	// chunkThreshold is the max rendered rows the assistant live block (label +
	// reasoning + content) may occupy before it is chunk-committed to
	// scrollback. Long replies would otherwise exceed the terminal height,
	// which breaks the inline renderer's cursor-up positioning (screen freezes
	// on an old frame — see docs/pitfalls.md).
	chunkThreshold int

	turns     int
	toolCalls int

	// Timing is process-local by construction: on --resume, turns/toolCalls
	// are reconstructed from the transcript, but wall-clock durations cannot
	// be, so these fields cover only the current run. renderExitSummary marks
	// resumed sessions so the mixed scope isn't silently presented as
	// whole-session stats.
	llmTime       time.Duration // LLM streaming time: TurnStart → assistant MessageEnd
	toolTime      time.Duration // cumulative tool execution time
	firstTokSum   time.Duration // sum of per-turn first-token latencies; avg = sum / firstTokN
	firstTokN     int           // turns with a measured first-token latency
	completionTok int           // completion tokens across turns (drives tok/s)

	// Per-turn timing bookkeeping, set by TurnStart, consumed by
	// MessageDelta / MessageEnd, zeroed when the LLM span closes.
	turnStart    time.Time // TurnStart arrival — the LLM call's start
	turnFirstTok bool      // first delta of the current turn already counted

	// Unlike turnStart it is NOT cleared at the assistant MessageEnd — the
	// turn footer's per-turn duration spans the whole turn including tool
	// dispatch. Cleared at TurnEnd / AgentEnd / ErrorEvent.
	turnClock time.Time
	// lastTurnDur is the previous turn's wall-clock duration, shown in
	// the turn footer ("· 12s"). Zero before the first TurnEnd.
	lastTurnDur time.Duration

	// Cleared by /clear (fresh session + fresh tracker); survives /compact and
	// /branch, whose children are continuations of the resumed conversation.
	resumed bool

	width, height int
	ready         bool
	now           time.Time

	// nil in production; a field rather than a package var so t.Parallel keeps
	// working.
	clockFn func() time.Time

	showReasoning bool

	bannerFrame int

	// Slash-command menu state. Open when the input starts with "/" and
	// contains no space yet; refreshed in handleKey's default branch
	// after every key that reached the textarea.
	commandMenuOpen     bool
	commandMenuFiltered []command
	commandMenuSelected int

	//   ""              → unused / closed
	//   "model"         → /model: candidates are model IDs of the
	//                     active provider, accept switches the model
	//   "setup-provider"→ /setup: candidates are providers, accept
	//                     moves the flow into key-entry mode
	modelPickerOpen     bool
	modelPickerFiltered []modelChoice
	modelPickerSelected int
	pickerPurpose       string

	// Setup flow state — entered via /setup. setupKeyEntry == true
	// means the textarea is currently collecting an API key for
	// setupProvider; Enter saves to ~/.seek/config.json, Esc cancels.
	setupKeyEntry bool
	setupProvider string

	reviewBranchEntry bool

	reviewEffort  string
	reviewFix     bool
	reviewComment bool

	// pendingApproval, when non-nil, means the agent goroutine is
	// blocked on a permission decision and the TUI is showing an
	// inline y/N prompt. Reply is sent on the channel pointer (which
	// is buffered so we never block).
	pendingApproval *permission.ApprovalRequest

	// The window itself stays maxDiffLines tall — scrolling instead of
	// expanding keeps the live region inside one terminal height (the
	// inline-renderer freeze pitfall).
	approvalDiffOffset int

	// pendingQuestion, when non-nil, means the agent goroutine is
	// blocked on an ask_user request and the TUI is showing a
	// choice picker. Mutually exclusive with pendingApproval (only
	// one tool blocks at a time). Reply travels through req.Reply,
	// which is buffered to 1 so we never deadlock the TUI on send.
	pendingQuestion *askuser.Request

	pendingQuestionSelected map[int]bool

	// pendingQuestionCursor is the highlighted row index. Bounds:
	// [0, len(options)] — the extra slot is the auto-appended
	// "Other" row, which sits at index len(options).
	pendingQuestionCursor int

	pendingQuestionFreeText bool

	// pendingBatch (v2), when non-nil, means the agent goroutine is
	// blocked on an ask_user batch request and the TUI is showing
	// the multi-question stack. Mutually exclusive with
	// pendingQuestion and pendingApproval. The per-question picker
	// state (cursor / selected / freeText) is shared with the v1
	// pendingQuestion path — Q_i's picker uses the same fields,
	// which get reset each time we advance pendingBatchIdx.
	pendingBatch *askuser.BatchRequest

	pendingBatchIdx int

	// pendingBatchAnswers accumulates answers as the user works
	// through the stack. Length always equals pendingBatchIdx
	// (entries appended after each question completes).
	pendingBatchAnswers []askuser.Answer

	distillReviewOpen bool
	distillCandidates []memory.Candidate
	distillIdx        int
	distillSaved      int
	distillDropped    int

	distillEditing bool

	// convertIdx and convertGen drop stale `s` results: idx alone would
	// re-admit an orphaned call after `n` + refire on the same idx.
	// convertCache resets per review because idx values recycle.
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

	upgradeAvailable string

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
	// Shift+Enter ALSO inserts a newline, but only on terminals that can
	// deliver the modifier: v2's input layer keeps Mod on VK_RETURN (Windows
	// coninput, ultraviolet decoder.go) and parses CSI-u / kitty keyboard
	// protocol on Unix, so Shift+Enter arrives as String()=="shift+enter". On
	// terminals without modifier reporting it collapses to plain Enter
	// (String()=="enter") and submits — safe degradation, identical to v1
	// behaviour. See docs/pitfalls.md "Shift+Enter is indistinguishable from
	// Enter" (resolved by the v2 migration).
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
	// NOTE: we reconstruct turns/toolCalls from the message list rather than
	// trusting the saved Session.Turns/ToolCalls. A pre-existing bug (fixed
	// concurrently) could save corrupted counts after a resume-then-one-turn
	// cycle — the messages are always the ground truth, the counters are a
	// derived cache.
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
	// The one-shot gate is set here so a later stream-end can't double-fire
	// the title request.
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

func waitForAgentEvent(ch <-chan agent.Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return streamEndMsg{}
		}
		return agentEventMsg{Event: ev}
	}
}

// Trailing newlines are stripped because tea.Println adds its own terminating
// newline; leaving them in would produce a stray blank row above the live
// region after each commit.
//
// DO NOT reintroduce an in-app buffer (the old historyBuf + viewport shape).
// The previous attempt to mirror committed content inside the app was
// load-bearing under alt-screen, but under inline mode it's redundant with
// terminal scrollback AND it dragged in the manual scrollbackLines / floor-pin
// padding that caused the M3-era drift bugs documented in docs/pitfalls.md.
func (m *Model) appendHistory(line string) tea.Cmd {
	line = strings.TrimRight(line, "\n")
	if line == "" {
		return nil
	}
	return tea.Println(line)
}

// View()'s banner gate (`turns == 0 && len(promptHistory) == 0`) decides
// whether the banner is rendered at all — for compact/branch it is not,
// because promptHistory survives those operations.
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
