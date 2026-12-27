package deepseek

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/whyiyhw/seek/pkg/retry"
)

// Retry for transient failures (5xx, 429, transport). The ladder lives in
// pkg/retry since pkg/deepseek cannot import pkg/llm. Non-streaming calls
// retry once: re-sending large payloads is expensive.

func retryCall[T any](ctx context.Context, op func() (T, error)) (T, error) {
	return retryCallWith(ctx, retry.New(retry.Single), op)
}

// The open and read phases of a stream share one ladder, so N attempts means N
// POSTs. ctx cancellation returns unannotated.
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

// Off unless SEEK_LLM_TRACE is set: output must otherwise stay byte-for-byte
// unchanged.
func traceRetry(phase string, attempt int, lastErr error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SEEK_LLM_TRACE"))) {
	case "1", "true", "yes", "on":
		fmt.Fprintf(os.Stderr, "[llm-trace] retry #%d (%s): %v\n", attempt-1, phase, lastErr)
	}
}

func isRetryable(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode/100 == 5 || apiErr.StatusCode == 429
	}
	return true
}
