package main

// Shared plumbing for this package's child-process harnesses
// (startAskLaneChild, startApprovalChild, startACPChild) plus the guard that
// pins the shape they must use.
//
// Why this file exists. Each harness streams a seek child's stdout and has to
// reap the process. The obvious pairing — cmd.StdoutPipe() plus go cmd.Wait() —
// is documented as incorrect ("it is incorrect to call Wait before all reads
// from the pipe have completed"): os/exec closes the parent's read end inside
// Wait, so whatever the scanner has not consumed by then is gone.
//
// That is not hypothetical on a loaded runner. `go test -race ./...` on
// macos-latest starts 130+ seek children at once; the 2026-12-11 flake (card
// c_ybvcj5) was exactly this — TestAskUserLane_PrintModeSaysRephrase/ask_user
// failed after 0.14s with "stdout closed before ask_user finished" while the
// child itself exited 0. The child printed both JSONL turns and left; the
// reader goroutine had not been scheduled yet; Wait closed the pipe read end;
// the reader then saw EOF (0 lines read), and the failure text reported stderr
// read BEFORE the reap, so the lines that explain the exit were missing too.
//
// The sound shape is cmd.Stdout = <our own io.Pipe writer>. Wait joins os/exec's
// copy goroutine, and that copy goroutine blocks on our pipe until a reader
// consumes it — so nothing can be discarded behind the reader's back. Closing
// OUR writer (after Wait returned) is what ends the reader.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	// childStreamEnv tells a re-exec of this test binary how many JSON lines to
	// write before exiting — the child half of the guard test, without seek's
	// startup cost. The process-level dispatch lives in TestMain
	// (tools_flag_test.go, which owns that entry point).
	childStreamEnv = "SEEK_TEST_CHILD_STREAM_LINES"
	// childStreamSignalEnv names a file the helper creates AFTER its last line
	// was written. It is how the guard knows the child is done producing,
	// independently of whether it has been reaped yet.
	childStreamSignalEnv = "SEEK_TEST_CHILD_STREAM_SIGNAL"
)

// childStreamHelper writes n JSON lines to stdout, drops the signal file, and
// returns.
func childStreamHelper() {
	n, _ := strconv.Atoi(os.Getenv(childStreamEnv))
	for i := 1; i <= n; i++ {
		fmt.Printf("{\"type\":\"line\",\"index\":%d}\n", i)
	}
	if path := os.Getenv(childStreamSignalEnv); path != "" {
		_ = os.WriteFile(path, []byte("written"), 0o644)
	}
}

// stdoutStream rewires cmd's stdout onto a pipe WE own, so the reader can be
// scheduled at any time — including after the child has exited — without
// losing a line. closeWriter must be called by the reaper AFTER Wait returns;
// abandonReader unblocks a reader that walked away early (t.Cleanup), so the
// copy goroutine — and therefore Wait — can still finish.
func stdoutStream(cmd *exec.Cmd) (reader *io.PipeReader, closeWriter, abandonReader func()) {
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	return pr, func() { _ = pw.Close() }, func() { _ = pr.CloseWithError(io.ErrClosedPipe) }
}

// lockedStderr is an exec stderr sink that is safe to snapshot while the child
// runs: os/exec pumps the writes on its own goroutine, so a plain
// strings.Builder read by the test would race it.
type lockedStderr struct {
	mu sync.Mutex
	b  strings.Builder
}

func (w *lockedStderr) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

// String snapshots what the child has written so far.
func (w *lockedStderr) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

// reapThenSnapshot is the diagnostic order the 2026-12-11 flake taught us: when
// a child's stdout closes while a test is still waiting for a line, REAP FIRST
// (bounded), then read stderr. Printing stderr before Wait truncated exactly
// the lines that explain the exit (c_ybvcj5).
//
// done carries a single reap result; it is put back so the harness's own
// cleanup still finds it. Read done only through here: a plain receive takes
// the result away, and the cleanup then waits out its whole limit (that cost
// this package 40 of its 90 seconds until 2026-12-27).
func reapThenSnapshot(done chan error, d time.Duration) (err error, reaped bool) {
	select {
	case err := <-done:
		done <- err
		return err, true
	case <-time.After(d):
		return nil, false
	}
}

// exitPhrase renders a reap result for a failure report: exit code 0, exit
// code N, a signal, or "pid still running".
func exitPhrase(err error, reaped bool, waited time.Duration) string {
	switch {
	case !reaped:
		return "pid still running after " + waited.String()
	case err == nil:
		return "exit code 0"
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if code := exitErr.ExitCode(); code >= 0 {
			return fmt.Sprintf("exit code %d", code)
		}
		return "terminated by " + exitErr.ProcessState.String()
	}
	return err.Error()
}

// TestHarnessStdoutStreamKeepsTheTail is the regression guard for the
// 2026-12-11 flake. It pins the invariant the fix buys: a reader that has not
// started yet must not be able to lose anything — the reap cannot complete
// behind its back, and every line is still there when it does start.
//
// The failure it catches is the old shape's: with cmd.StdoutPipe(),
// `go cmd.Wait()` reaps the child while the reader is idle, closes the read
// end, and the late reader sees "read |0: file already closed" and 0 lines —
// exactly what the CI job logged.
func TestHarnessStdoutStreamKeepsTheTail(t *testing.T) {
	// The child must be able to write every line while nobody reads, so
	// the whole stream has to fit in the OS pipe buffer: ~30 B a line ×
	// 100 ≈ 3 KB, under Windows' 4 KB anonymous-pipe default (200 lines
	// overflowed it and the child blocked before dropping the signal).
	const lines = 100
	sig := t.TempDir() + "/written"

	cmd := exec.Command(os.Args[0], "-stream-helper")
	cmd.Env = append(os.Environ(),
		childStreamEnv+"="+strconv.Itoa(lines),
		childStreamSignalEnv+"="+sig,
	)
	pr, closeWriter, abandonReader := stdoutStream(cmd)
	t.Cleanup(abandonReader)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		closeWriter() // after Wait: every byte is already in the pipe
		done <- err
	}()

	// The child has written everything and is on its way out; the reader
	// goroutine has still not been scheduled (the loaded-runner shape).
	waitForFile(t, sig, 30*time.Second)

	select {
	case <-done:
		t.Fatalf("the child was reaped while the reader was idle — that is the StdoutPipe shape that loses the tail (c_ybvcj5)")
	case <-time.After(time.Second):
		// Correct shape: the reap is parked on our pipe until somebody reads.
	}

	sc := bufio.NewScanner(pr)
	n := 0
	for sc.Scan() {
		n++
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan: %v after %d/%d lines", err, n, lines)
	}
	if err := <-done; err != nil {
		t.Fatalf("child exit: %v", err)
	}
	if n != lines {
		t.Fatalf("read %d/%d lines — the stdout stream lost lines", n, lines)
	}
}

// waitForFile blocks until path exists.
func waitForFile(t *testing.T, path string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never appeared within %s", path, within)
		}
		time.Sleep(2 * time.Millisecond)
	}
}
