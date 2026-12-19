// Package bash implements the `bash` tool: run a shell command via
// /bin/sh -c (or %COMSPEC on Windows) with a timeout. Gated by the
// permission Policy — without --yolo every bash call is refused with
// instructions for the model to surface the request to the user.
package bash

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/whyiyhw/seek/internal/bgjob"
	"github.com/whyiyhw/seek/internal/childenv"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/sandbox"
	"github.com/whyiyhw/seek/internal/tools"
)

var schemaBytes = []byte(`{
  "type": "object",
  "properties": {
    "command":    {"type": "string", "description": "Shell command. Runs under /bin/sh -c (POSIX) or cmd.exe /C (Windows)."},
    "timeout_ms": {"type": "integer", "description": "Timeout in milliseconds. Default 120000 (2m), max 600000 (10m).", "minimum": 100, "maximum": 600000},
    "run_in_background": {"type": "boolean", "description": "Run the command detached and return a handle (bg-N) immediately instead of blocking. Track it with the monitor tool (poll/wait/kill). Use for long builds, test suites, and dev servers. timeout_ms is ignored in background mode; the job lives until it exits, you kill it, or the session ends."}
  },
  "required": ["command"],
  "additionalProperties": false
}`)

const description = "Execute a shell command. Prefer dedicated tools (git, grep, read, list_dir, webfetch) for repo inspection — use bash only when no dedicated tool covers the need. Counting files or comparing their sizes is list_dir work (it recurses and prints per-entry sizes), not find/wc/stat. By default seek refuses bash; the user can opt in in-session (/yolo or Shift+Tab in the TUI) or by starting a fresh session with --yolo. When allowed, combined stdout/stderr is returned; output over 32 KiB keeps the head AND the tail, eliding the middle, so a test/build verdict at the end is never lost. Use timeout_ms to bound long-running commands. Set run_in_background to start a long task (build / test suite / dev server) detached and track it with the monitor tool instead of blocking the turn. NEVER chain commands (';' is not even a separator in the Windows cmd.exe shell, and chains defeat per-command output and permission granularity) — one command per call, several independent tasks = parallel dedicated-tool calls. Do not run read-only git (log/diff/status/show) here — the git tool covers those; bash is for mutating git (commit/push) and non-git work."

const (
	defaultTimeoutMS = 120_000
	maxTimeoutMS     = 600_000
	maxOutputBytes   = 32 * 1024
	// headOutputBytes is how much of the START of an over-budget output
	// is kept. The rest of the budget goes to the TAIL — see clampOutput
	// for why the split is lopsided in the tail's favour.
	headOutputBytes = 8 * 1024
	// Grace period after killProcessGroup before abandoning cmd.Wait().
	// Covers slow reaping; prevents indefinite hang when kill fails
	// (e.g. WSL sudo waiting on a Windows credential dialog).
	killWaitGrace = 5 * time.Second
)

// elisionMarker is the notice spliced between the kept head and tail of
// an over-budget output. It is wire-visible to the model, so it says
// explicitly that the tail survived — otherwise the model reasonably
// assumes a truncated result ends where the evidence ends.
const elisionMarker = "\n\n... [%d KiB elided from the middle of the output — the head and the TAIL below are intact; re-run with a narrower command, or redirect to a file and `read` it, to see the elided span] ...\n\n"

// clampOutput bounds captured output to maxOutputBytes while keeping
// BOTH ends, and reports how many bytes were dropped.
//
// The naive fix — output[:maxOutputBytes] — keeps the head and drops the
// tail, which is exactly backwards for the commands models actually run.
// `go test ./...`, `npm run build`, `make`, `pytest` all put the verdict
// LAST: a wall of passing lines, then the failure summary. Head-only
// truncation feeds the model the wall, drops the verdict, and the model
// concludes the run passed. That is a silent wrong answer, not a
// degraded one — the worst failure shape available.
//
// The split favours the tail (8 KiB head / ~24 KiB tail) because the
// head's job is only to identify WHAT ran and how it started, while the
// tail carries the outcome. Both cuts land on line boundaries so neither
// end starts or stops mid-line.
func clampOutput(out []byte) (clamped []byte, elidedBytes int) {
	if len(out) <= maxOutputBytes {
		return out, 0
	}

	// Reserve room for the marker itself so the result stays within
	// budget even after splicing (worst-case KiB count is 6 digits for
	// any output a shell can realistically produce; pad generously).
	markerBudget := len(fmt.Sprintf(elisionMarker, 999999))

	head := headOutputBytes
	tail := maxOutputBytes - head - markerBudget
	if tail < 0 {
		// Degenerate config (marker larger than the budget). Fall back to
		// tail-only: the verdict matters more than the preamble.
		head, tail = 0, maxOutputBytes
	}

	// Extend the head back to the last newline inside its window so the
	// kept prefix ends on a complete line.
	if head > 0 {
		if nl := bytes.LastIndexByte(out[:head], '\n'); nl >= 0 {
			head = nl + 1
		}
	}
	// Pull the tail start forward to just after the first newline in its
	// window so the kept suffix begins on a complete line.
	tailStart := max(len(out)-tail, head)
	if nl := bytes.IndexByte(out[tailStart:], '\n'); nl >= 0 && tailStart+nl+1 < len(out) {
		tailStart += nl + 1
	}

	elided := tailStart - head
	if elided <= 0 {
		// Line-boundary adjustment consumed the gap; nothing to elide.
		return out, 0
	}

	var b bytes.Buffer
	b.Grow(head + markerBudget + (len(out) - tailStart))
	b.Write(out[:head])
	fmt.Fprintf(&b, elisionMarker, (elided+1023)/1024)
	b.Write(out[tailStart:])
	return b.Bytes(), elided
}

var errKillWaitGrace = errors.New("bash: process did not exit after kill")

// CancelledAnnotation is what formatResult splices into the header of a
// command the TURN's cancellation killed (Esc / session/cancel), as
// opposed to a deadline (", TIMED OUT"). Two readers depend on it:
//
//   - the model. Before c_ypfwjz a cancelled `sleep 90` read back as
//     "(exit=-1, elapsed=24.094s)" and nothing else — the same shape as a
//     command that ran and failed, so the model could not tell the user
//     had pressed stop.
//   - the ACP lane's closing-frame mapping (cmd/seek acpUpdate via
//     CancelledResult): ACP v1's tool_call status has no "cancelled"
//     member, so the frame reports failed and this text is what makes
//     "interrupted" distinguishable from "broke".
//
// Wire-format contract, the [plan: approved] precedent: parsed text, so
// none of the words before ", CANCELLED" may be reworded, and additions
// go AFTER the annotation (inside the parens is fine — the annotation
// itself carries no ')' so the header still ends at the first ")\n").
const CancelledAnnotation = ", CANCELLED — the user cancelled the turn; this command did not finish"

// CancelledResult reports whether a bash result string came from a
// cancelled turn. Only the header is trusted (the body may contain
// anything the command printed): same posture as bashExitCode in
// cmd/seek, and why the annotation must never contain a ')'.
func CancelledResult(result string) bool {
	if !strings.HasPrefix(result, "$ ") {
		return false
	}
	i := strings.Index(result, "\n(exit=")
	if i < 0 {
		return false
	}
	header := result[i+len("\n(exit="):]
	if end := strings.Index(header, ")\n"); end >= 0 {
		header = header[:end]
	}
	return strings.Contains(header, CancelledAnnotation)
}

// lockedBuffer wraps bytes.Buffer for concurrent writes from os/exec pipe
// goroutines and a post-Wait read on the main goroutine. When killWaitGrace
// expires before cmd.Wait() returns (e.g. WSL sudo), we still need a safe
// partial snapshot of captured output.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) snapshot() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Clone(b.buf.Bytes())
}

type Args struct {
	Command         string `json:"command"`
	TimeoutMS       int    `json:"timeout_ms,omitempty"`
	RunInBackground bool   `json:"run_in_background,omitempty"`

	// strippedCD is not JSON. It records that Execute dropped a redundant
	// leading `cd <cwd> && ` (see stripcd.go) so the result header can
	// say so — the model sees what it wrote plus a note, never a silent
	// rewrite.
	strippedCD bool
}

type Tool struct {
	policy  *permission.Policy
	bgMgr   *bgjob.Manager
	deny    func(command string) (bool, string)
	sandbox *sandbox.Options
	// sandboxGate, when non-nil, resolves the confinement AT EXEC TIME and
	// supersedes `sandbox`. The yolo lane needs that resolution to be late:
	// whether the jail applies depends on the LIVE preference, and `/yolo`
	// can be typed mid-session (a startup-only decision would leave an
	// unattended session unjailed for the rest of its life). nil = the
	// static field is the whole story (every existing caller).
	sandboxGate func() *sandbox.Options
	envKeep     []string
	// advisory caps the success-path [hint:] trailer to one firing per
	// class per session. Nil in a zero-value Tool (tests) → uncapped.
	advisory *advisoryLimiter
	// runner optionally delegates FOREGROUND execution to an out-of-process
	// executor — the ACP lane's client terminal (acp_terminal.go). Nil on
	// every other lane, so their behaviour is byte-for-byte unchanged.
	runner Runner
	// askTools mirrors the lane's picker mount set: true when the registry
	// carries ask_user/propose. The plan-analyze denial hint names those
	// tools only in that case (card c_agq2v4). Defaults to true so a Tool
	// built without the option (unit fixtures, other hosts) keeps the
	// historical wording.
	askTools bool
}

// WithAskTools records whether this lane's registry carries the picker
// tools (ask_user / propose). Only the plan-analyze DENIAL hint reads it:
// pointing a picker-less lane at propose() would send the model at an
// "unknown tool" wall. Production wiring: cmd/seek's mountsAskTools.
func (t Tool) WithAskTools(v bool) Tool {
	t.askTools = v
	return t
}

// RunnerRequest is everything an out-of-process executor needs to reproduce
// the local execution contract for one command.
type RunnerRequest struct {
	// Command is the command as the local shell would run it (after
	// stripRedundantCD — the same text the local path hands /bin/sh).
	Command string
	// Cwd is the policy's pinned working directory ("" = the runner's own).
	Cwd string
	// Timeout is the clamped deadline the caller expects the command to
	// finish within.
	Timeout time.Duration
	// CallID is the agent's tool-call id, read from the ctx
	// (tools.CallIDFromContext). Runners that must tie side state to a
	// tool call (the ACP terminal id) key on it. May be empty in tests.
	CallID string
	// Env is the EXACT environment the local path would hand the child
	// (childEnv: credential-scrubbed, bash_env_passthrough applied).
	//
	// This is a security contract, not a convenience. A Runner executes
	// the command somewhere it does not own the process table — a client
	// that spawns from ITS OWN environment, which holds credentials the
	// scrub above never saw (DEEPSEEK_API_KEY, GH_TOKEN, …) and which a
	// wire `env` parameter can only add to, never remove from. So the
	// Runner must make the command see EXACTLY Env — typically by starting
	// from an empty environment and setting each entry — or answer
	// handled=false and let the command run locally. Delegating without
	// honouring Env hands every credential in the client's environment to
	// a model-chosen command.
	Env []string
}

// Result is what a Runner reports back. The fields are deliberately the
// same facts the local path derives from os/exec, so the caller can format
// ONE result string shape regardless of who executed.
type Result struct {
	Output   string
	ExitCode int
	// TimedOut marks a command the runner had to kill at the deadline —
	// it rides the header as ", TIMED OUT" exactly like the local path.
	TimedOut bool
	// Cancelled marks a command the TURN's cancellation killed (Esc /
	// session/cancel), as opposed to a deadline: it rides the header as
	// ", CANCELLED …" and is what makes the ACP lane report the closing
	// tool_call_update as failed instead of completed (c_ypfwjz). Never
	// set together with TimedOut — a killed command did not finish either
	// way, but the two causes need different words.
	Cancelled bool
	// Truncated marks output the runner bounded by its own byte limit.
	// Honest annotation, model-visible, so a cut tail is never mistaken
	// for the command's real ending.
	Truncated bool
}

// Runner executes a command somewhere else (a client-owned terminal). The
// bool reports whether it handled the call; false means "fall back to
// local execution" (unarmed lane, circuit breaker tripped, …).
//
// A Runner that cannot make the command see EXACTLY req.Env (and nothing
// else) MUST answer false — see RunnerRequest.Env for why that is the
// line the delegation is not allowed to cross.
type Runner func(ctx context.Context, req RunnerRequest) (Result, bool)

// WithRunner installs the optional out-of-process executor. Guards (deny /
// permission), argument validation and the background branch ALL still run
// here — only a foreground execution is delegable, and only when the runner
// says it handled it. Result formatting is shared with the local path, so
// the model sees the same bytes either way.
//
// The ACP lane is the only caller today: its client (paseo/Zed) can run the
// command in a terminal it renders, which is what makes the tool card show a
// real terminal stream instead of a text blob (card c_jvz5cu).
func (t Tool) WithRunner(r Runner) Tool {
	t.runner = r
	return t
}

// WithEnvPassthrough names variables that survive the credential scrub
// applied to every command this tool runs (see childEnv). Use it for the
// case where a user's workflow genuinely needs a credential visible to
// the shell — `gh pr create` wanting GH_TOKEN is the canonical one.
//
// Names are matched exactly and case-insensitively; there is no
// globbing, so allowing one token cannot silently allow its neighbours.
// Wired from config (`bash_env_passthrough`) in cmd/seek.
func (t Tool) WithEnvPassthrough(names []string) Tool {
	t.envKeep = names
	return t
}

// childEnv is the environment handed to every command the model runs.
//
// It is set EXPLICITLY rather than left nil: Go inherits the full parent
// environment when cmd.Env is nil, which would hand DEEPSEEK_API_KEY,
// GH_TOKEN and every other credential in seek's environment to a
// model-chosen command — and to everything that command transitively
// spawns (npm postinstall, Makefile recipes, build scripts).
//
// The OS sandbox does not cover this: seatbelt/landlock confine file
// effects, not environment inheritance. So the gate has to be here.
//
// This also propagates correctly through the Linux sandbox trampoline,
// which re-execs with os.Environ() of the already-scrubbed child.
func (t Tool) childEnv() []string {
	return childenv.Sanitized(t.envKeep...)
}

// WithSandbox runs commands inside an OS sandbox (v7 柱 O) — on macOS,
// seatbelt, on Linux Landlock, confining writes to opt.WritableDirs. Used
// by autopilot to jail unattended subagents to the project tree. No-op on
// Windows. Composes with WithDeny / WithBackground; nil = no sandbox.
func (t Tool) WithSandbox(opt sandbox.Options) Tool {
	t.sandbox = &opt
	return t
}

// WithSandboxGate confines commands per a resolver consulted AT EXEC TIME
// (nil = run unconfined this time). Supersedes WithSandbox. The yolo lane
// wires it so `sandbox.enabled` applies to every yolo command and to the
// remainder of a session the user just switched to yolo — the jail is a
// property of the LIVE preference, not of a startup snapshot (card
// c_5hdekz).
func (t Tool) WithSandboxGate(fn func() *sandbox.Options) Tool {
	t.sandboxGate = fn
	return t
}

// sandboxOptions is the confinement in force for THIS call: the gate's
// answer when one is installed, the static option otherwise. Nil = run
// unconfined. Everything below (argv wrapping, the runner-delegation
// guard, the denial attribution) reads it here so a gated tool and a
// statically-confined tool behave identically.
func (t Tool) sandboxOptions() *sandbox.Options {
	if t.sandboxGate != nil {
		return t.sandboxGate()
	}
	return t.sandbox
}

// cmdExeCmdLine builds the raw CreateProcess command line for
// `cmd.exe /C <command>`: `cmd.exe /S /C "<command>"`.
//
// os/exec joins Args with CommandLineToArgvW quoting (syscall.EscapeArg),
// which escapes an embedded `"` as `\"`. cmd.exe does not treat
// backslash as an escape, so `echo ran > "C:\dir\f"` reached cmd as
// `cmd.exe /C "echo ran > \"C:\dir\f\""`: cmd stripped the outer pair,
// took the backslashes literally, and the redirect target became
// `\C:\dir\f\` — the file was never written (windows CI: acp_deny_e2e
// sentinels never appeared). With /S, cmd strips exactly the outer
// quotes and runs the text in between verbatim — the documented /S rule.
func cmdExeCmdLine(command string) string {
	return `cmd.exe /S /C "` + command + `"`
}

// shellArgv builds the argv for command, wrapped in the OS sandbox when
// opt is non-nil. Off-sandbox it's the plain `/bin/sh -c` (or cmd.exe)
// argv, so the existing exec machinery (Setsid + process-group kill) is
// unchanged.
func (t Tool) shellArgv(command string, opt *sandbox.Options) (string, []string) {
	name, args := "/bin/sh", []string{"-c", command}
	if runtime.GOOS == "windows" {
		name, args = "cmd.exe", []string{"/C", command}
	}
	if opt != nil {
		name, args = sandbox.Argv(*opt, name, args...)
	}
	return name, args
}

// New returns a bash tool gated by the given permission policy.
func New(p *permission.Policy) Tool {
	// askTools defaults TRUE: a Tool built without the option keeps the
	// historical hint wording (tests, other hosts). cmd/seek — the only
	// production wiring — replaces it with the lane's mount set.
	return Tool{policy: p, advisory: &advisoryLimiter{}, askTools: true}
}

// WithDeny installs a command guard checked before permission/exec. When
// the guard returns true, the command is refused with a model-visible
// result (not a fatal error) carrying the reason. Used by the unattended
// lanes (goal / autopilot / SEEK_ACP_YOLO ACP) to deny remote ops
// (push / PR) while yolo keeps local work open (v7 柱 N D2);
// composes with WithBackground. nil guard = no restriction.
func (t Tool) WithDeny(fn func(command string) (deny bool, reason string)) Tool {
	t.deny = fn
	return t
}

// denyHint is the recovery line appended to every command-guard refusal.
// The permission deny path (plan-analyze) already ends in "Hint: …"; the
// two denial families must read alike or the model learns the wrong
// recovery move — on a guard hit it used to go looking for a rewrite the
// matcher would miss. The guard is a lane policy, not a permission state
// to flip: the move is to hand the command to the human (c_ajza7r).
const denyHint = "a command guard refused this — the command did not run. Do not rephrase it to dodge the match; if the user asked for it in this session, hand it back for them to run in their terminal or via a shell script."

// WithBackground wires the session's background-job manager, enabling
// run_in_background. Optional: without it, background launches are
// refused while foreground bash keeps working — keeps 柱 K independently
// rollback-able (v6 §2.2). Mirrors write/edit's WithSnapshotter builder.
func (t Tool) WithBackground(mgr *bgjob.Manager) Tool {
	t.bgMgr = mgr
	return t
}

func (Tool) Name() string            { return "bash" }
func (Tool) Description() string     { return description }
func (Tool) Schema() json.RawMessage { return schemaBytes }

func (t Tool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	var a Args
	if err := tools.UnmarshalStrict("bash", raw, &a, "command", "timeout_ms", "run_in_background"); err != nil {
		return "", err
	}
	if a.Command == "" {
		return "", tools.MissingField("bash", "command", raw, "command", "timeout_ms", "run_in_background")
	}

	// Command guard (autopilot no-remote, etc.) — refused as a
	// model-visible result, not a fatal error, so the model adapts.
	if t.deny != nil {
		if blocked, reason := t.deny(a.Command); blocked {
			// Keep the "[bash: blocked — " prefix byte-identical (wire
			// format — tests and the model match on it, same class as
			// "[plan: approved]"), and append the same Hint: shape the
			// permission deny path uses so the two refusal families read
			// alike (c_ajza7r).
			return fmt.Sprintf("[bash: blocked — %s]\n$ %s\nHint: %s", reason, a.Command, denyHint), nil
		}
	}

	if err := t.policy.Check(permission.Action{
		Kind:     permission.KindBash,
		Command:  a.Command,
		ReadOnly: isReadOnlySafe(a.Command),
	}); err != nil {
		// Plan-analyze denial — append a command-specific hint so the
		// model gets pointed at the right alternative (use the git
		// tool, drop the cd prefix, use go vet instead of go test,
		// etc.) at the exact moment it's about to retry. Other workflow
		// / pref deny paths get the vanilla message — their hints
		// ("--yolo", "user declined") already point the model the
		// right way.
		if errors.Is(err, permission.ErrDenied) && t.policy.Workflow() == permission.WorkflowPlanAnalyze {
			if hint := planAnalyzeBashHint(a.Command, t.askTools); hint != "" {
				return "", fmt.Errorf("%w. Hint: %s", err, hint)
			}
		}
		return "", err
	}

	// Confinement for THIS call, resolved once: the yolo lane's gate reads
	// the live preference, so a `/yolo` typed mid-session applies from the
	// very next command on. Nothing below re-consults it — argv wrapping,
	// the runner-delegation refusal and the denial attribution must all
	// describe the same jail.
	sb := t.sandboxOptions()

	// Background launch: permission already cleared above (same KindBash
	// gate). Detach and return a handle immediately — never block the turn,
	// never bind the process to the turn ctx (PRD §4 D5).
	if a.RunInBackground {
		execCmd, stripped := stripRedundantCD(a.Command, t.policy.CWD())
		return t.runBackground(execCmd, a.Command, stripped, sb)
	}

	// Permission above saw the model's ORIGINAL command (the approval text
	// must be what the model asked for); from here on the shell gets the
	// stripped form. See stripcd.go for why this is narrower than "remove
	// cd", and for why the echo below keeps the original.
	execCommand, stripped := stripRedundantCD(a.Command, t.policy.CWD())
	if stripped {
		a.strippedCD = true
	}

	timeout := a.TimeoutMS
	if timeout <= 0 {
		timeout = defaultTimeoutMS
	}
	if timeout > maxTimeoutMS {
		timeout = maxTimeoutMS
	}

	cctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
	defer cancel()

	// Out-of-process execution: the ACP lane's client terminal (c_jvz5cu).
	// Only a FOREGROUND command is delegable — every guard above already
	// ran — and a runner that declines (unarmed / circuit-broken) falls
	// straight through to the local path below. The result is assembled by
	// the SAME formatter, so the model reads identical bytes either way.
	//
	// A sandboxed tool never delegates: the OS jail (WithSandbox /
	// WithSandboxGate) is applied by wrapping the LOCAL argv, and a client
	// terminal is not a process seek can jail — delegating here would run
	// an unjailed copy of a command the lane asked to confine. Nothing
	// wires the two today; the guard is what keeps it that way.
	if t.runner != nil && sb == nil {
		start := time.Now()
		if r, ok := t.runner(ctx, RunnerRequest{
			Command: execCommand,
			Cwd:     t.policy.CWD(),
			Timeout: time.Duration(timeout) * time.Millisecond,
			CallID:  tools.CallIDFromContext(ctx),
			Env:     t.childEnv(),
		}); ok {
			return t.formatResult(a.Command, execCommand, a, execOutcome{
				output:          []byte(r.Output),
				exitCode:        r.ExitCode,
				timedOut:        r.TimedOut,
				cancelled:       r.Cancelled,
				dur:             time.Since(start),
				clientTruncated: r.Truncated,
			}, sb), nil
		}
	}

	shell, shArgs := t.shellArgv(execCommand, sb)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(cctx, shell, shArgs...)
		useRawCmdLine(cmd, shArgs)
	} else {
		// We use exec.Command (NOT CommandContext) on Unix because
		// exec.CommandContext only kills the direct child PID when the
		// context is cancelled. With detachStdin creating a new session
		// (Setsid), the child (sh) forks grandchildren (e.g. `sleep`)
		// that inherit the stdout/stderr pipe fds. Killing sh alone
		// orphans them but the pipes stay open → cmd.Wait() deadlocks.
		// Instead we kill the whole process group (negative PID) via a
		// dedicated goroutine.
		cmd = exec.Command(shell, shArgs...)
	}
	// Pin the working directory to the project root the policy was
	// configured with, NOT whatever the process happens to be in.
	// Without this we'd inherit os.Getwd() at exec time — fragile if
	// anything inside the program (a tool, a test, a future feature)
	// ever calls os.Chdir. Pinning here also means relative paths in
	// model-issued commands resolve to the right project root, so the
	// model doesn't need `cd /abs/path && …` prefixes (the system
	// prompt promises this; here is where the promise becomes load-
	// bearing).
	if cwd := t.policy.CWD(); cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Env = t.childEnv()

	detachStdin(cmd)

	var buf lockedBuffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	start := time.Now()
	err := func() error {
		if runtime.GOOS == "windows" {
			return cmd.Run()
		}
		// Unix: start manually so we can kill the process group on cancel.
		// With Setsid, the child (sh) forks grandchildren that inherit pipe
		// fds; killing only sh orphans them and the pipes stay open, causing
		// cmd.Wait() to deadlock (test: TestBash_ContextCancel_KillsProcess).
		if e := cmd.Start(); e != nil {
			return e
		}
		waitDone := make(chan error, 1)
		go func() {
			waitDone <- cmd.Wait()
		}()
		select {
		case err := <-waitDone:
			return err
		case <-cctx.Done():
			killProcessGroup(cmd)
			select {
			case err := <-waitDone:
				return err
			case <-time.After(killWaitGrace):
				return errKillWaitGrace
			}
		}
	}()
	dur := time.Since(start)

	output := buf.snapshot()

	exitCode := 0
	timedOut := false
	cancelled := false
	if err != nil {
		forcedExit := errors.Is(err, errKillWaitGrace)
		if errors.Is(cctx.Err(), context.DeadlineExceeded) {
			timedOut = true
			forcedExit = true
		}
		if errors.Is(cctx.Err(), context.Canceled) {
			// The TURN died under the command (Esc / session/cancel), not
			// the command's own deadline: say so in the result instead of
			// letting "exit=-1" read like an ordinary failure (c_ypfwjz).
			cancelled = true
			forcedExit = true
		}
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			exitCode = ee.ExitCode()
		} else if !forcedExit {
			// Non-exit error (e.g. shell not found). Surface verbatim so
			// the model can adjust. The output is clamped here only so the
			// error text stays within the same budget.
			errOut, _ := clampOutput(output)
			return "", fmt.Errorf("bash: %w (output: %s)", err, string(errOut))
		}
	}

	return t.formatResult(a.Command, execCommand, a, execOutcome{
		output:    output,
		exitCode:  exitCode,
		timedOut:  timedOut,
		cancelled: cancelled,
		dur:       dur,
	}, sb), nil
}

// execOutcome is the raw material both execution paths produce, kept in
// one shape so the result formatter has exactly one implementation (the
// byte-identity requirement of the Runner seam).
type execOutcome struct {
	output          []byte
	exitCode        int
	timedOut        bool
	cancelled       bool // the turn's ctx died under the command (not a deadline)
	dur             time.Duration
	clientTruncated bool // runner-reported truncation (its own byte limit)
}

// formatResult renders the model-visible tool result: the `$ cmd` /
// `(exit=…)` header, the (clamped) output, the advisory hint, and the
// sandbox attribution. Shared by the local and runner paths — the fast-path
// assertion in the card is that these are byte-for-byte identical. sb is the
// confinement resolved for this call (nil = unconfined), the same value the
// argv was built from.
func (t Tool) formatResult(shownCommand, execCommand string, a Args, o execOutcome, sb *sandbox.Options) string {
	// Both paths funnel through the same budget: a runner reports output
	// bounded by its own client-side limit, the local path by pipes — the
	// clamp is what makes the two results byte-comparable.
	output, elidedBytes := clampOutput(o.output)
	header := fmt.Sprintf("$ %s\n(exit=%d, elapsed=%s", shownCommand, o.exitCode, o.dur.Round(time.Millisecond))
	if o.timedOut {
		header += ", TIMED OUT"
	}
	if o.cancelled {
		header += CancelledAnnotation
	}
	if elidedBytes > 0 {
		header += fmt.Sprintf(", %d bytes elided mid-output (head+tail kept)", elidedBytes)
	}
	if o.clientTruncated {
		header += ", output truncated by the client terminal's byte limit"
	}
	if a.strippedCD {
		header += ", ran without the redundant `cd` prefix"
	}
	header += ")\n"
	result := header + string(output)
	// Success-path advisory: a nudge about a better shape for NEXT time.
	// Measured 2026-11-22 and cut down to two classes capped at one
	// firing each per session — see hint.go for the table and the
	// reasoning. Denials are a different mechanism (the command did not
	// run, so the model must change): planAnalyzeBashHint above.
	if advisory := bashAdvisory(execCommand, t.advisory); advisory != "" {
		result += "\n[hint: " + advisory + "]\n"
	}
	// Sandbox attribution: a jail denial is indistinguishable from an
	// ordinary failure in the raw output, and the confusion is most
	// expensive under autopilot where nobody is watching the model retry
	// a path it will never be allowed to write. Appended (not
	// substituted) so the command's own output stays intact.
	if diag, hint := diagnoseSandbox(sb, o.exitCode, result); diag != sandboxDiagNone {
		result += "\n[sandbox: " + hint + "]\n"
	}
	return result
}

// runBackground launches the command detached and returns immediately
// with a handle. Crucially it binds the process to NOTHING ctx-wise (no
// turn ctx, no timeout ctx): a background job must outlive the turn that
// started it (PRD §4 D5). Cleanup is via the monitor tool's kill or the
// manager's Shutdown at session end — never via turn cancellation.
func (t Tool) runBackground(execCommand, shownCommand string, strippedCD bool, sb *sandbox.Options) (string, error) {
	if t.bgMgr == nil {
		return "", errors.New("bash: background execution is unavailable in this session (run_in_background not supported here)")
	}
	job, err := t.bgMgr.Launch(execCommand)
	if err != nil {
		return "", err // concurrency cap reached — message is already actionable
	}

	shell, shArgs := t.shellArgv(execCommand, sb)
	cmd := exec.Command(shell, shArgs...)
	useRawCmdLine(cmd, shArgs)
	if cwd := t.policy.CWD(); cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Env = t.childEnv()
	detachStdin(cmd)
	// Stdout == Stderr (same *Job): os/exec shares a single pipe + copy
	// goroutine, so combined output streams into the ring buffer with no
	// interleave race.
	cmd.Stdout = job
	cmd.Stderr = job

	if err := cmd.Start(); err != nil {
		job.Finish(-1)
		return "", fmt.Errorf("bash: failed to start background job: %w", err)
	}
	job.SetKiller(func() error {
		killProcessGroup(cmd)
		return nil
	})
	go func() {
		job.Finish(exitCodeOf(cmd.Wait()))
	}()

	note := ""
	if strippedCD {
		note = " (ran without the redundant `cd` prefix)\n"
	}
	return fmt.Sprintf("[bg: started %s] $ %s\n%sTrack with the monitor tool: monitor(job=%q, action=poll|wait|kill).", job.ID, shownCommand, note, job.ID), nil
}

// exitCodeOf extracts a process exit code from cmd.Wait's error: 0 on
// success, the real code on ExitError, -1 for anything else (killed,
// shell-not-found, …).
func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}
