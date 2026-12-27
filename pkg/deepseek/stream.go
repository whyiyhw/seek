package deepseek

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/whyiyhw/seek/pkg/retry"
)

// Retry policy for transient DeepSeek stream failures lives in pkg/retry
// (one ladder shared with every second-tier lane) and is threaded through
// retry.go's retryCallWith — the same budget serves the non-streaming calls.

// StreamEventType discriminates the events emitted by ChatStream.
type StreamEventType string

const (
	// EventDelta carries an incremental token chunk in Delta.
	EventDelta StreamEventType = "delta"
	// EventReasoningDelta carries a CoT chunk from a V4 thinking-mode response.
	EventReasoningDelta StreamEventType = "reasoning_delta"
	// EventToolCallDelta carries a partial tool-call construction. Wired up
	// in a later milestone — included here so the event surface is stable.
	EventToolCallDelta StreamEventType = "tool_call_delta"
	// EventDone is the terminal event, carrying Usage (incl. cache stats)
	// and FinishReason.
	EventDone StreamEventType = "done"
)

type StreamEvent struct {
	Type StreamEventType

	Delta string // for EventDelta / EventReasoningDelta

	ToolCall *ToolCall // for EventToolCallDelta

	FinishReason string // for EventDone
	Usage        Usage  // for EventDone
}

// streamChunk is the wire shape of one SSE data: {...} line.
type streamChunk struct {
	ID      string         `json:"id"`
	Choices []streamChoice `json:"choices"`
	Usage   *Usage         `json:"usage,omitempty"`
}

type streamChoice struct {
	Index        int         `json:"index"`
	Delta        streamDelta `json:"delta"`
	FinishReason string      `json:"finish_reason,omitempty"`
}

type streamDelta struct {
	Role             string     `json:"role,omitempty"`
	Content          string     `json:"content,omitempty"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
}

// ChatStream streams a chat completion; the channel closes when the stream
// ends and must be drained (cancel ctx to abort). Retries happen only before
// any delta is emitted.
func (c *Client) ChatStream(ctx context.Context, req *ChatRequest) (<-chan StreamEvent, error) {
	if req == nil {
		return nil, errors.New("deepseek: nil request")
	}
	r := *req
	r.Stream = true
	if r.StreamOptions == nil {
		r.StreamOptions = &StreamOptions{IncludeUsage: true}
	}

	// ONE ladder for the whole request: the open phase and every later
	// SSE re-open draw from the same attempt pool, so "5 attempts" is 5
	// POSTs on the wire no matter which phase failed.
	p := c.streamPolicy
	if p.Attempts < 1 {
		p = retry.Default
	}
	l := retry.New(p)
	resp, err := c.openChatStream(ctx, l, &r)
	if err != nil {
		return nil, err
	}

	out := make(chan StreamEvent, 16)
	go c.pumpChatStream(ctx, l, &r, resp, out)
	return out, nil
}

func (c *Client) openChatStream(ctx context.Context, l *retry.Ladder, req *ChatRequest) (*http.Response, error) {
	return retryCallWith(ctx, l, func() (*http.Response, error) {
		resp, err := c.do(ctx, endpointChat, req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode/100 == 2 {
			return resp, nil
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return nil, parseAPIError(resp.StatusCode, body)
	})
}

// A pass that produces no events is re-opened, drawing from the same ladder as
// the open phase, so the ceiling is N POSTs.
func (c *Client) pumpChatStream(ctx context.Context, l *retry.Ladder, req *ChatRequest, initial *http.Response, out chan<- StreamEvent) {
	defer close(out)

	resp := initial
	for {
		result := c.readChatStream(resp.Body, out)

		// The read failure's own class decides the ceiling: a stalled read
		// is a Timeout (one retry), a fast break or a decode failure is
		// Fast (the ladder), and a clean body with nothing in it is Empty
		// (two attempts — each re-bills the whole prompt).
		class := retry.Fast
		switch {
		case result.isEmpty():
			class = retry.Empty
		case result.streamErr != nil:
			class = retry.ClassOf(result.streamErr)
		}
		canRetry := !result.emittedAny &&
			ctx.Err() == nil &&
			(result.streamErr != nil || result.isEmpty()) &&
			l.CanRetry(class, 0)
		if !canRetry {
			emitTerminalDone(out, result, nil)
			return
		}

		if !l.Wait(ctx, class, 0) {
			emitTerminalDone(out, result, nil)
			return
		}
		failure := result.streamErr
		if failure == nil {
			failure = errors.New("stream ended with no events (empty completion)")
		}
		traceRetry("deepseek-reopen", l.Attempts()+1, failure)
		// openChatStream counts the re-open's attempt (it owns the POST).
		newResp, err := c.openChatStream(ctx, l, req)
		if err != nil {
			emitTerminalDone(out, result, err)
			return
		}
		resp = newResp
	}
}

// streamReadResult collects the outcome of a single SSE read pass.
// emittedAny is the load-bearing field: once true, the caller's UI/state
// has committed to the partial stream and retry is no longer safe.
type streamReadResult struct {
	emittedAny   bool
	lastUsage    Usage
	finishReason string
	streamErr    error // populated on decode failure or transport read error
}

func (r streamReadResult) isEmpty() bool {
	return r.streamErr == nil && !r.emittedAny && r.finishReason == ""
}

// Does not close out and emits only data events; the caller sends EventDone
// after retry policy.
func (c *Client) readChatStream(body io.ReadCloser, out chan<- StreamEvent) streamReadResult {
	defer body.Close()

	var result streamReadResult
	sc := bufio.NewScanner(body)
	// Allow lines up to 1 MiB to handle very large tool-call argument
	// chunks without truncation.
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		// SSE format: each event is `data: <payload>` lines, separated
		// by blank lines. DeepSeek sends one chunk per `data:` line.
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(line[len("data:"):])
		if len(payload) == 0 {
			continue
		}
		if string(payload) == "[DONE]" {
			break
		}

		var chunk streamChunk
		if err := json.Unmarshal(payload, &chunk); err != nil {
			result.streamErr = fmt.Errorf("decode: %w", err)
			return result
		}

		if chunk.Usage != nil {
			result.lastUsage = *chunk.Usage
		}

		for _, ch := range chunk.Choices {
			if ch.Delta.ReasoningContent != "" {
				out <- StreamEvent{Type: EventReasoningDelta, Delta: ch.Delta.ReasoningContent}
				result.emittedAny = true
			}
			if ch.Delta.Content != "" {
				out <- StreamEvent{Type: EventDelta, Delta: ch.Delta.Content}
				result.emittedAny = true
			}
			for i := range ch.Delta.ToolCalls {
				tc := ch.Delta.ToolCalls[i]
				out <- StreamEvent{Type: EventToolCallDelta, ToolCall: &tc}
				result.emittedAny = true
			}
			if ch.FinishReason != "" {
				result.finishReason = ch.FinishReason
			}
		}
	}

	if err := sc.Err(); err != nil && !errors.Is(err, context.Canceled) {
		result.streamErr = err
	}
	return result
}

// The "decode_error:..." / "stream_error:..." finish_reason prefixes are wire
// format that callers match on.
func emitTerminalDone(out chan<- StreamEvent, result streamReadResult, openErr error) {
	finish := result.finishReason
	switch {
	case openErr != nil:
		finish = "stream_error:" + truncate(openErr.Error(), 128)
	case result.streamErr != nil:
		msg := result.streamErr.Error()
		if rest, ok := strings.CutPrefix(msg, "decode: "); ok {
			finish = "decode_error:" + truncate(rest, 128)
		} else {
			finish = "stream_error:" + truncate(msg, 128)
		}
	}
	out <- StreamEvent{
		Type:         EventDone,
		Usage:        result.lastUsage,
		FinishReason: finish,
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// StripReasoningContent copies msgs, clearing PredictedNext (not accepted by
// DeepSeek) and reasoning_content except on tool_calls turns, where the API
// 400s without it. Run history through it before resending.
func StripReasoningContent(msgs []Message) []Message {
	out := make([]Message, len(msgs))
	for i, m := range msgs {
		out[i] = m
		// PredictedNext is always stripped — it's a side-channel UX
		// hint that lives in the session JSONL but never crosses the
		// API boundary.
		out[i].PredictedNext = ""
		if m.Role == RoleAssistant && len(m.ToolCalls) > 0 {
			// Required by the API — keep reasoning_content intact.
			continue
		}
		out[i].ReasoningContent = ""
	}
	return out
}

// FormatHitRatio formats a Usage as a human-readable percentage string
// (e.g. "73.2%"). Returns "n/a" when there are no cache-accounted tokens.
// Lives in deepseek so external callers don't reinvent it.
func FormatHitRatio(u Usage) string {
	if u.PromptCacheHitTokens+u.PromptCacheMissTokens == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", u.HitRatio()*100)
}
