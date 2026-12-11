package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/subagent"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// TestBuildSubagentRunner_InheritsSafetyCheck pins that a child on the
// DeepSeek lane sends the session's safety_check: the operator's opt-in
// (often a compliance duty, docs/guide-config.md) covers every request
// the process makes, not only the parent's. And with it off the key stays
// absent from the child's body (prefix-cache byte discipline).
func TestBuildSubagentRunner_InheritsSafetyCheck(t *testing.T) {
	for _, tc := range []struct {
		level string
		want  any // decoded "safety_check" value; nil = key absent
	}{
		{level: "high", want: map[string]any{"level": "high"}},
		{level: "", want: nil},
	} {
		t.Run("level="+tc.level, func(t *testing.T) {
			var (
				mu     sync.Mutex
				bodies []map[string]any
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				var m map[string]any
				_ = json.Unmarshal(raw, &m)
				mu.Lock()
				bodies = append(bodies, m)
				mu.Unlock()
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, deepSeekSSE)
			}))
			t.Cleanup(srv.Close)

			parentReg := tools.New()
			parentReg.Add(stubParentTool{name: "grep"})
			runner := buildSubagentRunner(subagentRunnerOpts{
				client:      deepseek.New(deepseek.WithAPIKey("test"), deepseek.WithBaseURL(srv.URL)),
				parentReg:   parentReg,
				hooksFn:     func() *hooks.Registry { return hooks.NewRegistry() },
				getModel:    func() string { return deepseek.ModelV41Flash },
				getEffort:   func() string { return "" },
				safetyCheck: tc.level,
			})
			policy, err := permission.New(t.TempDir(), permission.PrefYolo)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := runner(context.Background(), subagent.RunnerJob{
				SubSid:       "20261211-100000-safety",
				SystemPrompt: "you are a subagent",
				UserPrompt:   "say hi",
				SessionDir:   t.TempDir(),
				Tracker:      cache.New(),
				Policy:       policy,
				ToolNames:    []string{"read"},
			}); err != nil {
				t.Fatalf("runner: %v", err)
			}

			mu.Lock()
			defer mu.Unlock()
			if len(bodies) != 1 {
				t.Fatalf("requests = %d, want 1", len(bodies))
			}
			got, present := bodies[0]["safety_check"]
			if tc.want == nil {
				if present {
					t.Errorf("safety_check = %v, want the key absent when off", got)
				}
				return
			}
			gb, _ := json.Marshal(got)
			wb, _ := json.Marshal(tc.want)
			if string(gb) != string(wb) {
				t.Errorf("child safety_check = %s, want %s (inherited from the session)", gb, wb)
			}
		})
	}
}
