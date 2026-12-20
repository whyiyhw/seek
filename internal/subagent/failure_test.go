package subagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/paths"
	"github.com/whyiyhw/seek/pkg/deepseek"
	"github.com/whyiyhw/seek/pkg/llm"
)

// TestClassifyFailureCause_Table pins the error → cause mapping for the
// shapes seen in the real index (429 / route mismatch / empty / balance)
// plus the typed-error paths that messages cannot carry (llm.HTTPStatusError
// wrapped inside another error, deepseek.APIError with a status code).
func TestClassifyFailureCause_Table(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil error (empty summary)", nil, CauseEmptyResponse},
		{"typed llm 429", &llm.HTTPStatusError{Provider: "openai", Status: 429, Body: "quota"}, CauseRateLimit},
		{"wrapped llm 429", fmt.Errorf("spawn: %w", &llm.HTTPStatusError{Provider: "openai", Status: 429}), CauseRateLimit},
		{"typed llm 402", &llm.HTTPStatusError{Provider: "openai", Status: 402}, CauseBalance},
		{"typed llm 401", &llm.HTTPStatusError{Provider: "anthropic", Status: 401}, CauseAuth},
		{"typed llm 403", &llm.HTTPStatusError{Provider: "anthropic", Status: 403}, CauseAuth},
		{"typed llm 503", &llm.HTTPStatusError{Provider: "openai", Status: 503}, CauseUpstream},
		{"typed deepseek 429", &deepseek.APIError{StatusCode: 429, Message: "rate limited"}, CauseRateLimit},
		{"typed deepseek 500", &deepseek.APIError{StatusCode: 500, Message: "oops"}, CauseUpstream},
		{"wrapped deepseek 402", fmt.Errorf("call: %w", &deepseek.APIError{StatusCode: 402, Message: "x"}), CauseBalance},
		{"message status 429 (no type)", errors.New(`openai: status 429: {"error":{"code":"1308"}}`), CauseRateLimit},
		{"message insufficient_balance", errors.New("deepseek api error: insufficient_balance_error: Insufficient Balance"), CauseBalance},
		{"message route mismatch", errors.New(`model "glm-5.3-flash" does not belong to provider "glm" — known: glm-5.3`), CauseRoute},
		{"message no key", errors.New(`provider "glm" has no configured API key — set its env var`), CauseRoute},
		{"message unknown model", errors.New(`unknown model "gpt-4o" — known: …`), CauseRoute},
		{"message empty summary", errors.New("subagent produced no terminal assistant message"), CauseEmptyResponse},
		{"message empty placeholder", errors.New("agent: 连续空补全占位 2 次 —— 上游持续返回空补全"), CauseEmptyResponse},
		{"message transport EOF", errors.New(`openai: http: Post "https://x": EOF`), CauseTransport},
		{"message connection reset", errors.New("read tcp 127.0.0.1:1->127.0.0.1:2: connection reset by peer"), CauseTransport},
		{"message anything else", errors.New("runner panic: boom"), CauseOther},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyFailureCause(tc.err); got != tc.want {
				t.Errorf("classifyFailureCause(%v) = %s, want %s", tc.err, got, tc.want)
			}
		})
	}
}

// TestSpawn_FailureIndexesCause: a 429 from the Runner lands as a `failed`
// EVENT carrying both the closed-enum wire reason (spawn_error, unchanged)
// AND the cause; the folded Subagent exposes the same cause. The parent's
// tool-result text still says reason=spawn_error — the wire contract.
func TestSpawn_FailureIndexesCause(t *testing.T) {
	runner := func(ctx context.Context, j RunnerJob) (RunnerResult, error) {
		return RunnerResult{}, &llm.HTTPStatusError{Provider: "openai", Status: 429, Body: "quota"}
	}
	mgr := newManager(t, runner)
	res := mgr.Spawn(context.Background(), SpawnArgs{
		Description: "x", Prompt: "y", Type: TypeGeneralPurpose,
	})
	if res.Status != StatusFailed {
		t.Fatalf("Status = %s, want failed", res.Status)
	}
	for _, want := range []string{"reason=spawn_error", "429"} {
		if !strings.Contains(res.Summary, want) {
			t.Errorf("Summary missing %q:\n%s", want, res.Summary)
		}
	}
	idx, err := paths.SubagentsIndex(mgr.opts.ProjectAbsPath)
	if err != nil {
		t.Fatalf("SubagentsIndex: %v", err)
	}
	evs, err := readEvents(idx)
	if err != nil {
		t.Fatalf("readEvents: %v", err)
	}
	var failed *event
	for i := range evs {
		if evs[i].Kind == "failed" {
			failed = &evs[i]
		}
	}
	if failed == nil {
		t.Fatal("no failed event written")
	}
	if failed.Reason != "spawn_error" || failed.Cause != CauseRateLimit {
		t.Errorf("failed event = reason=%q cause=%q, want spawn_error / %s", failed.Reason, failed.Cause, CauseRateLimit)
	}
	folded, err := mgr.List(ListFilter{})
	if err != nil || len(folded) != 1 {
		t.Fatalf("List = %v, %v", folded, err)
	}
	if folded[0].Cause != CauseRateLimit {
		t.Errorf("folded Cause = %q, want %s", folded[0].Cause, CauseRateLimit)
	}
	raw, _ := json.Marshal(failed)
	if !strings.Contains(string(raw), `"cause":"rate_limit"`) {
		t.Errorf("event JSON lacks cause key: %s", raw)
	}
}

// TestFold_CauseIsAdditive: an old index line WITHOUT `cause` folds with an
// empty Cause (no error, no "unknown" placeholder), and a newer line with a
// cause nobody knows yet folds it verbatim (open set for readers).
func TestFold_CauseIsAdditive(t *testing.T) {
	events := []event{
		{Kind: "started", SubSid: "old"},
		{Kind: "failed", SubSid: "old", Reason: "spawn_error"},
		{Kind: "started", SubSid: "new"},
		{Kind: "failed", SubSid: "new", Reason: "spawn_error", Cause: "some_future_cause"},
	}
	folded := foldEvents(events)
	by := map[string]Subagent{}
	for _, s := range folded {
		by[s.SubSid] = s
	}
	if by["old"].Cause != "" {
		t.Errorf("old event Cause = %q, want empty", by["old"].Cause)
	}
	if by["new"].Cause != "some_future_cause" {
		t.Errorf("new event Cause = %q, want verbatim", by["new"].Cause)
	}
	// A completed event never carries a cause.
	if b, _ := json.Marshal(by["old"]); strings.Contains(string(b), `"cause"`) {
		t.Errorf("completed/failed-without-cause row serialised a cause key: %s", b)
	}
}
