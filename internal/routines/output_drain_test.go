package routines

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestTick_OutputSurvivesFastExit: the run summary is the child's stdout
// even when the child exits immediately. The old StdoutPipe code called
// cmd.Wait before the reader drained, and Wait closes the read end at
// exit — macOS CI saw the body fall back to "completed in …". Repeated
// because the loss was a race; with os/exec owning the copy it is gone.
func TestTick_OutputSurvivesFastExit(t *testing.T) {
	skipIfWindows(t)
	for i := range 30 {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			f := newTickFixture(t)
			f.createDueJob(t, "fast", "irrelevant")
			rec := &speakerRecorder{}
			opts := f.opts(shellStub(t, "printf 'fast output'; exit 0"))
			opts.Speaker = rec.dispatch
			if _, err := Tick(context.Background(), f.store, opts); err != nil {
				t.Fatal(err)
			}
			calls := rec.snapshot()
			if len(calls) != 1 || calls[0].body != "fast output" {
				t.Fatalf("speaker calls = %+v, want one with body %q", calls, "fast output")
			}
		})
	}
}

// TestTick_GrandchildHoldingPipeStillCompletes: a backgrounded grandchild
// inherits stdout and keeps the pipe open after the run exits. Wait must
// not hang on it (outputDrainDelay bounds the drain), and the run is
// still "completed" with its output — exec.ErrWaitDelay is not a failure.
func TestTick_GrandchildHoldingPipeStillCompletes(t *testing.T) {
	skipIfWindows(t)
	old := outputDrainDelay
	outputDrainDelay = 200 * time.Millisecond
	t.Cleanup(func() { outputDrainDelay = old })

	f := newTickFixture(t)
	f.createDueJob(t, "lingers", "irrelevant")
	rec := &speakerRecorder{}
	opts := f.opts(shellStub(t, "echo before; (sleep 5) & exit 0"))
	opts.Speaker = rec.dispatch

	start := time.Now()
	if _, err := Tick(context.Background(), f.store, opts); err != nil {
		t.Fatal(err)
	}
	if el := time.Since(start); el > 3*time.Second {
		t.Fatalf("Tick took %v — Wait hung on the grandchild's pipe", el)
	}
	calls := rec.snapshot()
	if len(calls) != 1 {
		t.Fatalf("speaker calls = %d, want 1", len(calls))
	}
	if calls[0].event != "cron.completed" || !strings.Contains(calls[0].body, "before") {
		t.Fatalf("call = %+v, want cron.completed with body containing %q", calls[0], "before")
	}
}
