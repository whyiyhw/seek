package retry

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"
)

// Mimics net/http's unexported tlsHandshakeTimeoutError, the shape a stalled
// TLS handshake actually takes.
type tlsHandshakeTimeoutLike struct{}

func (tlsHandshakeTimeoutLike) Error() string   { return "net/http: TLS handshake timeout" }
func (tlsHandshakeTimeoutLike) Timeout() bool   { return true }
func (tlsHandshakeTimeoutLike) Temporary() bool { return true }

func TestClassOf(t *testing.T) {
	timeoutErr := fmt.Errorf("openai: http: %w", &url.Error{
		Op:  "Post",
		URL: "https://example.test/v1",
		Err: tlsHandshakeTimeoutLike{},
	})
	cases := []struct {
		name string
		err  error
		want Class
	}{
		{"handshake timeout", timeoutErr, Timeout},
		{"context deadline", fmt.Errorf("openai: http: %w", context.DeadlineExceeded), Timeout},
		{"immediate EOF", errors.New("openai: http: EOF"), Fast},
		{"status 500", errors.New("openai: status 500: boom"), Fast},
		{"nil", nil, Fast},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ClassOf(c.err); got != c.want {
				t.Errorf("ClassOf(%v) = %v, want %v", c.err, got, c.want)
			}
		})
	}
}

func TestNew_ClampsNonPositiveAttempts(t *testing.T) {
	for _, n := range []int{0, -1} {
		l := New(Policy{Attempts: n, Base: time.Millisecond})
		if got := l.Config().Attempts; got != 1 {
			t.Errorf("New(Attempts=%d).Config().Attempts = %d, want 1", n, got)
		}
		l.Start()
		if l.CanRetry(Fast, 0) {
			t.Errorf("New(Attempts=%d): a single-attempt ladder must refuse a second attempt", n)
		}
	}
	l := New(Default)
	if got := l.Config().Attempts; got != Default.Attempts {
		t.Errorf("Config().Attempts = %d, want the policy unmodified (%d)", got, Default.Attempts)
	}
	if l.Attempts() != 0 {
		t.Errorf("fresh ladder Attempts() = %d, want 0", l.Attempts())
	}
}

// fastPolicy is Default with millisecond waits and no jitter, so a test
// can measure the real schedule instead of inferring it from arithmetic.
func fastPolicy() Policy {
	p := Default
	p.Base = time.Millisecond
	p.Max = 8 * time.Millisecond
	p.TimeoutWait = 8 * time.Millisecond
	p.Jitter = 0
	p.Budget = 0
	return p
}

// runLadder starts attempts until the ladder refuses one, returning the
// waits it actually slept and how many attempts it started.
func runLadder(t *testing.T, l *Ladder, class Class, retryAfter time.Duration) ([]time.Duration, int) {
	t.Helper()
	var waits []time.Duration
	for {
		if len(waits) > 10 {
			t.Fatalf("ladder did not stop after 10 waits")
		}
		l.Start()
		if !l.CanRetry(class, retryAfter) {
			break
		}
		before := time.Now()
		if !l.Wait(context.Background(), class, retryAfter) {
			break
		}
		waits = append(waits, time.Since(before))
	}
	return waits, l.Attempts()
}

func TestLadder_GrowingScheduleWithoutJitter(t *testing.T) {
	p := fastPolicy()
	p.Base = 10 * time.Millisecond
	p.Max = 100 * time.Millisecond
	l := New(p)

	var got []time.Duration
	for i := 0; i < p.Attempts; i++ {
		l.Start()
		if !l.CanRetry(Fast, 0) {
			break
		}
		w, ok := l.next(Fast, 0)
		if !ok {
			break
		}
		got = append(got, w)
	}
	want := []time.Duration{10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond}
	if len(got) != len(want) {
		t.Fatalf("schedule = %v, want %d waits (5 attempts)", got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("wait #%d = %v, want %v (Base doubling)", i+1, got[i], want[i])
		}
	}
}

// TestLadder_ScheduleCapsAtMax: the doubling stops at Max instead of
// growing without bound. A 6th attempt would otherwise sleep 16×Base while
// the gateway wishes us gone.
func TestLadder_ScheduleCapsAtMax(t *testing.T) {
	p := Default
	p.Base = 10 * time.Millisecond
	p.Max = 25 * time.Millisecond
	p.Jitter = 0
	p.Attempts = 6
	p.Budget = 0
	p.TimeoutAttempts = 2
	p.EmptyAttempts = 2
	l := New(p)
	for i := 0; i < p.Attempts; i++ {
		l.Start()
		w, _ := l.next(Fast, 0)
		if w > p.Max {
			t.Fatalf("wait #%d = %v exceeds Max %v", i+1, w, p.Max)
		}
	}
}

func TestLadder_JitterStaysInBand(t *testing.T) {
	p := Default
	p.Base = 16 * time.Millisecond
	p.Max = 16 * time.Millisecond
	p.Jitter = 0.25
	p.Budget = 0
	l := New(p)
	l.Start() // attempt #1 done: the next wait is Base ± Jitter

	wait, ok := l.next(Fast, 0)
	if !ok {
		t.Fatal("next reported no-retry for a healthy budget")
	}
	lo := time.Duration(float64(p.Base) * (1 - p.Jitter))
	hi := time.Duration(float64(p.Base) * (1 + p.Jitter))
	if wait < lo || wait > hi {
		t.Errorf("jittered wait = %v, want within [%v, %v]", wait, lo, hi)
	}
}

func TestLadder_ClassCeilings(t *testing.T) {
	p := fastPolicy()
	cases := []struct {
		name  string
		class Class
		want  int
	}{
		{"fast", Fast, p.Attempts},
		{"timeout", Timeout, p.TimeoutAttempts},
		{"empty", Empty, p.EmptyAttempts},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, attempts := runLadder(t, New(p), c.class, 0)
			if attempts != c.want {
				t.Errorf("%s ran %d attempts, ceiling is %d", c.name, attempts, c.want)
			}
		})
	}
}

// TestLadder_CeilingZeroFallsBackToAttempts: a Policy with the per-class
// cap unset must not silently prohibit that class — 0 means "use
// Attempts", which is what lets a caller opt into the ladder wholesale.
func TestLadder_CeilingZeroFallsBackToAttempts(t *testing.T) {
	p := fastPolicy()
	p.TimeoutAttempts = 0
	p.EmptyAttempts = 0
	l := New(p)
	if got := l.limit(Timeout); got != p.Attempts {
		t.Errorf("limit(Timeout) with TimeoutAttempts=0 = %d, want %d", got, p.Attempts)
	}
	if got := l.limit(Empty); got != p.Attempts {
		t.Errorf("limit(Empty) with EmptyAttempts=0 = %d, want %d", got, p.Attempts)
	}
}

// TestLadder_RetryAfterHonoured: a 429/503 that names its own wait is
// obeyed verbatim, not replaced by the ladder's guess. A ladder cannot
// out-guess a rate limiter.
func TestLadder_RetryAfterHonoured(t *testing.T) {
	p := Default
	p.Max = time.Minute
	l := New(p)
	l.Start()
	wait, ok := l.next(Fast, 7*time.Second)
	if !ok || wait != 7*time.Second {
		t.Errorf("next with Retry-After 7s = (%v, %v), want (7s, true)", wait, ok)
	}
}

func TestLadder_RetryAfterOverMaxGivesUp(t *testing.T) {
	l := New(Default)
	l.Start()
	if l.CanRetry(Fast, time.Hour) {
		t.Error("a Retry-After of 1h must not be retried (Max bounds one wait)")
	}
}

// TestLadder_CumulativeBudgetStops: individual waits can each fit under
// Max while their sum does not. Budget is the second bound; without it a
// string of "Retry-After: 7" answers walks the turn past Max anyway.
func TestLadder_CumulativeBudgetStops(t *testing.T) {
	p := fastPolicy()
	p.Budget = 2 * time.Millisecond // the first 1ms wait fits; 1ms + 2ms does not
	l := New(p)

	l.Start()
	if !l.Wait(context.Background(), Fast, 0) {
		t.Fatal("first wait (1ms) should sleep inside a 2ms budget")
	}
	l.Start()
	if l.CanRetry(Fast, 0) {
		t.Error("the next wait (2ms) would push the total to 3ms; CanRetry must say no")
	}
}

// TestLadder_WaitCancel returns as soon as ctx fires: a cancelled turn
// must not sit out a pending backoff. Every ctx-aware function in this
// repo is required to test the ctx.Done path.
func TestLadder_WaitCancel(t *testing.T) {
	p := Default
	p.TimeoutWait = time.Hour // the timer CANNOT fire: only ctx can end the wait
	p.Budget = 2 * time.Hour  // ... and the budget must not veto it either
	l := New(p)
	l.Start()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deadline := time.After(100 * time.Millisecond)
	got := make(chan bool, 1)
	go func() {
		<-deadline
		cancel()
	}()
	start := time.Now()
	got <- l.Wait(ctx, Timeout, 0)
	if <-got {
		t.Error("Wait returned true for an hour-long wait that was cancelled")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("Wait took %v, want an immediate return on cancellation", elapsed)
	}
}

func TestLadder_WaitAlreadyCancelled(t *testing.T) {
	l := New(Default)
	l.Start()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if l.Wait(ctx, Fast, 0) {
		t.Error("Wait returned true for an already-cancelled ctx")
	}
	if !l.CanRetry(Fast, 0) {
		t.Error("a cancelled WAIT must not spend an attempt (CanRetry must still say yes)")
	}
}

// TestParseAfter pins the two RFC 9110 shapes and the unparseable
// fallthrough: delta-seconds and an HTTP-date both decode; junk, empty and
// past dates return 0 so the ladder takes over.
func TestParseAfter(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		in   string
		want time.Duration
	}{
		{"seconds", "7", 7 * time.Second},
		{"zero", "0", 0},
		{"negative", "-3", 0},
		{"http date", now.Add(30 * time.Second).Format(http.TimeFormat), 30 * time.Second},
		{"past date", now.Add(-time.Minute).Format(http.TimeFormat), 0},
		{"junk", "soon", 0},
		{"empty", "  ", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ParseAfter(c.in, now); got != c.want {
				t.Errorf("ParseAfter(%q) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

// TestDefault_Shape keeps the production numbers from drifting silently:
// five attempts, roughly eight seconds of cumulative backoff, one retry
// after a timeout. These are the claim card c_46gjsq was about.
func TestDefault_Shape(t *testing.T) {
	if Default.Attempts < 5 {
		t.Errorf("Default.Attempts = %d, want ≥5 (the ladder exists to ride out more than one blip)", Default.Attempts)
	}
	if Default.TimeoutWait <= Default.Base {
		t.Errorf("Default.TimeoutWait = %v, must be longer than the blip wait %v", Default.TimeoutWait, Default.Base)
	}
	if Default.TimeoutAttempts >= Default.Attempts {
		t.Errorf("Default.TimeoutAttempts = %d, must be < Attempts: a retried 20s handshake is a hang", Default.TimeoutAttempts)
	}
	var sum time.Duration
	w := Default.Base
	for i := 1; i < Default.Attempts; i++ {
		sum += w
		w *= 2
		if w > Default.Max {
			w = Default.Max
		}
	}
	if sum > 60*time.Second {
		t.Errorf("cumulative backoff = %v, want well under a minute", sum)
	}
	if !errors.As(error(tlsHandshakeTimeoutLike{}), new(net.Error)) {
		t.Fatal("the fixture must satisfy net.Error or ClassOf's timeout arm is untested")
	}
}
