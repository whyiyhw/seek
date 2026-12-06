package bash

// Runner-seam tests (card c_jvz5cu ②): WithRunner delegates ONLY a
// foreground execution, the guards above it still run, and the result
// string is byte-identical to the local path (modulo the elapsed clock).
// The ACP lane's real implementation is tested end to end in
// cmd/seek/acp_terminal_test.go; these pin the seam itself.

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/whyiyhw/seek/internal/childenv"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/sandbox"
	"github.com/whyiyhw/seek/internal/tools"
)

var elapsedRE = regexp.MustCompile(`elapsed=[^,)]+`)

func stripElapsed(s string) string { return elapsedRE.ReplaceAllString(s, "elapsed=<time>") }

// TestBash_RunnerResultIsByteIdenticalToLocal: a runner reporting exactly
// what the local shell would have reported yields the same string, so the
// model cannot tell whether the command ran locally or in a client
// terminal (the ACP lane's whole premise).
func TestBash_RunnerResultIsByteIdenticalToLocal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv asserted")
	}
	tool := yolo(t)
	args := Args{Command: "echo runner-identity"}

	localOut, err := run(t, tool, args)
	if err != nil {
		t.Fatal(err)
	}

	withRunner := tool.WithRunner(func(ctx context.Context, req RunnerRequest) (Result, bool) {
		return Result{Output: "runner-identity\n", ExitCode: 0}, true
	})
	runnerOut, err := run(t, withRunner, args)
	if err != nil {
		t.Fatal(err)
	}

	if stripElapsed(localOut) != stripElapsed(runnerOut) {
		t.Fatalf("runner result differs from local:\n got: %q\nwant: %q", runnerOut, localOut)
	}
}

// TestBash_RunnerDeclineFallsBackLocal: ok=false must send the command
// down the local path unchanged (the circuit-breaker shape).
func TestBash_RunnerDeclineFallsBackLocal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv asserted")
	}
	var calls atomic.Int32
	tool := yolo(t).WithRunner(func(ctx context.Context, req RunnerRequest) (Result, bool) {
		calls.Add(1)
		return Result{}, false
	})
	out, err := run(t, tool, Args{Command: "echo decline-local"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "decline-local") || !strings.Contains(out, "(exit=0") {
		t.Fatalf("declined runner must still produce the local result, got %q", out)
	}
	if calls.Load() != 1 {
		t.Fatalf("runner calls = %d, want 1", calls.Load())
	}
}

// TestBash_RunnerNeverSeesGuardedOrBackgroundCommands: the deny guard,
// the permission gate and the background branch all run HERE, so a
// runner can never be used to launder a refused command or a detached job.
func TestBash_RunnerNeverSeesGuardedOrBackgroundCommands(t *testing.T) {
	var calls atomic.Int32
	record := func(ctx context.Context, req RunnerRequest) (Result, bool) {
		calls.Add(1)
		return Result{}, false
	}

	// Deny guard refuses before the runner is consulted.
	denied := yolo(t).WithDeny(func(command string) (bool, string) {
		return strings.Contains(command, "rm -rf"), "no destructive commands here"
	}).WithRunner(record)
	out, err := run(t, denied, Args{Command: "rm -rf /tmp/x"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "[bash: blocked — ") {
		t.Fatalf("deny result = %q", out)
	}
	if calls.Load() != 0 {
		t.Fatalf("runner consulted for a denied command (%d calls)", calls.Load())
	}

	// Permission refusal (PrefDeny) likewise.
	p, _ := permission.New(t.TempDir(), permission.PrefDeny)
	_, err = run(t, New(p).WithRunner(record), Args{Command: "echo hi"})
	if !errors.Is(err, permission.ErrDenied) {
		t.Fatalf("err = %v, want ErrDenied", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("runner consulted for a permission-denied command (%d calls)", calls.Load())
	}

	// Background jobs are never delegated either.
	bg := yolo(t).WithRunner(record)
	_, err = run(t, bg, Args{Command: "sleep 0", RunInBackground: true})
	// The manager is unwired in this fixture: the call must fail at
	// runBackground, never reach the runner.
	if err == nil || !strings.Contains(err.Error(), "background execution is unavailable") {
		t.Fatalf("background error = %v, want the unavailable-manager message", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("runner consulted for a background launch (%d calls)", calls.Load())
	}
}

// TestBash_RunnerRequestCarriesCallID: the call id rides the ctx (set by
// pkg/agent's dispatchTool) into RunnerRequest, which is how the ACP lane
// keys its terminal table.
func TestBash_RunnerRequestCarriesCallID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv asserted")
	}
	var seen RunnerRequest
	tool := yolo(t).WithRunner(func(ctx context.Context, req RunnerRequest) (Result, bool) {
		seen = req
		return Result{Output: "ok\n", ExitCode: 0}, true
	})
	ctx := tools.WithCallID(context.Background(), "call-42")
	raw, _ := json.Marshal(Args{Command: "echo ok"})
	if _, err := tool.Execute(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if seen.CallID != "call-42" {
		t.Fatalf("RunnerRequest.CallID = %q, want call-42", seen.CallID)
	}
	if seen.Command != "echo ok" || seen.Timeout == 0 || seen.Cwd == "" {
		t.Fatalf("RunnerRequest = %+v, want command/timeout/cwd populated", seen)
	}
}

// TestBash_RunnerTimeoutAnnotation: a runner-reported timeout must say so
// in the header exactly like the local path does.
func TestBash_RunnerTimeoutAnnotation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX argv asserted")
	}
	tool := yolo(t).WithRunner(func(ctx context.Context, req RunnerRequest) (Result, bool) {
		return Result{Output: "partial\n", ExitCode: -1, TimedOut: true}, true
	})
	out, err := run(t, tool, Args{Command: "echo slow"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "TIMED OUT") {
		t.Fatalf("timed-out runner result lacks the annotation: %q", out)
	}
	if !strings.Contains(out, "exit=-1") {
		t.Fatalf("timed-out runner result lacks the exit code: %q", out)
	}
}

// TestBash_RunnerRequestCarriesTheScrubbedEnvironment (c_jvz5cu rework,
// R1): the seam hands the runner the SAME environment the local path would
// exec with — credential-scrubbed, passthrough applied. That is the whole
// contract of the seam: a runner executes somewhere seek does not own the
// process table (a client that spawns from its own environment), so the
// one thing it must reproduce is this list. OS-agnostic on purpose — the
// runner here is canned.
func TestBash_RunnerRequestCarriesTheScrubbedEnvironment(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "sk-do-not-reach-the-runner")
	t.Setenv("SEEK_HOME", "/tmp/seek-home-withheld-from-children")
	t.Setenv("GH_TOKEN", "ghp_passthrough_visible")
	var seen RunnerRequest
	tool := yolo(t).WithEnvPassthrough([]string{"GH_TOKEN"}).WithRunner(func(ctx context.Context, req RunnerRequest) (Result, bool) {
		seen = req
		return Result{Output: "ok\n", ExitCode: 0}, true
	})
	if _, err := run(t, tool, Args{Command: "echo ok"}); err != nil {
		t.Fatal(err)
	}
	if want := childenv.Sanitized("GH_TOKEN"); !reflect.DeepEqual(seen.Env, want) {
		t.Fatalf("RunnerRequest.Env is not the local path's childEnv\n want: %q\n  got: %q", want, seen.Env)
	}
	joined := strings.Join(seen.Env, "\n")
	if !strings.Contains(joined, "GH_TOKEN=ghp_passthrough_visible") {
		t.Fatal("RunnerRequest.Env dropped the passthrough variable the local path keeps")
	}
	for _, leak := range []string{"sk-do-not-reach-the-runner", "SEEK_HOME="} {
		if strings.Contains(joined, leak) {
			t.Fatalf("RunnerRequest.Env carries %q — a runner would hand it to a model-chosen command", leak)
		}
	}
}

// TestBash_SandboxedToolNeverDelegates: the OS jail wraps the LOCAL argv,
// and a client terminal is not a process seek can jail. A tool with both
// a sandbox and a runner runs locally — delegating would execute an
// unjailed copy of a command the lane asked to confine.
func TestBash_SandboxedToolNeverDelegates(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no seatbelt/landlock jail to assert")
	}
	if !sandbox.Available() {
		t.Skip("OS sandbox unavailable on this host")
	}
	var calls atomic.Int32
	tool := yolo(t).
		WithSandbox(sandbox.Options{WritableDirs: []string{t.TempDir()}}).
		WithRunner(func(ctx context.Context, req RunnerRequest) (Result, bool) {
			calls.Add(1)
			return Result{Output: "delegated\n", ExitCode: 0}, true
		})
	out, err := run(t, tool, Args{Command: "echo sandboxed-local"})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatalf("a sandboxed tool delegated %d command(s) outside its jail", calls.Load())
	}
	if !strings.Contains(out, "(exit=0") || !strings.Contains(out, "sandboxed-local") {
		t.Fatalf("the sandboxed local run must have produced the result, got %q", out)
	}
}
