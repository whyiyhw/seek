// Package retry is the one retry ladder seek's provider lanes share.
//
// Two packages own a wire client and both must answer the same question
// after a failed attempt: "is another one worth it, and how long do we
// wait?" — pkg/llm/provider/openai (every second-tier lane: OpenAI,
// OpenCode Go, GLM, OpenDesign Cloud, --provider=compatible) and
// pkg/deepseek (the first-tier lane). They may not share pkg/llm: CI's
// layer-lint forbids pkg/deepseek from importing it, so DeepSeek-specific
// optimisation is not lowered into a generic interface.
//
// A retry ladder is neither an llm abstraction nor a DeepSeek
// optimisation — it is transport policy, so it lives here instead of
// being hand-copied into each client. Hand-copying IS how the lanes
// drifted: one flat 500ms gap regardless of failure class, and a
// streaming re-open that granted itself a FRESH budget inside the caller's
// (so the real ceiling was attempts² on the wire, not attempts). This
// package is the single authority; it imports nothing but the stdlib.
package retry

import (
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Class is the failure class of one attempt. It selects the wait AND the
// attempt ceiling, because the classes cost wildly different wall clock:
// a fast failure is nearly free to re-issue, a timeout already spent a
// deadline-sized budget, and an empty completion costs a full prompt.
type Class int

const (
	// Fast: the attempt failed quickly — connection reset, EOF before a
	// status line, an SSE body that broke, a 5xx body. The canonical
	// class; it gets the whole ladder.
	Fast Class = iota
	// Timeout: the attempt consumed its deadline (a stalled TLS
	// handshake, a hung proxy CONNECT). Another attempt costs that same
	// deadline again, so this class gets one retry, not a ladder.
	Timeout
	// Empty: the upstream answered 200 and then said nothing (a clean
	// body with no delta). Worth one more try — many gateways hiccup
	// exactly once — but every further attempt re-bills the full prompt,
	// so the ceiling is 2, not the ladder length.
	Empty
)

// ClassOf classifies an attempt's failure. Anything that reports
// net.Error.Timeout() (which is what a TLS-handshake deadline, a hung
// CONNECT and a dead proxy surface as) or wraps
// context.DeadlineExceeded is Timeout; everything else is Fast. A nil
// error is Fast (callers pass the previous failure; nil only appears in
// tests).
func ClassOf(err error) Class {
	if err == nil {
		return Fast
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return Timeout
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return Timeout
	}
	return Fast
}

// Policy describes one request's retry budget.
type Policy struct {
	// Attempts is the TOTAL number of attempts allowed for one request,
	// first try included. 5 means four retries.
	Attempts int
	// Base is the wait after the first failed attempt; every later wait
	// doubles up to Max. 500ms → 1s → 2s → 4s.
	Base time.Duration
	// Max caps one computed wait, and is also the largest Retry-After the
	// client will honour: a gateway asking for longer than this is
	// genuinely rate-limiting, and holding a turn for a minute to learn
	// that is worse than surfacing it.
	Max time.Duration
	// Jitter shakes each computed wait by ±Jitter (0.25 = ±25%).
	// Subagents run in parallel against one gateway; identical schedules
	// would re-collide on every tick.
	Jitter float64
	// TimeoutWait is the wait after a Timeout-class attempt. Deliberately
	// neither jittered nor exponential: the attempt already spent a
	// deadline-sized budget (20s handshake), so this one wait has to be
	// honest about its length.
	TimeoutWait time.Duration
	// TimeoutAttempts caps attempts for the Timeout class (0 = Attempts).
	TimeoutAttempts int
	// EmptyAttempts caps attempts for the Empty class (0 = Attempts).
	EmptyAttempts int
	// Budget caps the CUMULATIVE sleep of one request (0 = no cap). It
	// bounds the pathological case where every response says
	// "Retry-After: 7" and each individual wait fits under Max.
	Budget time.Duration
}

// Default is the ladder every streaming lane uses. Its shape is a claim
// about the failure it is built for: "unexpected EOF" / "stream reset"
// from a gateway that is up but flaky. Two attempts and one flat 500ms
// (the previous policy) surfaced those as fatal — card c_46gjsq. Five
// attempts with 0.5/1/2/4s rides out a roughly eight-second hiccup and
// still gives up in about the time a human waits for a turn to start.
var Default = Policy{
	Attempts:        5,
	Base:            500 * time.Millisecond,
	Max:             8 * time.Second,
	Jitter:          0.25,
	TimeoutWait:     3 * time.Second,
	TimeoutAttempts: 2,
	EmptyAttempts:   2,
	Budget:          30 * time.Second,
}

// Single is the one-retry policy. Every non-streaming call (Chat, Search,
// ASR, TTS, file upload) has always had exactly one retry, and those
// re-send payloads a ladder should not multiply: a 50MB upload, a whole
// audio file. Same class-aware waits, one interval.
var Single = Policy{
	Attempts:        2,
	Base:            500 * time.Millisecond,
	Max:             8 * time.Second,
	Jitter:          0.25,
	TimeoutWait:     3 * time.Second,
	TimeoutAttempts: 2,
	EmptyAttempts:   1,
	Budget:          10 * time.Second,
}

// Ladder enforces one request's budget. It is deliberately not
// goroutine-safe: a ladder belongs to a single ChatStream / retryCall, and
// sharing one across a streaming request's open and read phases is the
// point — both draw from the same attempt pool.
type Ladder struct {
	p        Policy
	attempts int
	slept    time.Duration
}

// New starts a ladder for one request.
func New(p Policy) *Ladder {
	if p.Attempts < 1 {
		p.Attempts = 1
	}
	return &Ladder{p: p}
}

// Attempts reports how many attempts have STARTED, 1-based (0 before the
// first). It is what the "… (after N attempts)" annotation is built from.
func (l *Ladder) Attempts() int { return l.attempts }

// Config returns the policy the ladder was built from, so a caller (or a
// test pinning a lane's wiring) can read the ceilings it is enforcing.
func (l *Ladder) Config() Policy { return l.p }

// Start marks the beginning of an attempt and returns its 1-based
// ordinal. Callers pair it with Wait: Wait sleeps, Start counts.
func (l *Ladder) Start() int {
	l.attempts++
	return l.attempts
}

// CanRetry reports whether the class may have another attempt at all —
// the ceiling, the Retry-After ceiling and the cumulative budget, without
// sleeping. A streaming loop uses it to decide whether a re-open is even
// on the table before tearing the response down.
func (l *Ladder) CanRetry(class Class, retryAfter time.Duration) bool {
	if l.attempts >= l.limit(class) {
		return false
	}
	wait, ok := l.next(class, retryAfter)
	return ok && !(l.p.Budget > 0 && l.slept+wait > l.p.Budget)
}

// Wait sleeps before the next attempt and reports whether it may start.
// false means stop: the budget is spent, the upstream named a wait longer
// than one attempt may cost, or ctx fired (the caller tells those apart
// with ctx.Err()).
func (l *Ladder) Wait(ctx context.Context, class Class, retryAfter time.Duration) bool {
	if ctx.Err() != nil || !l.CanRetry(class, retryAfter) {
		return false
	}
	wait, _ := l.next(class, retryAfter)
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		l.slept += wait
		return true
	}
}

func (l *Ladder) limit(class Class) int {
	switch class {
	case Timeout:
		if l.p.TimeoutAttempts > 0 && l.p.TimeoutAttempts < l.p.Attempts {
			return l.p.TimeoutAttempts
		}
	case Empty:
		if l.p.EmptyAttempts > 0 && l.p.EmptyAttempts < l.p.Attempts {
			return l.p.EmptyAttempts
		}
	}
	return l.p.Attempts
}

// next computes the wait before the next attempt. !ok means "do not
// retry": the upstream named a wait that exceeds Max.
func (l *Ladder) next(class Class, retryAfter time.Duration) (time.Duration, bool) {
	if retryAfter > 0 {
		// The upstream named its own wait (429 / 503 Retry-After). Honour
		// it verbatim — a ladder cannot out-guess a rate limiter — but if
		// it exceeds what one wait may cost, stop: the honest answer is to
		// surface the limit, not to hold the turn for a minute.
		return retryAfter, retryAfter <= l.p.Max
	}
	if class == Timeout {
		return l.p.TimeoutWait, true
	}
	wait := l.p.Base
	for i := 1; i < l.attempts; i++ {
		if wait >= l.p.Max {
			break
		}
		wait *= 2
	}
	if wait > l.p.Max {
		wait = l.p.Max
	}
	return jitter(wait, l.p.Jitter), true
}

// jitter shakes d by ±frac. frac <= 0 disables it (tests pin schedules
// exactly that way).
func jitter(d time.Duration, frac float64) time.Duration {
	if frac <= 0 || d <= 0 {
		return d
	}
	spread := float64(d) * frac
	return time.Duration(float64(d) - spread + rand.Float64()*(2*spread))
}

// ParseAfter decodes a Retry-After header value (RFC 9110: delta-seconds
// or an HTTP-date) into a wait. 0 means "absent, unparseable, or already
// in the past" — the caller then falls back to the ladder.
func ParseAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}
