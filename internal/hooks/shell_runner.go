// ShellRunner runs user-configured shell hooks. pre_prompt is a
// PreTurnObserver, not a PrePromptHook: shell stdout must not enter the prompt
// (except pre_prompt_inject, shell_inject.go).
package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/whyiyhw/seek/internal/hooksconfig"
)

const (
	// envPrefix is the wire-format prefix every shell hook env var
	// starts with. Per PRD §3.3.
	envPrefix = "SEEK_"

	// resultBudget caps how many bytes of tool result we hand to a
	// post_tool hook via SEEK_TOOL_RESULT. Matches PRD §3.3.
	resultBudget = 4096

	// truncationMarker is appended to SEEK_TOOL_RESULT when the
	// original result exceeded resultBudget. Documented wire format
	// — third-party tooling may match on it.
	truncationMarker = " [truncated]"
)

// ShellRunner is deliberately not hot-reloadable: config warnings show at
// startup and the set of active hooks stays stable.
type ShellRunner struct {
	cfg   hooksconfig.Config
	audit *hooksconfig.AuditLog

	// runtime stamps, populated by OnSessionStart (and constructor
	// for tests / non-TUI launches). Protected by mu because
	// pre_tool can fire concurrently with session_end shutdown.
	mu          sync.RWMutex
	version     string
	sessionID   string
	projectID   string
	projectPath string

	// now / exec are seams for tests so they can drive time forward
	// without sleeping and exec without actually shelling out.
	now     func() time.Time
	execCmd func(ctx context.Context, command, cwd string, env []string) (stdout string, exitCode int, err error)
}

// Option configures a ShellRunner at construction.
type Option func(*ShellRunner)

// WithAuditLog plugs in the audit writer. nil means "no auditing".
func WithAuditLog(a *hooksconfig.AuditLog) Option {
	return func(r *ShellRunner) { r.audit = a }
}

func WithVersion(v string) Option {
	return func(r *ShellRunner) { r.version = v }
}

// WithProjectContext sets the project metadata used in env vars before
// the first SessionStart. Useful for non-TUI launches (CLI -p) where
// we want hooks to see consistent project context.
func WithProjectContext(projectID, projectPath string) Option {
	return func(r *ShellRunner) {
		r.projectID = projectID
		r.projectPath = projectPath
	}
}

// WithExecutor swaps the bash exec for tests.
func WithExecutor(fn func(ctx context.Context, command, cwd string, env []string) (string, int, error)) Option {
	return func(r *ShellRunner) { r.execCmd = fn }
}

// NewShellRunner constructs a runner from a merged config. Call
// Register(runner) once on the agent's Registry. nil-safe Config
// (empty Config{}) → all dispatch paths no-op without erroring.
func NewShellRunner(cfg hooksconfig.Config, opts ...Option) *ShellRunner {
	r := &ShellRunner{cfg: cfg, now: time.Now, execCmd: defaultExec}
	for _, o := range opts {
		o(r)
	}
	if r.now == nil {
		r.now = time.Now
	}
	if r.execCmd == nil {
		r.execCmd = defaultExec
	}
	return r
}

// HasHooks reports whether at least one event in cfg has at least one
// (non-skipped) hook. Used by main.go to decide whether to even
// Register — saves a Registry slot when the user has no hooks.
func (r *ShellRunner) HasHooks() bool {
	if r == nil {
		return false
	}
	for _, h := range r.cfg.All() {
		if h.SkipReason == "" {
			return true
		}
	}
	return false
}

// Config returns the runner's snapshot. Used by `seek hooks list` so
// the CLI reads the same merged view the runner dispatches against.
func (r *ShellRunner) Config() hooksconfig.Config { return r.cfg }

// Deliberately not scrubbed through internal/childenv: hooks are the user's
// own shell snippets, often needing credentials, so scrubbing would break them
// without removing any attacker.
func (r *ShellRunner) baseEnv(event string) []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	env := os.Environ()
	env = append(env,
		envPrefix+"VERSION="+r.version,
		envPrefix+"SESSION_ID="+r.sessionID,
		envPrefix+"PROJECT_ID="+r.projectID,
		envPrefix+"PROJECT_PATH="+r.projectPath,
		envPrefix+"EVENT="+event,
	)
	return env
}

// argsJSON renders json.RawMessage to a single-line compact string for
// SEEK_TOOL_ARGS_JSON. Per PRD §3.3 ("紧凑、单行"). Returns "" for nil
// input — the env var contract says missing = empty string.
func argsJSON(args json.RawMessage) string {
	if len(args) == 0 {
		return ""
	}
	// Re-encode to guarantee a single-line compact form even if the
	// model produced indented JSON.
	var v any
	if err := json.Unmarshal(args, &v); err != nil {
		// Pass through opaquely — better than dropping the field.
		return strings.TrimSpace(string(args))
	}
	b, err := json.Marshal(v)
	if err != nil {
		return strings.TrimSpace(string(args))
	}
	return string(b)
}

func truncatedResult(result string) string {
	if len(result) <= resultBudget {
		return result
	}
	return result[:resultBudget] + truncationMarker
}

// Callers must short-circuit on h.SkipReason before calling: what a skip means
// differs per event.
func (r *ShellRunner) runHook(ctx context.Context, h hooksconfig.Hook, tool, sid string, env []string) (string, int, bool) {
	stdout, entry, timedOut := r.execHook(ctx, h, tool, sid, env)
	r.writeAudit(entry)
	return stdout, entry.ExitCode, timedOut
}

// execHook leaves writing the audit entry to the caller.
func (r *ShellRunner) execHook(ctx context.Context, h hooksconfig.Hook, tool, sid string, env []string) (string, hooksconfig.AuditEntry, bool) {
	if h.SkipReason != "" {
		return "", hooksconfig.AuditEntry{
			Event:       h.Event,
			Hook:        h.Name,
			Tool:        tool,
			SubagentSID: sid,
			ExitCode:    0, // success-equivalent so observer paths don't trip
			Reason:      "skipped: " + h.SkipReason,
		}, false
	}
	timeout := time.Duration(h.EffectiveTimeoutMs()) * time.Millisecond
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r.mu.RLock()
	cwd := r.projectPath
	r.mu.RUnlock()
	if cwd == "" {
		if d, err := os.Getwd(); err == nil {
			cwd = d
		}
	}
	start := r.now()
	stdout, code, err := r.execCmd(cctx, h.Command, cwd, env)
	dur := r.now().Sub(start)
	timedOut := cctx.Err() == context.DeadlineExceeded
	reason := ""
	if timedOut {
		reason = fmt.Sprintf("timeout after %dms", h.EffectiveTimeoutMs())
	} else if err != nil && code == 0 {
		// exec.Command errors that didn't translate to an exit code
		// (e.g. bash missing) — flag distinctly so audit consumers
		// can tell "exit 0 fine" from "exec failed".
		reason = err.Error()
		code = -1
	}
	return stdout, hooksconfig.AuditEntry{
		Event:       h.Event,
		Hook:        h.Name,
		Tool:        tool,
		SubagentSID: sid,
		DurationMs:  dur.Milliseconds(),
		ExitCode:    code,
		Denied:      h.Event == hooksconfig.EventPreTool && code != 0,
		Reason:      reason,
	}, timedOut
}

func (r *ShellRunner) writeAudit(e hooksconfig.AuditEntry) {
	if r.audit == nil {
		return
	}
	r.mu.RLock()
	e.SessionID = r.sessionID
	r.mu.RUnlock()
	if e.TS == "" {
		e.TS = r.now().UTC().Format(time.RFC3339)
	}
	_ = r.audit.Append(e)
}

// A timeout or exec failure (e.g. bash missing) also denies: a broken bash
// must not silently let traffic past a hook the user believes is gating.
func (r *ShellRunner) OnPreToolUse(ctx context.Context, in PreToolUseIn) (PreToolUseOut, error) {
	for _, h := range r.cfg.PreTool {
		if !h.MatchTool(in.Name) {
			continue
		}
		if h.SkipReason != "" {
			// A hook that failed the static check is skipped, not converted to
			// deny.
			r.writeAudit(hooksconfig.AuditEntry{
				Event:    hooksconfig.EventPreTool,
				Hook:     h.Name,
				Tool:     in.Name,
				ExitCode: -1,
				Reason:   "skipped: " + h.SkipReason,
			})
			continue
		}
		env := r.baseEnv(hooksconfig.EventPreTool)
		env = append(env,
			envPrefix+"TOOL_NAME="+in.Name,
			envPrefix+"TOOL_ARGS_JSON="+argsJSON(in.Args),
		)
		stdout, code, timedOut := r.runHook(ctx, h, in.Name, "", env)
		if timedOut {
			msg := fmt.Sprintf("hook %q timed out after %dms — treating as deny", h.Name, h.EffectiveTimeoutMs())
			return PreToolUseOut{Deny: msg}, nil
		}
		if code != 0 {
			reason := strings.TrimSpace(stdout)
			if reason == "" {
				reason = fmt.Sprintf("hook %q exited with code %d", h.Name, code)
			}
			return PreToolUseOut{Deny: reason}, nil
		}
	}
	return PreToolUseOut{}, nil
}

// Observer-only: stdout / exit code go to the audit log, never into the prompt
// history.
func (r *ShellRunner) OnPostToolUse(ctx context.Context, ev PostToolUseEvent) {
	for _, h := range r.cfg.PostTool {
		if !h.MatchTool(ev.Name) {
			continue
		}
		env := r.baseEnv(hooksconfig.EventPostTool)
		exitOK := "1"
		if ev.Err != nil {
			exitOK = "0"
		}
		env = append(env,
			envPrefix+"TOOL_NAME="+ev.Name,
			envPrefix+"TOOL_ARGS_JSON="+argsJSON(ev.Args),
			envPrefix+"TOOL_RESULT="+truncatedResult(ev.Result),
			envPrefix+"TOOL_EXIT_OK="+exitOK,
		)
		_, _, _ = r.runHook(ctx, h, ev.Name, "", env)
	}
}

// OnPreTurn fires before the model sees a new user turn. Deliberately
// observer-only — see file-level comment. Hook stdout never reaches
// the prompt because there's no plumbing in PreTurnObserver for it.
func (r *ShellRunner) OnPreTurn(ctx context.Context, ev PreTurnEvent) {
	r.runObserverHooks(ctx, r.cfg.PrePrompt, hooksconfig.EventPrePrompt, "", nil)
}

// OnSessionStart stamps runtime metadata onto the runner so future
// hook dispatches see SEEK_SESSION_ID etc., then runs session_start
// hooks.
func (r *ShellRunner) OnSessionStart(ctx context.Context, ev SessionStartEvent) {
	r.mu.Lock()
	r.sessionID = ev.ID
	if r.projectPath == "" {
		r.projectPath = ev.CWD
	}
	r.mu.Unlock()
	r.runObserverHooks(ctx, r.cfg.SessionStart, hooksconfig.EventSessionStart, "", nil)
}

// OnSessionEnd runs the session_end hooks then closes the audit log.
// Per PRD §3.4 we run synchronously (so the audit write happens
// before process exit). Audit close is best-effort.
func (r *ShellRunner) OnSessionEnd(ctx context.Context, ev SessionEndEvent) {
	r.runObserverHooks(ctx, r.cfg.SessionEnd, hooksconfig.EventSessionEnd, "", nil)
}

func (r *ShellRunner) OnSubagentStart(ctx context.Context, ev SubagentStartEvent) {
	r.runObserverHooks(ctx, r.cfg.SubagentStart, hooksconfig.EventSubagentStart, ev.SID, []string{
		envPrefix + "SUBAGENT_SID=" + ev.SID,
		envPrefix + "SUBAGENT_TYPE=" + ev.Type,
		envPrefix + "SUBAGENT_DESC=" + ev.Desc,
	})
}

func (r *ShellRunner) OnSubagentStop(ctx context.Context, ev SubagentStopEvent) {
	r.runObserverHooks(ctx, r.cfg.SubagentStop, hooksconfig.EventSubagentStop, ev.SID, []string{
		envPrefix + "SUBAGENT_SID=" + ev.SID,
		envPrefix + "SUBAGENT_TYPE=" + ev.Type,
		envPrefix + "SUBAGENT_DESC=" + ev.Desc,
		envPrefix + "SUBAGENT_STATUS=" + ev.Status,
		envPrefix + "SUBAGENT_TURNS=" + strconv.Itoa(ev.Turns),
		envPrefix + "SUBAGENT_TOKENS=" + strconv.FormatInt(ev.Tokens, 10),
	})
}

// OnStop runs stop hooks — once per Prompt() round, after the reply
// has fully settled (any terminal outcome). Env carries
// SEEK_STOP_TURNS / SEEK_STOP_FINISH.
func (r *ShellRunner) OnStop(ctx context.Context, ev StopEvent) {
	r.runObserverHooks(ctx, r.cfg.Stop, hooksconfig.EventStop, "", []string{
		envPrefix + "STOP_TURNS=" + strconv.Itoa(ev.Turns),
		envPrefix + "STOP_FINISH=" + ev.Finish,
	})
}

// OnPreCompact runs pre_compact hooks before /compact rewrites
// history. Env carries SEEK_COMPACT_TRIGGER ("manual" today).
func (r *ShellRunner) OnPreCompact(ctx context.Context, ev PreCompactEvent) {
	r.runObserverHooks(ctx, r.cfg.PreCompact, hooksconfig.EventPreCompact, "", []string{
		envPrefix + "COMPACT_TRIGGER=" + ev.Trigger,
	})
}

// OnNotification runs notification hooks when something surfaces
// outside the TUI text plane (OS notification, ask_user picker). Env
// carries SEEK_NOTIFY_KIND / SEEK_NOTIFY_TITLE.
func (r *ShellRunner) OnNotification(ctx context.Context, ev NotificationEvent) {
	r.runObserverHooks(ctx, r.cfg.Notification, hooksconfig.EventNotification, "", []string{
		envPrefix + "NOTIFY_KIND=" + ev.Kind,
		envPrefix + "NOTIFY_TITLE=" + ev.Title,
	})
}

func (r *ShellRunner) runObserverHooks(ctx context.Context, hs []hooksconfig.Hook, event, sid string, extraEnv []string) {
	for _, h := range hs {
		env := append(r.baseEnv(event), extraEnv...)
		_, _, _ = r.runHook(ctx, h, "", sid, env)
	}
}

// Close flushes the audit log. Optional — main.go calls this in
// `defer`, but the tests use it to assert log content.
func (r *ShellRunner) Close() error {
	if r == nil {
		return nil
	}
	return r.audit.Close()
}

// defaultExec returns exitCode -1 when exec itself failed. stderr is discarded
// on purpose, so a hook's noisy logging never becomes the LLM-facing denial
// text.
func defaultExec(ctx context.Context, command, cwd string, env []string) (string, int, error) {
	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	cmd.Dir = cwd
	cmd.Env = env
	// Empty stdin: PRD §3.4 ("stdin：空"). Without this, exec inherits
	// the parent's stdin which on TUI is the terminal — a hook that
	// reads stdin would block the agent loop indefinitely.
	cmd.Stdin = strings.NewReader("")
	var stdoutBuf, stderrBuf strings.Builder
	cmd.Stdout = &limitedWriter{w: &stdoutBuf, max: 64 * 1024}
	cmd.Stderr = &limitedWriter{w: &stderrBuf, max: 64 * 1024}
	err := cmd.Run()
	if err == nil {
		return strings.TrimRight(stdoutBuf.String(), "\n"), 0, nil
	}
	// Context cancelled (timeout) → bubble up; the caller checks
	// ctx.Err() and surfaces "timeout" specifically.
	if ctx.Err() != nil {
		return strings.TrimRight(stdoutBuf.String(), "\n"), -1, ctx.Err()
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return strings.TrimRight(stdoutBuf.String(), "\n"), ee.ExitCode(), nil
	}
	// Anything else (bash missing, fork failed) → -1 + raw err.
	return strings.TrimRight(stdoutBuf.String(), "\n"), -1, err
}

// limitedWriter silently drops excess bytes so a runaway-stdout hook can't
// blow process memory.
type limitedWriter struct {
	w   io.Writer
	max int
	n   int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n >= l.max {
		return len(p), nil
	}
	room := l.max - l.n
	if len(p) > room {
		n, _ := l.w.Write(p[:room])
		l.n += n
		return len(p), nil
	}
	n, err := l.w.Write(p)
	l.n += n
	return n, err
}
