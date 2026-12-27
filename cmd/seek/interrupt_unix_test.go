//go:build unix

package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// A script has only the exit code and the last JSON line to tell half an
// answer from a whole one.
func TestInterruptE2E_ExitCode(t *testing.T) {
	bin := buildSeekBin(t)
	sleeping := func(started func()) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			sse(w, `{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"bash","arguments":"{\"command\":\"sleep 30\"}"}}]}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`, `[DONE]`)
			time.AfterFunc(500*time.Millisecond, started)
		}
	}
	for _, tc := range []struct {
		name    string
		sig     syscall.Signal
		json    bool
		backend func(ready func()) http.HandlerFunc
	}{
		{"SIGINT while the answer streams, --json", syscall.SIGINT, true, halfAnswer},
		{"SIGTERM while a tool runs, --json", syscall.SIGTERM, true, sleeping},
		{"SIGTERM while the answer streams, plain", syscall.SIGTERM, false, halfAnswer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ready := make(chan struct{})
			var once sync.Once
			srv := httptest.NewServer(tc.backend(func() { once.Do(func() { close(ready) }) }))
			defer srv.Close()

			home := t.TempDir()
			args := []string{"-p", "hi", "--provider", "compatible", "--base-url", srv.URL + "/v1/chat/completions",
				"--provider-name", "E2E", "--model", "e2e-model", "--no-save", "--no-cron-tick", "--no-project-md", "--yolo"}
			if tc.json {
				args = append(args, "--json")
			}
			cmd := exec.Command(bin, args...)
			cmd.Dir = home
			cmd.Env = append(os.Environ(), "HOME="+home, "SEEK_HOME="+home, "OPENAI_COMPATIBLE_API_KEY=t", "COMPATIBLE_API_KEY=t")
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			t.Cleanup(func() { _ = cmd.Process.Kill() })

			select {
			case <-ready:
			case err := <-done:
				t.Fatalf("seek ended before the signal: %v\nstderr:\n%s", err, stderr.String())
			case <-time.After(30 * time.Second):
				t.Fatal("seek never reached the backend")
			}
			time.Sleep(100 * time.Millisecond) // let the client read what was sent
			_ = cmd.Process.Signal(tc.sig)
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("seek did not end after the signal")
			}

			if code := cmd.ProcessState.ExitCode(); code != 130 {
				t.Errorf("exit code = %d, want 130\nstderr:\n%s", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), errInterrupted.Error()) {
				t.Errorf("stderr does not say the run was interrupted:\n%s", stderr.String())
			}
			if tc.json {
				lines := jsonLinesOf(t, stdout.String())
				if last := lines[len(lines)-1]; last.Type != "agent_end" || last.FinishReason != "canceled" {
					t.Errorf("last line = %+v, want agent_end with finish_reason canceled", last)
				}
			}
		})
	}
}
