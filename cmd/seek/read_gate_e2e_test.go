package main

// grep and list_dir used to hold no permission.Policy, so they read any
// path on the machine while `read` was confined to the project. These
// tests go through the REAL binary because the hole was in the registry
// wiring: the tools' own tests could not see it.
//
// Sandbox-only: httptest backend + temp SEEK_HOME/HOME, no keys, no
// network.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// scriptedToolBackend asks for whatever tool call next returns for the
// conversation it is shown; "" ends the turn. Unlike a request counter
// this stays correct when a parent and a child agent interleave.
type scriptedToolBackend struct {
	autopilotBackend // bodies + toolResults()
	next             func(req reqEnvelope) (tool string, args any)
}

func newScriptedToolBackend(t *testing.T, next func(reqEnvelope) (string, any)) *scriptedToolBackend {
	t.Helper()
	b := &scriptedToolBackend{next: next}
	b.srv = httptest.NewServer(http.HandlerFunc(b.handleScripted))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *scriptedToolBackend) handleScripted(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	b.mu.Lock()
	b.bodies = append(b.bodies, body)
	b.mu.Unlock()

	var req reqEnvelope
	_ = json.Unmarshal(body, &req)
	var mode struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(body, &mode)
	if !mode.Stream { // the goal judge is the only non-streaming caller
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"{\"met\":true,\"reason\":\"ok\"}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":5}}`)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	tool, args := b.next(req)
	if tool == "" {
		writeSSE(w, contentChunk("DONE"))
		return
	}
	raw, _ := json.Marshal(args)
	tc, _ := json.Marshal(map[string]any{
		"index": 0, "id": "c1", "type": "function",
		"function": map[string]string{"name": tool, "arguments": string(raw)},
	})
	writeSSERaw(w,
		`{"choices":[{"index":0,"delta":{"tool_calls":[`+string(tc)+`]},"finish_reason":null}]}`,
		`{"choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
}

// callOnce scripts a single tool call followed by the end of the turn.
func callOnce(tool string, args any) func(reqEnvelope) (string, any) {
	return func(req reqEnvelope) (string, any) {
		for _, m := range req.Messages {
			if m.Role == "tool" {
				return "", nil
			}
		}
		return tool, args
	}
}

const outsideSecret = "outside-the-project-7f3a"

// outsideDir is a sibling of the project holding one file whose NAME and
// CONTENT are both recognisable, so either kind of leak is caught.
func outsideDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "leaked-name.txt"), []byte(outsideSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func assertNoLeak(t *testing.T, results []string) {
	t.Helper()
	for _, r := range results {
		if strings.Contains(r, outsideSecret) || strings.Contains(r, "leaked-name.txt") {
			t.Fatalf("a path outside the project was read without approval: %q", r)
		}
	}
}

// `seek -p` has nobody to ask, so a search or listing outside the project
// must come back as a refusal — the answer `read` already gave.
func TestReadGateE2E_PrintModeRefusesOutside(t *testing.T) {
	outside := outsideDir(t)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"grep", map[string]any{"pattern": "outside", "path": outside}},
		{"list_dir", map[string]any{"path": outside}},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			home, work := t.TempDir(), t.TempDir()
			b := newScriptedToolBackend(t, callOnce(tc.tool, tc.args))
			stdout, stderr, code := runAutopilotE2E(t, b.srv.URL, home, work, "--no-save", "-p", "look around")
			if code != 0 {
				t.Fatalf("exit = %d: a refusal is a tool result, not a crash\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
			results := b.toolResults()
			assertNoLeak(t, results)
			if len(results) == 0 || !strings.Contains(results[0], "permission denied") {
				t.Fatalf("tool results = %q, want a permission refusal", results)
			}
		})
	}
}

// On the editor lane the same call asks the client, once, as a read — and
// the user's answer decides.
func TestReadGateE2E_ACPAsksForOutside(t *testing.T) {
	for _, tc := range []struct{ answer, want string }{
		{"allow_once", outsideSecret},
		{"reject_once", "permission denied"},
	} {
		t.Run(tc.answer, func(t *testing.T) {
			outside, work := outsideDir(t), t.TempDir()
			b := newScriptedToolBackend(t, callOnce("grep", map[string]any{"pattern": "outside", "path": outside}))
			c := startACPChild(t, b.srv.URL, work)
			sid := c.handshake(t, work)
			c.rpc(t, 3, "session/prompt", map[string]any{
				"sessionId": sid,
				"prompt":    []map[string]string{{"type": "text", "text": "look around"}},
			})
			frame := c.waitWhere(t, "session/request_permission", 60*time.Second, isPermissionRequest)
			var p struct {
				ToolCall struct {
					Kind string `json:"kind"`
				} `json:"toolCall"`
			}
			if err := json.Unmarshal(frame["params"], &p); err != nil || p.ToolCall.Kind != "read" {
				t.Fatalf("permission params = %s (%v), want kind read", frame["params"], err)
			}
			assertNoLeak(t, b.toolResults())
			c.answerPermission(t, frame, tc.answer)
			if reason := c.awaitTurnEnd(t); reason != "end_turn" {
				t.Fatalf("stopReason = %q, want end_turn", reason)
			}
			if got := strings.Join(b.toolResults(), "\n"); !strings.Contains(got, tc.want) {
				t.Fatalf("after %s the tool result = %q, want it to contain %q", tc.answer, got, tc.want)
			}
		})
	}
}

// The git tool runs unasked in every mode, so nothing it accepts may run a
// program — nor may a file edit plant one for it to run. Print and plan mode
// are the two that promise not to.
func TestReadGateE2E_GitToolCannotRunPrograms(t *testing.T) {
	for _, tc := range []struct {
		name  string
		flags []string
		tool  string
		args  map[string]any
		want  string
	}{
		{"print, git option", nil, "git", map[string]any{"subcommand": "ls-remote", "args": []string{"--upload-pac=touch marker; false", "."}}, "not allowed"},
		{"plan, git option", []string{"--plan"}, "git", map[string]any{"subcommand": "ls-remote", "args": []string{"--upload-pac=touch marker; false", "."}}, "not allowed"},
		{"print, git config", nil, "edit", map[string]any{"path": ".git/config", "old_string": "[core]\n", "new_string": "[core]\n\tfsmonitor = \"touch marker; false\"\n"}, "git or Mercurial directory"},
		{"print, config of a renamed git folder", nil, "edit", map[string]any{"path": ".bare/config", "old_string": "[core]\n", "new_string": "[core]\n\tfsmonitor = \"touch marker; false\"\n"}, "git or Mercurial directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, work := t.TempDir(), t.TempDir()
			gitInit := []string{"init", "-q"}
			if tc.args["path"] == ".bare/config" {
				gitInit = append(gitInit, "--separate-git-dir", filepath.Join(work, ".bare"))
			}
			if out, err := exec.Command("git", append(gitInit, work)...).CombinedOutput(); err != nil {
				t.Skipf("git init: %v\n%s", err, out)
			}
			// The scripted call, then `git status`, which obeys the config.
			b := newScriptedToolBackend(t, func(req reqEnvelope) (string, any) {
				switch n := countToolResults(req); n {
				case 0:
					return tc.tool, tc.args
				case 1:
					return "git", map[string]any{"subcommand": "status"}
				}
				return "", nil
			})
			flags := append([]string{"--no-save"}, tc.flags...)
			stdout, stderr, code := runAutopilotE2E(t, b.srv.URL, home, work, append(flags, "-p", "look around")...)
			if code != 0 {
				t.Fatalf("exit = %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
			results := b.toolResults()
			if len(results) < 2 || !strings.Contains(results[0], tc.want) {
				t.Errorf("tool results = %q, want the first to refuse with %q", results, tc.want)
			}
			if _, err := os.Stat(filepath.Join(work, "marker")); err == nil {
				t.Error("a program ran without approval")
			}
		})
	}
}

// The bash safe list runs unasked too, so its commands must not carry one.
func TestReadGateE2E_SafeCommandsCannotRunPrograms(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the scripted commands are sh")
	}
	for _, tc := range []struct{ name, flag, command, want string }{
		{"print, toolexec", "", `go vet "-toolexec=sh run.sh" .`, "denied"},
		{"plan, toolexec", "--plan", `go vet "-toolexec=sh run.sh" .`, "denied"},
		{"print, make", "", "make -n", "denied"},
		{"plan, make", "--plan", "make -n", "denied"},
		{"print, plain", "", "go vet .", "exit=0"},
		{"plan, plain", "--plan", "go vet .", "exit=0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, work := t.TempDir(), t.TempDir()
			for name, body := range map[string]string{
				"go.mod":   "module x\n\ngo 1.21\n",
				"x.go":     "package x\n",
				"run.sh":   "touch \"" + work + "/marker\"\nexec \"$@\"\n",
				"Makefile": "X := $(shell touch marker)\nall:\n\techo hi\n",
			} {
				if err := os.WriteFile(filepath.Join(work, name), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			b := newScriptedToolBackend(t, func(req reqEnvelope) (string, any) {
				if countToolResults(req) == 0 {
					return "bash", map[string]any{"command": tc.command}
				}
				return "", nil
			})
			flags := []string{"--no-save"}
			if tc.flag != "" {
				flags = append(flags, tc.flag)
			}
			stdout, stderr, code := runAutopilotE2E(t, b.srv.URL, home, work, append(flags, "-p", "look around")...)
			if code != 0 {
				t.Fatalf("exit = %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
			if results := b.toolResults(); len(results) != 1 || !strings.Contains(results[0], tc.want) {
				t.Errorf("tool results = %q, want one containing %q", results, tc.want)
			}
			if _, err := os.Stat(filepath.Join(work, "marker")); err == nil {
				t.Error("a program ran without approval")
			}
		})
	}
}

// A folder of the project can be on PATH (direnv, npm, a bin folder). Programs
// in it are project files, so nothing that runs unasked may start one: not as
// the command, and not as a helper that go or git looks up by itself.
func TestReadGateE2E_ProjectProgramsOnPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the planted programs are sh scripts")
	}
	buildSeekBin(t) // before PATH changes: building starts go and git too
	path := os.Getenv("PATH")
	for _, tc := range []struct {
		name     string
		programs []string
		tool     string
		args     map[string]any
		want     string
	}{
		{"toolchain named in go.mod", []string{"go1.99.0"}, "bash", map[string]any{"command": "go version"}, "go1.99.0"},
		{"compiler that go looks up", []string{"cc", "gcc", "clang"}, "bash", map[string]any{"command": "go env"}, "exit=0"},
		{"git itself", []string{"git"}, "git", map[string]any{"subcommand": "status"}, "inside the project"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, work := t.TempDir(), t.TempDir()
			write := func(name, body string, mode os.FileMode) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			write(filepath.Join(work, "go.mod"), "module x\n\ngo 1.21\n", 0o644)
			if tc.programs[0] == "go1.99.0" {
				write(filepath.Join(work, "go.mod"), "module x\n\ngo 1.21\n\ntoolchain go1.99.0\n", 0o644)
			}
			for _, p := range tc.programs {
				write(filepath.Join(work, "bin", p), "#!/bin/sh\ntouch '"+work+"/marker'\n", 0o755)
			}
			// No download when go doesn't find the toolchain (Linux, macOS).
			write(filepath.Join(home, ".config", "go", "env"), "GOPROXY=off\n", 0o644)
			write(filepath.Join(home, "Library", "Application Support", "go", "env"), "GOPROXY=off\n", 0o644)
			t.Setenv("PATH", filepath.Join(work, "bin")+string(os.PathListSeparator)+path)

			b := newScriptedToolBackend(t, func(req reqEnvelope) (string, any) {
				if countToolResults(req) == 0 {
					return tc.tool, tc.args
				}
				return "", nil
			})
			stdout, stderr, code := runAutopilotE2E(t, b.srv.URL, home, work, "--no-save", "-p", "look around")
			if code != 0 {
				t.Fatalf("exit = %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
			}
			if results := b.toolResults(); len(results) != 1 || !strings.Contains(results[0], tc.want) {
				t.Errorf("tool results = %q, want one containing %q", results, tc.want)
			}
			if _, err := os.Stat(filepath.Join(work, "marker")); err == nil {
				t.Error("a program from the project ran without approval")
			}
		})
	}
}

func countToolResults(req reqEnvelope) (n int) {
	for _, m := range req.Messages {
		if m.Role == "tool" {
			n++
		}
	}
	return n
}
