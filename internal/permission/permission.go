// Package permission gates dangerous tool actions on two orthogonal axes,
// Preference and Workflow; workflow wins on conflict.
package permission

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Kind is the category of a guarded action.
type Kind string

const (
	KindBash           Kind = "bash"
	KindWrite          Kind = "write"
	KindEdit           Kind = "edit"
	KindRead           Kind = "read"
	KindMemoryRemember Kind = "memory_remember"
	// Only the install is gated (not fetching to /tmp): it puts
	// model-influenced content on the user's machine.
	KindSkillInstall Kind = "skill_install"
	// Only servers with "guard": true in mcp.json are gated; the others never
	// reach Check. On a gated server a tool that declares readOnlyHint runs
	// without asking, and every other tool counts as dangerous.
	KindMCP Kind = "mcp"
)

// Check never reads Display; render-only data goes there.
type Action struct {
	Kind    Kind
	Path    string // for write/edit
	Command string // for bash; only first ~80 chars are shown in errors

	// A ReadOnly call runs without asking in every workflow and preference, so
	// a command that could run something else must never get it.
	ReadOnly bool

	// Check never consults these fields.
	Display Display
}

type Display struct {
	// Diff is an optional unified diff string populated by the edit
	// tool. When non-empty the TUI renders it alongside the y/N
	// prompt so the user can see exactly what will change.
	Diff string

	// The full content is deliberately left out of the prompt.
	MemoryName    string
	MemoryTagline string

	SkillName   string
	SkillSource string
	SkillTarget string

	// MCPServer / MCPTool are populated by mcptool.Bridge for KindMCP
	// actions: which configured server and which registered tool name
	// (e.g. dsh_cua / dsh_cua__cua_run_code) the model is asking to run.
	MCPServer string
	MCPTool   string
}

// Reply must receive exactly one value: askFn blocks on it, so a missing reply
// hangs the agent.
type ApprovalRequest struct {
	Action Action
	Reply  chan<- bool
}

// Preference is the user's standing posture toward dangerous actions.
// It's the "how strict am I" axis — chosen once at startup, toggled
// via /yolo, persisted in session JSONL.
type Preference int

const (
	// The default for non-interactive launches.
	PrefDeny Preference = iota
	// PrefAsk consults the askFn callback for each dangerous action.
	// The default for the interactive TUI.
	PrefAsk
	// PrefYolo permits every action. Set by --yolo or by an "always
	// approve" answer at an inline prompt.
	PrefYolo
)

// Workflow is the ceremony the user has currently entered. It's
// orthogonal to Preference: a workflow imposes its own constraints
// (e.g. PlanAnalyze is read-only regardless of PrefYolo).
type Workflow int

const (
	// WorkflowNone is normal usage — no workflow ceremony, the
	// preference fully drives gating.
	WorkflowNone Workflow = iota
	WorkflowPlanAnalyze
	WorkflowPlanExecute
)

// Policy is safe for concurrent use: the TUI goroutine changes it while the
// agent goroutine calls Check.
type Policy struct {
	mu       sync.RWMutex
	pref     Preference
	workflow Workflow
	cwd      string // absolute path; used to decide "inside vs outside"
	askFn    func(Action) bool

	// SetWorkflow zeroes it on every transition.
	exec workflowExecState

	// Per-Kind session grants: preference gate only (workflow gates run
	// first), never persisted or inherited by Spawn, cleared by every SetPref
	// / SetWorkflow.
	alwaysAllow map[Kind]bool

	// A cached "no" to the ask: it refuses only where askFn would be
	// consulted. Same lifetime as alwaysAllow; a Kind is never in both.
	alwaysDeny map[Kind]bool

	onDestructive func(a Action)
}

type workflowExecState struct {
	// Only honoured under WorkflowPlanExecute; cleared by plan(complete/skip),
	// Esc, /plan-off and SetWorkflow.
	preApproved bool
}

func New(cwd string, pref Preference) (*Policy, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return nil, fmt.Errorf("permission: resolve cwd: %w", err)
	}
	return &Policy{pref: pref, cwd: abs}, nil
}

// Sanctioned only for ACP session boundaries: headless clients spawn `seek
// acp` without a cwd, so the root arrives at session/new, after tools captured
// this *Policy. Use New/Spawn otherwise.
func (p *Policy) Reanchor(cwd string) error {
	if p == nil {
		return fmt.Errorf("permission: Reanchor on nil policy")
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return fmt.Errorf("permission: reanchor: resolve cwd: %w", err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cwd = abs
	return nil
}

// The callback blocks until the user answers; it runs on the tool's goroutine,
// not the TUI's.
func (p *Policy) SetAskFn(fn func(Action) bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.askFn = fn
}

// The callback is called on every destructive action, so it must be cheap and
// do its own once-per-turn check.
func (p *Policy) SetOnDestructive(fn func(a Action)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onDestructive = fn
}

// Pref returns the current preference.
func (p *Policy) Pref() Preference {
	if p == nil {
		return PrefDeny
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.pref
}

// Clears alwaysAllow / alwaysDeny: stale grants would contradict the new
// posture (yolo off must not leave "always edit" standing).
func (p *Policy) SetPref(pref Preference) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pref = pref
	p.alwaysAllow = nil
	p.alwaysDeny = nil
}

// Workflow returns the current workflow.
func (p *Policy) Workflow() Workflow {
	if p == nil {
		return WorkflowNone
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.workflow
}

// Every transition resets preApproved, even re-entering plan-execute.
func (p *Policy) SetWorkflow(w Workflow) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.workflow = w
	// Zero the whole struct so future fields reset too.
	p.exec = workflowExecState{}
	// A grant given in normal use must not carry into, or out of, a plan
	// ceremony.
	p.alwaysAllow = nil
	p.alwaysDeny = nil
}

func (p *Policy) SetPreApproved(b bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.exec.preApproved = b
}

// PreApproved reports the current per-step pre-approval flag — read
// by tests; production code goes through Check.
func (p *Policy) PreApproved() bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.exec.preApproved
}

// The grant lasts until the next SetPref or SetWorkflow and is never
// persisted.
func (p *Policy) SetAlwaysAllow(k Kind) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.alwaysAllow == nil {
		p.alwaysAllow = make(map[Kind]bool)
	}
	p.alwaysAllow[k] = true
	delete(p.alwaysDeny, k) // the later answer wins
}

// AlwaysAllowed reports whether k currently holds a session grant —
// read by tests; production code goes through Check.
func (p *Policy) AlwaysAllowed(k Kind) bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.alwaysAllow[k]
}

// Order is unspecified.
func (p *Policy) AlwaysAllowKinds() []Kind {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	kinds := make([]Kind, 0, len(p.alwaysAllow))
	for k := range p.alwaysAllow {
		kinds = append(kinds, k)
	}
	return kinds
}

// Replaces the allowlist (nil clears); for ACP session activation only, after
// SetWorkflow has cleared it.
func (p *Policy) RestoreAlwaysAllow(kinds []Kind) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.alwaysAllow = nil
	for _, k := range kinds {
		if p.alwaysAllow == nil {
			p.alwaysAllow = make(map[Kind]bool, len(kinds))
		}
		p.alwaysAllow[k] = true
	}
}

func (p *Policy) SetAlwaysDeny(k Kind) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.alwaysDeny == nil {
		p.alwaysDeny = make(map[Kind]bool)
	}
	p.alwaysDeny[k] = true
	delete(p.alwaysAllow, k) // the later answer wins
}

// AlwaysDenied reports whether k currently holds a session denial —
// read by tests; production code goes through Check.
func (p *Policy) AlwaysDenied(k Kind) bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.alwaysDeny[k]
}

// AlwaysDenyKinds snapshots the denied kinds — AlwaysAllowKinds' twin
// for the ACP multi-session pull-back. Order is unspecified.
func (p *Policy) AlwaysDenyKinds() []Kind {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	kinds := make([]Kind, 0, len(p.alwaysDeny))
	for k := range p.alwaysDeny {
		kinds = append(kinds, k)
	}
	return kinds
}

// Same sole caller as RestoreAlwaysAllow; restored kinds evict same-Kind
// grants.
func (p *Policy) RestoreAlwaysDeny(kinds []Kind) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.alwaysDeny = nil
	for _, k := range kinds {
		if p.alwaysDeny == nil {
			p.alwaysDeny = make(map[Kind]bool, len(kinds))
		}
		p.alwaysDeny[k] = true
		delete(p.alwaysAllow, k)
	}
}

func (p *Policy) Cwd() string {
	if p == nil {
		return ""
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cwd
}

// String returns a human-readable name for the Preference value. Used
// in Spawn error messages and tests; production code paths compare
// against the named constants directly.
func (p Preference) String() string {
	switch p {
	case PrefDeny:
		return "deny"
	case PrefAsk:
		return "ask"
	case PrefYolo:
		return "yolo"
	}
	return fmt.Sprintf("Preference(%d)", int(p))
}

// String returns a human-readable name for the Workflow value.
func (w Workflow) String() string {
	switch w {
	case WorkflowNone:
		return "none"
	case WorkflowPlanAnalyze:
		return "plan-analyze"
	case WorkflowPlanExecute:
		return "plan-execute"
	}
	return fmt.Sprintf("Workflow(%d)", int(w))
}

// Spawn only allows a Restriction to tighten, never loosen.
type Restriction struct {
	// Pref pins the child's Preference. nil = inherit parent's pref.
	// Permitted transitions:
	//   parent PrefDeny  → only PrefDeny
	//   parent PrefAsk   → PrefDeny | PrefAsk (never PrefYolo)
	//   parent PrefYolo  → any pref
	Pref *Preference

	// Workflow pins the child's Workflow. nil = inherit parent's
	// workflow. Permitted transitions:
	//   parent PlanAnalyze  → MUST be PlanAnalyze (terminal read-only)
	//   parent PlanExecute  → PlanExecute | PlanAnalyze
	//   parent None         → any workflow
	Workflow *Workflow
}

// Spawn never returns a policy looser than the receiver. preApproved,
// alwaysAllow / alwaysDeny, askFn and onDestructive are not inherited; the
// caller wires the last two.
func (p *Policy) Spawn(cwd string, r Restriction) (*Policy, error) {
	if p == nil {
		return nil, fmt.Errorf("permission: Spawn on nil parent")
	}
	p.mu.RLock()
	parentPref := p.pref
	parentWorkflow := p.workflow
	p.mu.RUnlock()

	childPref := parentPref
	if r.Pref != nil {
		childPref = *r.Pref
	}
	childWorkflow := parentWorkflow
	if r.Workflow != nil {
		childWorkflow = *r.Workflow
	}

	// Monotonic-only on Preference. Since the enum is ordered
	// Deny=0 < Ask=1 < Yolo=2 with strictness decreasing, "loosening"
	// is simply childPref > parentPref.
	if childPref > parentPref {
		return nil, fmt.Errorf("permission: Spawn would loosen Preference (parent=%s, child=%s)", parentPref, childPref)
	}

	// Workflow is not totally ordered, so enumerate rather than compare
	// integers.
	switch parentWorkflow {
	case WorkflowPlanAnalyze:
		if childWorkflow != WorkflowPlanAnalyze {
			return nil, fmt.Errorf("permission: Spawn under %s must stay %s (got %s)", parentWorkflow, parentWorkflow, childWorkflow)
		}
	case WorkflowPlanExecute:
		if childWorkflow != WorkflowPlanExecute && childWorkflow != WorkflowPlanAnalyze {
			return nil, fmt.Errorf("permission: Spawn under %s cannot escape to %s", parentWorkflow, childWorkflow)
		}
	case WorkflowNone:
		// Any child workflow allowed.
	}

	abs, err := filepath.Abs(cwd)
	if err != nil {
		return nil, fmt.Errorf("permission: Spawn resolve cwd: %w", err)
	}

	// Construct a fresh Policy. Independent mu so parent and child
	// can be operated on concurrently. exec is zero — preApproved is
	// not inherited (see method doc).
	return &Policy{
		pref:     childPref,
		workflow: childWorkflow,
		cwd:      abs,
	}, nil
}

// ErrDenied is returned when an action is blocked by policy. Callers should
// surface its message verbatim to the LLM — it includes the specific reason
// and the override instructions ("run with --yolo …").
var ErrDenied = errors.New("permission denied")

// Order: workflow gate (PlanAnalyze stays read-only even under yolo),
// preApproved, per-Kind grant, preference.
func (p *Policy) Check(a Action) error {
	return p.check(a, true)
}

// check is Check with the prompt made optional: mayAsk=false answers "is
// this allowed as things stand?", refusing where Check would ask.
func (p *Policy) check(a Action, mayAsk bool) error {
	if p == nil {
		return fmt.Errorf("%w: no policy configured", ErrDenied)
	}
	// Snapshot under the lock and release before slow work: isWithin does I/O
	// and askFn blocks on the user.
	p.mu.RLock()
	pref := p.pref
	workflow := p.workflow
	cwd := p.cwd
	askFn := p.askFn
	preApproved := p.exec.preApproved
	kindGranted := p.alwaysAllow[a.Kind]
	kindDenied := p.alwaysDeny[a.Kind]
	onDestructive := p.onDestructive
	p.mu.RUnlock()
	if !mayAsk {
		askFn = nil
	}

	// For bash, only internal/tools/bash/readonly.go may set ReadOnly.
	if a.Kind == KindBash && a.ReadOnly {
		return nil
	}

	var decision error
	// PlanAnalyze is terminal: workflow runs first so yolo + PlanAnalyze is
	// still read-only.
	terminal := false
	switch workflow {
	case WorkflowPlanAnalyze:
		decision = planAnalyzeGate(a, cwd)
		terminal = true
	case WorkflowPlanExecute:
		if preApproved {
			switch a.Kind {
			case KindBash, KindWrite, KindEdit:
				decision = nil
				terminal = true
			}
		}
		// fall through to pref gate when not pre-approved
	}

	if !terminal {
		if kindGranted {
			decision = nil
		} else {
			// 3. Preference gate. Reached for WorkflowNone, or PlanExecute
			//    where preApproved didn't short-circuit.
			decision = prefGate(pref, a, cwd, askFn, kindDenied)
		}
	}

	// Fire only on success and only for destructive actions; the Manager owns
	// the one-per-turn gate.
	if decision == nil && onDestructive != nil && isDestructiveAction(a) {
		safeFireDestructive(onDestructive, a)
	}
	return decision
}

// ReadScope is the answer to CheckReadTree: which files under one search
// root the tool may open.
type ReadScope struct {
	policy *Policy
	root   string
}

// The root is asked about once; filter each file with ReadScope.Allows, since
// a symlink below the root can lead anywhere. root must be anchored (Resolve).
func (p *Policy) CheckReadTree(root string) (ReadScope, error) {
	if err := p.Check(Action{Kind: KindRead, Path: root}); err != nil {
		return ReadScope{}, err
	}
	return ReadScope{policy: p, root: root}, nil
}

// Never prompts: one search must not turn into a question per symlink.
func (s ReadScope) Allows(path string) bool {
	if inside, err := isWithin(s.root, path); err == nil && inside {
		return true
	}
	return s.policy.check(Action{Kind: KindRead, Path: path}, false) == nil
}

// isDestructiveAction is the in-package mirror of the
// `checkpoint.isDestructive` decision, kept here so permission
// doesn't import checkpoint (the dependency would invert).
func isDestructiveAction(a Action) bool {
	switch a.Kind {
	case KindWrite, KindEdit:
		return true
	case KindBash:
		return !a.ReadOnly
	case KindMCP:
		return !a.ReadOnly
	}
	return false
}

func safeFireDestructive(fn func(Action), a Action) {
	defer func() {
		_ = recover()
	}()
	fn(a)
}

// The git tool never reaches here: it holds no Policy; its own whitelist and
// argument rules guard it.
func planAnalyzeGate(a Action, cwd string) error {
	switch a.Kind {
	case KindRead:
		if a.Path == "" {
			return fmt.Errorf("%w: %s requires a path", ErrDenied, a.Kind)
		}
		inside, err := isWithin(cwd, a.Path)
		if err != nil {
			return fmt.Errorf("%w: resolve path %q: %v", ErrDenied, a.Path, err)
		}
		if !inside {
			return fmt.Errorf("%w: plan mode: %s outside working directory %q",
				ErrDenied, a.Kind, cwd)
		}
		return nil
	case KindBash:
		return fmt.Errorf("%w: plan mode: bash is not allowed for this command — explore with read/grep/list_dir/git, or run a read-only inspector (go vet, go list, go doc, …) which is whitelisted",
			ErrDenied)
	case KindWrite, KindEdit:
		return fmt.Errorf("%w: plan mode: %s is not allowed — produce a plan in your response instead",
			ErrDenied, a.Kind)
	case KindMemoryRemember:
		return fmt.Errorf("%w: plan mode: memory_remember is not allowed",
			ErrDenied)
	case KindSkillInstall:
		return fmt.Errorf("%w: plan mode: skill_install is not allowed — plan mode is read-only",
			ErrDenied)
	case KindMCP:
		if a.ReadOnly {
			return nil
		}
		return fmt.Errorf("%w: plan mode: MCP tool %q on server %q is not allowed — plan mode is read-only",
			ErrDenied, a.Display.MCPTool, a.Display.MCPServer)
	default:
		return fmt.Errorf("%w: plan mode: unknown action kind %q", ErrDenied, a.Kind)
	}
}

// denied (session denylist hit) replaces the ask or Deny refusal for dangerous
// actions only.
func prefGate(pref Preference, a Action, cwd string, askFn func(Action) bool, denied bool) error {
	if pref == PrefYolo {
		return nil
	}

	// Is this action even dangerous? Safe actions return nil without
	// consulting askFn.
	dangerous, vcsDir := false, false
	switch a.Kind {
	case KindBash:
		dangerous = true
	case KindWrite, KindEdit:
		if a.Path == "" {
			return fmt.Errorf("%w: %s requires a path", ErrDenied, a.Kind)
		}
		inside, err := isWithin(cwd, a.Path)
		if err != nil {
			return fmt.Errorf("%w: resolve path %q: %v", ErrDenied, a.Path, err)
		}
		if vcsDir, err = inVCSDir(cwd, a.Path); err != nil {
			return fmt.Errorf("%w: resolve path %q: %v", ErrDenied, a.Path, err)
		}
		if !inside || vcsDir {
			dangerous = true
		}
	case KindRead:
		if a.Path == "" {
			return fmt.Errorf("%w: %s requires a path", ErrDenied, a.Kind)
		}
		inside, err := isWithin(cwd, a.Path)
		if err != nil {
			return fmt.Errorf("%w: resolve path %q: %v", ErrDenied, a.Path, err)
		}
		if !inside {
			dangerous = true
		}
	case KindMemoryRemember:
		if a.Display.MemoryName == "" {
			return fmt.Errorf("%w: memory_remember requires a name", ErrDenied)
		}
		dangerous = true
	case KindSkillInstall:
		if a.Display.SkillName == "" {
			return fmt.Errorf("%w: skill_install requires a skill name", ErrDenied)
		}
		dangerous = true
	case KindMCP:
		if a.Display.MCPTool == "" {
			return fmt.Errorf("%w: mcp action requires a tool name", ErrDenied)
		}
		// readOnlyHint-declared MCP tools are safe (like a read); all
		// others may drive external state (the desktop, for CUA) and
		// are dangerous under every pref.
		dangerous = !a.ReadOnly
	default:
		return fmt.Errorf("%w: unknown action kind %q", ErrDenied, a.Kind)
	}

	if !dangerous {
		return nil
	}

	// The text names the cause and how it lifts, so the model neither retries
	// nor tells users to restart seek.
	if denied {
		return fmt.Errorf("%w: %s is denied for the rest of this session at the user's request (they chose \"always reject\") — do not retry it; take another approach or ask the user. Only the user can lift it, by switching the permission mode; no restart is needed",
			ErrDenied, a.Kind)
	}

	// Dangerous: ask if we can, otherwise deny.
	if pref == PrefAsk && askFn != nil {
		if askFn(a) {
			return nil
		}
		return fmt.Errorf("%w: user declined %s", ErrDenied, a.Kind)
	}

	switch a.Kind {
	case KindBash:
		return fmt.Errorf("%w: bash is gated; re-run seek with --yolo, or run the command yourself: %s",
			ErrDenied, shorten(a.Command, 80))
	case KindMemoryRemember:
		return fmt.Errorf("%w: memory_remember %q is gated; re-run seek with --yolo, or save the entry yourself",
			ErrDenied, a.Display.MemoryName)
	case KindSkillInstall:
		return fmt.Errorf("%w: skill_install %q from %q is gated; re-run seek with --yolo, or install the skill yourself with `seek skill install %s`",
			ErrDenied, a.Display.SkillName, a.Display.SkillSource, a.Display.SkillSource)
	case KindMCP:
		return fmt.Errorf("%w: MCP tool %q on server %q is gated; re-run seek with --yolo, or approve it interactively",
			ErrDenied, a.Display.MCPTool, a.Display.MCPServer)
	default:
		if vcsDir {
			return fmt.Errorf("%w: %s on %q is inside a git or Mercurial directory, whose config and hooks can run commands — re-run with --yolo to allow, or change it yourself",
				ErrDenied, a.Kind, a.Path)
		}
		return fmt.Errorf("%w: %s on %q is outside the working directory %q — re-run with --yolo to allow",
			ErrDenied, a.Kind, a.Path, cwd)
	}
}

// CWD returns the resolved working directory the policy is anchored to.
func (p *Policy) CWD() string {
	if p == nil {
		return ""
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cwd
}

// Every in-process file tool must use this: resolving against os.Getwd() makes
// a worktree subagent edit the main tree.
func (p *Policy) Resolve(path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	if cwd := p.CWD(); cwd != "" {
		return filepath.Join(cwd, path)
	}
	return filepath.Clean(path)
}

// Yolo reports whether the policy's preference is Yolo. Kept as a
// compat helper for callers that just want the "are writes
// unrestricted?" boolean; new code can use Pref() directly.
func (p *Policy) Yolo() bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.pref == PrefYolo
}

func (p *Policy) Plan() bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.workflow != WorkflowNone
}

// Writing git/hg config or hooks runs commands later, so these are asked
// about. Names match loosely and by identity (".GIT", "GIT~1", ":stream"); a
// .git file or link may point anywhere.
func inVCSDir(root, target string) (bool, error) {
	physRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false, err
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return false, err
	}
	resolved, err := resolveClosest(abs)
	if err != nil {
		return false, err
	}
	for p := resolved; p != physRoot; p = filepath.Dir(p) {
		name, _, _ := strings.Cut(filepath.Base(p), ":")
		name = strings.TrimRight(name, ". ")
		if looksLikeGitDir(p) {
			return true, nil
		}
		fi, statErr := os.Stat(p)
		for _, dir := range []string{".git", ".hg"} {
			if strings.EqualFold(name, dir) {
				return true, nil
			}
			if real, err := os.Stat(filepath.Join(filepath.Dir(p), dir)); statErr == nil && err == nil && os.SameFile(fi, real) {
				return true, nil
			}
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	return looksLikeGitDir(physRoot), nil // seek started inside a bare repository
}

func looksLikeGitDir(dir string) bool {
	exists := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	return exists("HEAD") && (exists("objects") || exists("commondir"))
}

// Symlinks are resolved, including for not-yet-existing paths, so a link
// inside root pointing outside is caught.
func isWithin(root, target string) (bool, error) {
	// Both sides must go Abs first, then symlink resolution, or relative paths
	// under a symlinked CWD compare "outside".
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false, fmt.Errorf("resolve root %q: %w", root, err)
	}
	physRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return false, fmt.Errorf("resolve root %q: %w", root, err)
	}

	// Resolve symlinks in the target path, walking up if needed.
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return false, err
	}
	resolved, err := resolveClosest(absTarget)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(physRoot, resolved)
	if err != nil {
		return false, err
	}
	if rel == "." {
		return true, nil
	}
	if strings.HasPrefix(rel, "..") {
		return false, nil
	}
	// On non-Unix filesystems Rel can return paths like "..\foo". The
	// prefix check above covers that. Anything else is "inside".
	return true, nil
}

func resolveClosest(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved, nil
	}
	// Walk up until we find a parent that exists.
	parent := filepath.Dir(path)
	if parent == path {
		// Reached the root without finding anything — return path as-is.
		return path, nil
	}
	resolvedParent, err := resolveClosest(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolvedParent, filepath.Base(path)), nil
}

func shorten(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
