package main

// c_wi7hzl acceptance, end to end through the REAL binary: the no-remote
// guard's posture is per-lane and configuration-driven.
//
// The four shapes (both directions the card demands):
//
//	① acp (SEEK_ACP_YOLO=1), no config      → push REACHES the shell
//	② acp (SEEK_ACP_YOLO=1), lanes.acp=true → refusal, named acp
//	③ autopilot, no config                  → refusal, named autopilot
//	                                          (pinned in autopilot_lane_e2e_test.go)
//	④ autopilot, lanes.autopilot=false      → push REACHES the shell
//	⑤ goal, a SUB-AGENT's push, no config   → refusal, named goal
//	⑥ goal, same, lanes.goal=false          → push REACHES the shell
//
// ①/④ are the proof the switch is consulted rather than a hardcoded
// table moved somewhere else: the command runs and git answers with its
// own error (there is no remote in these throwaway repos, so nothing
// leaves the machine — the assertion is "the guard did not fire", not
// "a push happened").
//
// Sandbox-only: httptest backend + temp SEEK_HOME/HOME, no keys, no
// network.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// remoteOpCommand is the guard-matching command the fake backend asks
// for. `--dry-run` keeps it doubly inert (no remote exists in these
// scratch repos anyway).
const remoteOpCommand = "git push --dry-run origin main"

// oneShotBashBackend answers the first request with ONE bash tool call
// carrying command, then "done" — the same shape approvalBackend uses,
// parameterised by the command so the guard's matching surface is what
// the test controls.
type oneShotBashBackend struct {
	srv     *httptest.Server
	command string
	mu      sync.Mutex
	n       int // requests seen; the first one asks for the bash call
}

func newOneShotBashBackend(t *testing.T, command string) *oneShotBashBackend {
	t.Helper()
	b := &oneShotBashBackend{command: command}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		b.mu.Lock()
		b.n++
		first := b.n == 1
		b.mu.Unlock()
		if first {
			args, _ := json.Marshal(map[string]string{"command": command})
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"bash","arguments":`+jsonString(string(args))+`}}]},"finish_reason":null}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{"content":"done."},"finish_reason":null}]}`+"\n\n")
		_, _ = io.WriteString(w, "data: "+`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":30,"completion_tokens":3}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(b.srv.Close)
	return b
}

// jsonString renders v as a JSON string literal for splicing into an SSE
// frame (the tool-args payload must survive the extra quoting layer).
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// writeGuardConfig writes <seekHome>/config.json with the remote_guard
// section under test. lanes nil = no lanes block at all (the shipped
// posture).
func writeGuardConfig(t *testing.T, seekHome string, lanes map[string]bool) {
	t.Helper()
	cfg := map[string]any{}
	if lanes != nil {
		cfg["remote_guard"] = map[string]any{"lanes": lanes}
	} else {
		cfg["remote_guard"] = map[string]any{}
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(seekHome, "config.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// ① shipped posture: the acp lane is unguarded, so the push command
// really runs (git's own "not a git repository" is the proof).
func TestRemoteGuardE2E_ACPDefaultAllows(t *testing.T) {
	workDir := t.TempDir()
	b := newOneShotBashBackend(t, remoteOpCommand)
	c := startACPChild(t, b.srv.URL, workDir, "SEEK_ACP_YOLO=1")
	sid := c.handshake(t, workDir)

	c.runOneTurn(t, sid, nil) // no permission handler: yolo must never ask
	c.awaitToolOutcome(t, "not a git repository")
	if reason := c.awaitTurnEnd(t); reason != "end_turn" {
		t.Fatalf("stopReason = %q, want end_turn", reason)
	}
}

// ② the opt-in half: lanes.acp=true restores the old strict behaviour on
// the acp lane, and the refusal still names its lane (c_ajza7r).
func TestRemoteGuardE2E_ACPConfigTurnsGuardOn(t *testing.T) {
	workDir := t.TempDir()
	writeGuardConfig(t, workDir, map[string]bool{"acp": true})
	b := newOneShotBashBackend(t, remoteOpCommand)
	c := startACPChild(t, b.srv.URL, workDir, "SEEK_ACP_YOLO=1")
	sid := c.handshake(t, workDir)

	c.runOneTurn(t, sid, nil)
	c.awaitToolOutcome(t, "no-remote guard on the acp lane")
	if reason := c.awaitTurnEnd(t); reason != "end_turn" {
		t.Fatalf("stopReason = %q, want end_turn (a refusal is a tool result, not a crash)", reason)
	}
}

// ④ the file really moves the unattended lane: lanes.autopilot=false and
// the worker's push reaches git. This is acceptance ③'s "prove the
// config is consulted, not a hardcoded switch renamed".
func TestRemoteGuardE2E_AutopilotConfigDisables(t *testing.T) {
	home := t.TempDir()
	writeGuardConfig(t, home, map[string]bool{"autopilot": false})
	repo := autopilotGitRepo(t)
	b := newAutopilotBackend(t, "git push --dry-run origin main")

	stdout, stderr, code := runAutopilotE2E(t, b.srv.URL, home, repo, "autopilot", "run", "prove the switch")
	if code != 0 {
		t.Fatalf("exit = %d, want 0\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	var sawGuard, sawExec bool
	for _, tr := range b.toolResults() {
		if strings.Contains(tr, "no-remote guard on the autopilot lane") {
			sawGuard = true
		}
		// git's own answer is the proof the command RAN (the scratch repo
		// has no remote at all, so nothing can leave the machine). Both
		// shapes are git's: a worktree without the remote configured, or a
		// repo with no push destination.
		if strings.Contains(tr, "does not appear to be a git repository") ||
			strings.Contains(tr, "No configured push destination") {
			sawExec = true
		}
	}
	if sawGuard {
		t.Fatalf("lanes.autopilot=false must unmount the guard, but the worker was refused\ntool results: %v", b.toolResults())
	}
	if !sawExec {
		t.Fatalf("worker's push never reached git — the guard silently ate it, or the command never ran\ntool results: %v", b.toolResults())
	}
}

// The env override is the one-launch channel (CI / drive sessions):
// SEEK_REMOTE_GUARD=autopilot=off must beat the compiled default with no
// config file in play at all.
func TestRemoteGuardE2E_EnvOverrideDisables(t *testing.T) {
	home := t.TempDir()
	repo := autopilotGitRepo(t)
	b := newAutopilotBackend(t, "git push --dry-run origin main")

	if _, err := os.Stat(filepath.Join(home, "config.json")); !os.IsNotExist(err) {
		t.Fatalf("precondition: no config file should exist, got %v", err)
	}
	// runAutopilotE2E owns its isolate env list, so this one drives the
	// binary directly with the same baseline plus the override.
	bin := buildSeekBin(t)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin,
		"--provider", "compatible",
		"--base-url", b.srv.URL+"/v1/chat/completions",
		"--provider-name", "E2E",
		"--model", "e2e-model",
		"--no-cron-tick",
		"--no-project-md",
		"autopilot", "run", "prove the env switch")
	cmd.Dir = repo
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"SEEK_HOME=" + home,
		"OPENAI_API_KEY=e2e-key",
		"SEEK_NO_WEBFETCH=1",
		"SEEK_NO_WEBSEARCH=1",
		"SEEK_AUTO_DISTILL=0",
		"SEEK_REMOTE_GUARD=autopilot=off",
		"GIT_AUTHOR_NAME=e2e", "GIT_AUTHOR_EMAIL=e2e@seek.test",
		"GIT_COMMITTER_NAME=e2e", "GIT_COMMITTER_EMAIL=e2e@seek.test",
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		t.Fatalf("autopilot run with SEEK_REMOTE_GUARD: %v\nstdout:\n%s\nstderr:\n%s", err, outBuf.String(), errBuf.String())
	}
	var sawExec bool
	for _, tr := range b.toolResults() {
		if strings.Contains(tr, "no-remote guard on the autopilot lane") {
			t.Fatalf("SEEK_REMOTE_GUARD=autopilot=off must unmount the guard\ntool results: %v", b.toolResults())
		}
		if strings.Contains(tr, "does not appear to be a git repository") ||
			strings.Contains(tr, "No configured push destination") {
			sawExec = true
		}
	}
	if !sawExec {
		t.Fatalf("worker's push never reached git under the env override\ntool results: %v", b.toolResults())
	}
}

// goalSubagentPush runs `seek goal run` with a main agent that delegates
// one task and a sub-agent that answers it with a push, and returns every
// tool result either of them saw.
func goalSubagentPush(t *testing.T, home string) []string {
	t.Helper()
	const task = "publish the branch"
	repo := autopilotGitRepo(t)
	b := newScriptedToolBackend(t, func(req reqEnvelope) (string, any) {
		child := false
		for _, m := range req.Messages {
			if m.Role == "tool" {
				return "", nil
			}
			child = child || m.Role == "user" && strings.Contains(m.Content, task)
		}
		if child {
			return "bash", map[string]string{"command": remoteOpCommand}
		}
		return "agent", map[string]string{"description": "delegate", "prompt": task}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	// The lane is detected from os.Args[1], so no flags may precede it.
	cmd := exec.CommandContext(ctx, buildSeekBin(t), "goal", "run", "the work is handed over")
	cmd.Dir = repo
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"SEEK_HOME=" + home,
		"DEEPSEEK_API_KEY=e2e-key", // the goal judge is DeepSeek-only
		"DEEPSEEK_BASE_URL=" + b.srv.URL,
		"SEEK_NO_WEBFETCH=1",
		"SEEK_NO_WEBSEARCH=1",
		"SEEK_AUTO_DISTILL=0",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("goal run: %v\n%s", err, out)
	}
	return b.toolResults()
}

// ⑤ the main agent's bash was guarded and its children's was not, so a
// goal could push simply by delegating.
func TestRemoteGuardE2E_GoalSubagentGuarded(t *testing.T) {
	results := strings.Join(goalSubagentPush(t, t.TempDir()), "\n")
	if !strings.Contains(results, "no-remote guard on the goal lane") {
		t.Fatalf("a goal sub-agent's push was not refused\ntool results: %s", results)
	}
}

// ⑥ one switch moves both halves of the lane.
func TestRemoteGuardE2E_GoalConfigDisablesSubagentGuard(t *testing.T) {
	home := t.TempDir()
	writeGuardConfig(t, home, map[string]bool{"goal": false})
	results := strings.Join(goalSubagentPush(t, home), "\n")
	if strings.Contains(results, "no-remote guard") {
		t.Fatalf("lanes.goal=false must unmount the sub-agent guard too\ntool results: %s", results)
	}
	if !strings.Contains(results, "does not appear to be a git repository") {
		t.Fatalf("the sub-agent's push never reached git\ntool results: %s", results)
	}
}
