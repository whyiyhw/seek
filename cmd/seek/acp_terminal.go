// acp_terminal.go wires bash's optional Runner seam (internal/tools/bash
// WithRunner) onto the ACP client's terminal channel (internal/acp/
// terminal.go) — the half of card c_jvz5cu that makes Paseo/Zed render a
// real terminal stream inside the bash tool call.
//
// The layering mirrors acp_approval.go / acp_askuser.go:
//
//   - internal/acp owns the wire types + the five client methods.
//   - this file owns the lane wiring: the capability gate, per-turn
//     session scope, the terminal-id table, the circuit breaker, and the
//     release-after-update ordering.
//   - internal/tools/bash owns the seam: guards/permission/argument
//     validation/background all run locally; only a foreground execution
//     is delegated, and the result string is assembled by the ONE
//     formatter both paths share.
//
// Four constraints from the client contract (read off Paseo's own client
// code — 0.17.4's bundled acp-agent.js, re-checked against 0.19.1's
// app.asar — not assumed):
//
//  1. The card's terminal content resolves against the CLIENT's own
//     terminal table (`extractTerminalContent(content, terminals)`): it
//     must be the SAME terminalId create returned, and release must
//     happen after the last tool_call_update that references it. An early
//     release blanks the card.
//  2. A client that advertises `terminal:true` but has no handler answers
//     -32601. That (and any create failure) trips a SESSION-level circuit
//     breaker: every later bash call runs locally, and the turn never
//     fails because of the terminal channel. Retrying create every turn
//     would cost one round-trip per tool call forever.
//  3. Once create succeeds the command HAS RUN on the client. Falling back
//     to local execution after that point would re-run it (duplicating
//     side effects), so every later step is best-effort and the runner
//     still reports "handled".
//  4. A client spawns the terminal from ITS OWN process environment, and
//     `terminal/create`'s `env` parameter can only ADD to that. Left
//     alone, every credential in the client's environment would reach a
//     model-chosen command — bypassing the scrub the local path applies
//     (internal/childenv). So the delegated argv REBUILDS the scrubbed
//     environment from empty (`env -i`), and a platform where that is not
//     expressible never delegates at all (see terminalEnvPath).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/tools/bash"
)

// acpTerminalOutputLimit is the outputByteLimit handed to terminal/create
// (16 KiB — the same order as the ACP raw-payload cap). The client keeps
// at most this much accumulated output; the tool result says so when the
// client reports truncation, so a cut tail is never mistaken for the
// command's real ending.
const acpTerminalOutputLimit = 16 << 10

// acpTerminals is the ACP lane's terminal-channel state. One per process
// (one ACP server). Constructed in main for the ACP lane only, wired to
// the server in runACP, ARMED at initialize iff the client advertised the
// capability, scoped per turn by Prompt.
type acpTerminals struct {
	mu     sync.Mutex
	tc     *acp.TerminalClient
	armed  bool
	broken bool // circuit breaker: create failed once → local forever
	// envPath is the absolute path of the `env` binary every delegated
	// argv starts with. "" = this platform cannot rebuild the scrubbed
	// environment inside a client terminal, so the lane does not arm
	// (terminalEnvPath) — no terminal stream rather than a lower security
	// posture. Resolved once, at arm.
	envPath string
	turn    *acpTurnScope
	byCall  map[string]string // tool-call id → client terminal id
	limit   int
	// resolveEnvPath yields envPath's candidate. A field so a test can
	// model a platform with no usable `env` without hiding the real one.
	resolveEnvPath func() string
}

// newACPTerminals returns the lane state before the server exists. The
// runner is already installable; it declines (ok=false) until attach+arm.
func newACPTerminals() *acpTerminals {
	return &acpTerminals{
		byCall:         map[string]string{},
		limit:          acpTerminalOutputLimit,
		resolveEnvPath: func() string { return terminalEnvPath(runtime.GOOS) },
	}
}

// attach hands the collector its transport. Called from runACP right after
// the server is built — same construction order as the ask lanes.
func (t *acpTerminals) attach(srv *acp.Server) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.tc = acp.NewTerminalClient(srv)
}

// arm decides whether the terminal channel is used for this connection.
// Called from the Initialize handler, which is the only place the client's
// capabilities are known (and the read loop is serial, so it precedes every
// prompt).
//
// The client's advertisement is necessary, not sufficient: the lane also
// needs a way to hand the command the scrubbed environment (constraint 4
// in the package comment). Without one it stays disarmed for the whole
// session and every bash runs locally.
func (t *acpTerminals) arm(on bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.armed, t.envPath = false, ""
	if !on {
		return
	}
	t.envPath = t.resolveEnvPath()
	if t.envPath == "" {
		fmt.Fprintln(os.Stderr, "acp: terminal channel not used on this platform: cannot rebuild the credential-scrubbed environment in a client terminal; bash runs locally")
		return
	}
	t.armed = true
	fmt.Fprintln(os.Stderr, "acp: terminal channel enabled (client advertises terminal)")
}

// beginTurn / endTurn scope the current prompt (the session id every
// terminal call must carry, and the turn ctx every call must respect).
func (t *acpTerminals) beginTurn(ctx context.Context, sessionID string) {
	t.mu.Lock()
	t.turn = &acpTurnScope{ctx: ctx, sessionID: sessionID}
	t.mu.Unlock()
}

func (t *acpTerminals) endTurn() {
	t.mu.Lock()
	t.turn = nil
	t.mu.Unlock()
}

// trip turns the channel off for the rest of the session after one create
// failure. Permanent by design (see the package comment): the client's
// handler is not going to appear mid-session, and a per-turn retry would
// buy one extra round-trip per bash call forever.
func (t *acpTerminals) trip(err error) {
	t.mu.Lock()
	already := t.broken
	t.broken = true
	t.mu.Unlock()
	if !already {
		fmt.Fprintf(os.Stderr, "acp: terminal channel disabled for this session: %v\n", err)
	}
}

// runner is the bash.Tool.WithRunner seam implementation. It returns
// ok=false whenever the channel cannot (or must not) be used, which sends
// the command down the local execution path — byte-identical result either
// way.
func (t *acpTerminals) runner(ctx context.Context, req bash.RunnerRequest) (bash.Result, bool) {
	t.mu.Lock()
	tc, armed, broken, envPath, turn, limit := t.tc, t.armed, t.broken, t.envPath, t.turn, t.limit
	t.mu.Unlock()
	if tc == nil || !armed || broken || envPath == "" || turn == nil || turn.ctx.Err() != nil {
		return bash.Result{}, false
	}
	// No environment to reproduce, no delegation. A request whose Env is
	// absent cannot be checked against the local path's, and one that
	// would not survive the JSON wire unchanged would hand the command a
	// subtly different environment than local execution (delegableEnv).
	if !delegableEnv(req.Env) {
		return bash.Result{}, false
	}
	sessionID := turn.sessionID

	created, err := tc.Create(ctx, acp.CreateTerminalParams{
		SessionID: sessionID,
		Command:   envPath,
		// NOT `/bin/sh -c <command>`: the client would spawn that from
		// its own environment. The argv rebuilds the scrubbed one first
		// (terminalArgv); the shell the model's command runs in is the
		// same /bin/sh either way.
		Args:            terminalArgv(req.Command, req.Env),
		Cwd:             req.Cwd,
		OutputByteLimit: &limit,
	})
	if err != nil {
		// -32601 / timeout / disconnect / any client error: circuit-break and
		// let this call run locally (the command has NOT run anywhere yet).
		t.trip(err)
		return bash.Result{}, false
	}

	// From here on the command is already running in the client's terminal:
	// no local fallback is allowed (it would run the command twice), so the
	// function always reports handled with the best information available.
	t.mu.Lock()
	t.byCall[req.CallID] = created.TerminalID
	t.mu.Unlock()

	ids := acp.WaitForTerminalExitParams{SessionID: sessionID, TerminalID: created.TerminalID}
	out := bash.Result{ExitCode: -1}
	// kill terminates the client's process. On a background ctx on purpose:
	// a cancelled turn is exactly the case that must not leave it running.
	// A failed kill is reported rather than swallowed — the process then
	// goes on running in the client until its release reaps it (or does
	// not), which is otherwise invisible from this side of the wire.
	kill := func(why string) {
		if err := tc.Kill(context.Background(), acp.KillTerminalParams{SessionID: sessionID, TerminalID: created.TerminalID}); err != nil {
			fmt.Fprintf(os.Stderr, "acp: terminal/kill failed after %s (terminal %s): %v — the command may keep running in the client until release\n", why, created.TerminalID, err)
		}
	}
	wres, werr := tc.WaitForExit(ctx, ids, timeoutForWait(req))
	timedOut := false
	cancelled := false
	switch {
	case werr == nil:
		if wres.ExitCode != nil {
			out.ExitCode = *wres.ExitCode
		}
	case errors.Is(werr, acp.ErrCallTimeout) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		// The command outlived its deadline: kill it, and report the local
		// path's own shape (TIMED OUT + a non-zero code).
		timedOut = true
		kill("timeout")
	default:
		// Turn cancelled (Esc / client stop) or the channel died mid-flight.
		// Kill so the client's process does not outlive the turn.
		kill("cancel")
		// A dead TURN is the case the model and the client card must be able
		// to tell apart from a command that ran and failed (c_ypfwjz): the
		// header says CANCELLED and the ACP closing frame reports failed.
		// A dead CHANNEL with a live turn is a transport failure and stays
		// an ordinary exit=-1 — there was no user intent to name.
		cancelled = ctx.Err() != nil && !timedOut
	}
	out.TimedOut = timedOut
	out.Cancelled = cancelled

	// One output pull AFTER the exit settles — the model only needs the
	// final text, and the client already renders the live terminal itself
	// from its own table, so polling every 400ms would only spend
	// round-trips. (On a cancelled turn the turn ctx is dead; the pull is
	// cleanup-grade, hence background.)
	octx := ctx
	if octx.Err() != nil {
		octx = context.Background()
	}
	if ores, oerr := tc.Output(octx, acp.TerminalOutputParams{SessionID: sessionID, TerminalID: created.TerminalID}); oerr == nil {
		out.Output = ores.Output
		out.Truncated = ores.Truncated
		if ores.ExitStatus != nil && ores.ExitStatus.ExitCode != nil {
			out.ExitCode = *ores.ExitStatus.ExitCode
		}
	}
	return out, true
}

// terminalEnvPath reports the absolute path of the `env` binary when a
// process on goos can rebuild a scrubbed environment inside a client
// terminal — and "" when it cannot, which disarms the lane.
//
// The path is resolved here and handed to the client ABSOLUTE: the client
// resolves a bare name against ITS OWN PATH, and a differently-shaped one
// there would turn every delegated command into a spawn failure. Not from our
// PATH either: an `env` in the project's bin folder would wrap every command,
// those that run unasked included.
//
// Windows is refused outright rather than approximated. cmd.exe has no
// `env -i`; deleting by name (`set VAR=`) would need the client's variable
// list — which seek cannot see — spliced into cmd.exe's quoting rules, with
// the model's command on the same line. That is not equivalence, so the
// platform runs bash locally.
func terminalEnvPath(goos string) string {
	if goos == "windows" {
		return ""
	}
	const env = "/usr/bin/env"
	if _, err := os.Stat(env); err != nil {
		return ""
	}
	return env
}

// terminalArgv is the argv handed to terminal/create for command:
//
//	<envPath> -i -- KEY=VAL … /bin/sh -c <command>
//
// `-i` starts from an EMPTY environment, so whatever the client launched
// the terminal with — its own credentials included — never reaches the
// command; the entries that follow are exactly the local path's childEnv.
// `--` ends option parsing, so no environment entry can ever be read as a
// flag of `env`.
//
// It is an argv, not a command line: the client spawns it verbatim (args
// are non-empty — paseo only wraps a bare command string in a shell of its
// own), so neither the environment values nor the model's command pass
// through a quoting layer. The model's command rides the LAST element
// untouched, as it did before the wrapper existed.
func terminalArgv(command string, env []string) []string {
	argv := make([]string, 0, len(env)+6)
	argv = append(argv, "-i", "--")
	argv = append(argv, env...)
	return append(argv, "/bin/sh", "-c", command)
}

// delegableEnv reports whether env is an environment a client terminal can
// be made to reproduce exactly. nil means the caller did not state one (an
// unknown cannot be checked against the local path's); an entry that is not
// valid UTF-8 would be rewritten in transit by the JSON encoder (each
// invalid byte becomes U+FFFD), leaving the command with a different value
// than local execution hands it.
func delegableEnv(env []string) bool {
	if env == nil {
		return false
	}
	for _, e := range env {
		if !utf8.ValidString(e) {
			return false
		}
	}
	return true
}

// terminalIDFor is the lookup acpUpdate consults to attach the terminal
// content block to a bash tool_call_update. Zero value / nil receiver
// answers "" (no terminal), which is the everywhere-else behaviour.
func (t *acpTerminals) terminalIDFor(callID string) string {
	if t == nil || callID == "" {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.byCall[callID]
}

// releaseAfterUpdate is the ORDER-CRITICAL release: callers invoke it
// AFTER the tool_call_update that carries the terminal block has been
// written. The client resolves that block against its own terminal table,
// so a release any earlier blanks the card (Paseo's
// extractTerminalContent returns undefined for an unknown id).
//
// Release runs on a background ctx on purpose: a cancelled turn still
// owns the client's process, and leaking it would keep the client busy
// until the whole session ends.
func (t *acpTerminals) releaseAfterUpdate(callID string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	tid, ok := t.byCall[callID]
	delete(t.byCall, callID)
	tc := t.tc
	turn := t.turn
	t.mu.Unlock()
	if !ok || tc == nil || turn == nil {
		return
	}
	_ = tc.Release(context.Background(), acp.ReleaseTerminalParams{SessionID: turn.sessionID, TerminalID: tid})
}

// releaseAll releases any terminal whose tool call never produced its
// closing update (a cancelled turn, an agent-level error between
// ToolExecStart and ToolExecEnd). Runs at the end of Prompt, i.e. after
// every update frame of the turn has been written.
func (t *acpTerminals) releaseAll() {
	if t == nil {
		return
	}
	for {
		t.mu.Lock()
		var callID, tid string
		for c, id := range t.byCall {
			callID, tid = c, id
			break
		}
		tc, turn := t.tc, t.turn
		if callID == "" {
			t.mu.Unlock()
			return
		}
		delete(t.byCall, callID)
		t.mu.Unlock()
		if tc == nil || turn == nil {
			return
		}
		_ = tc.Release(context.Background(), acp.ReleaseTerminalParams{SessionID: turn.sessionID, TerminalID: tid})
	}
}

// timeoutForWait is a small helper kept for readability at the call site:
// the wait budget is the command's own clamped timeout (bash already
// clamps it to [100ms, 10m]). Never less than one second so a
// pathological 100ms request does not race the client's own spawn.
func timeoutForWait(req bash.RunnerRequest) time.Duration {
	if req.Timeout < time.Second {
		return time.Second
	}
	return req.Timeout
}
