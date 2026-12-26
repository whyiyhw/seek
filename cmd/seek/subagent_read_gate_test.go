package main

// A sub-agent's grep and list_dir must run on the CHILD policy. Projecting
// the parent's instances instead (what the runner's default branch does)
// would search the main tree from inside a worktree, and judge "outside"
// against the wrong directory.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/subagent"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/internal/tools/grep"
	"github.com/whyiyhw/seek/internal/tools/listdir"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

func TestSubagentReadGate_UsesTheChildPolicy(t *testing.T) {
	mainTree, worktree := t.TempDir(), t.TempDir()
	for dir, name := range map[string]string{mainTree: "main-only.txt", worktree: "worktree-only.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("needle\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(mainTree) // the process stays in the main tree, as in production
	parentPolicy, err := permission.New(mainTree, permission.PrefDeny)
	if err != nil {
		t.Fatal(err)
	}
	childPolicy, err := parentPolicy.Spawn(worktree, permission.Restriction{})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, tool string
		args       map[string]any
		want       string
	}{
		{"grep relative", "grep", map[string]any{"pattern": "needle", "path": "."}, "worktree-only.txt"},
		{"grep main tree", "grep", map[string]any{"pattern": "needle", "path": mainTree}, "permission denied"},
		{"list_dir relative", "list_dir", map[string]any{"path": "."}, "worktree-only.txt"},
		{"list_dir main tree", "list_dir", map[string]any{"path": mainTree}, "permission denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newScriptedToolBackend(t, callOnce(tc.tool, tc.args))
			runner := buildSubagentRunner(subagentRunnerOpts{
				client:    deepseek.New(deepseek.WithAPIKey("test"), deepseek.WithBaseURL(b.srv.URL)),
				parentReg: tools.New().Add(grep.New(parentPolicy)).Add(listdir.New(parentPolicy)),
				hooksFn:   func() *hooks.Registry { return hooks.NewRegistry() },
				getModel:  func() string { return deepseek.ModelV41Flash },
				getEffort: func() string { return "" },
			})
			if _, err := runner(context.Background(), subagent.RunnerJob{
				SubSid:       "20261226-100000-readgate",
				SystemPrompt: "you are a subagent",
				UserPrompt:   "look around",
				SessionDir:   t.TempDir(),
				Tracker:      cache.New(),
				Policy:       childPolicy,
				ToolNames:    []string{tc.tool},
			}); err != nil {
				t.Fatalf("runner: %v", err)
			}
			got := strings.Join(b.toolResults(), "\n")
			if !strings.Contains(got, tc.want) || strings.Contains(got, "main-only.txt") {
				t.Fatalf("tool results = %q, want %q and nothing from the main tree", got, tc.want)
			}
		})
	}
}
