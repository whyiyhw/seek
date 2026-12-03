package deepseek

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/whyiyhw/seek/pkg/retry"
)

// Retry policy for transient DeepSeek failures (HTTP 5xx, 429, and
// transport errors like connection resets). The ladder itself lives in
// pkg/retry so this lane and every second-tier lane answer "is another
// attempt worth it, and how long do we wait" from ONE authority instead of
// two hand-copied constant blocks. pkg/deepseek cannot import pkg/llm
// (CI layer-lint) — which is exactly why the shared rule lives in a
// package neither lane owns.
//
// Non-streaming calls keep their original ONE retry (retry.Single): Chat,
// Search, ASR, TTS and file upload re-send whole payloads — a 50MB upload,
// an audio file — so the five-rung ladder would multiply a big bill for a
// blip. Streaming uses the full ladder (retry.Default, see stream.go): a
// dropped SSE body produced no visible output, and the only payload cost
// is the discarded half-generation.

// retryCall runs op under the non-streaming budget (retry.Single).
func retryCall[T any](ctx context.Context, op func() (T, error)) (T, error) {
	return retryCallWith(ctx, retry.New(retry.Single), op)
}

// retryCallWith runs op until it succeeds, drawing every attempt from l.
// Sharing one ladder between a streaming request's OPEN phase and its
// READ phase is what makes "N attempts" mean N POSTs on the wire — before
// the ladder existed each phase had its own one-retry budget and the real
// ceiling was attempts², which the "after N attempts" annotation then
// under-reported.
//
// On exhaustion the returned error is annotated with the number of
// attempts made ("… (after N attempts)") so callers can tell a one-shot
// upstream blip from an endpoint that stayed down across every attempt.
// ctx cancellation aborts immediately and unannotated (the caller already
// knows why it stopped).
func retryCallWith[T any](ctx context.Context, l *retry.Ladder, op func() (T, error)) (T, error) {
	var zero T
	var lastErr error
	for {
		if lastErr != nil {
			class := retry.ClassOf(lastErr)
			if !l.CanRetry(class, 0) {
				break // budget spent
			}
			if !l.Wait(ctx, class, 0) {
				// ctx fired while waiting; the caller already knows why
				// it stopped, so report it unannotated.
				return zero, ctx.Err()
			}
			// Trace only retries that actually happen (see openai's openStream).
			traceRetry("deepseek", l.Attempts()+1, lastErr)
		}
		l.Start()
		v, err := op()
		if err == nil {
			return v, nil
		}
		lastErr = err
		if ctx.Err() != nil || !isRetryable(err) {
			return zero, err
		}
	}
	if l.Attempts() > 1 {
		return zero, fmt.Errorf("%w (after %d attempts)", lastErr, l.Attempts())
	}
	return zero, lastErr
}

// traceRetry logs one line to stderr when SEEK_LLM_TRACE is set — the
// same opt-in the second-tier lanes use, so "which lane retried, how many
// times, and why" is answerable from one switch. Off by default: the wire
// (TUI, print mode, ACP) must stay byte-for-byte as it was.
func traceRetry(phase string, attempt int, lastErr error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SEEK_LLM_TRACE"))) {
	case "1", "true", "yes", "on":
		fmt.Fprintf(os.Stderr, "[llm-trace] retry #%d (%s): %v\n", attempt-1, phase, lastErr)
	}
}

// isRetryable classifies a failure as transient. API errors are retryable
// only for 5xx / 429 (quota is worth one retry; other 4xx are
// configuration problems that retrying can't fix). Anything else — EOF,
// connection reset, read failures, decode failures — is transport-level
// and retried. Decode failures retry harmlessly: the second attempt
// fails identically, just annotated.
func isRetryable(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode/100 == 5 || apiErr.StatusCode == 429
	}
	return true
}
