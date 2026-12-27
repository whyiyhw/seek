package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/sandbox"
	"github.com/whyiyhw/seek/internal/subagent"
	"github.com/whyiyhw/seek/internal/tools"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// runSandboxedChild drives ONE bash tool call through the production
// subagent runner and reports whether the write landed.
func runSandboxedChild(t *testing.T, yoloGate bool, workDir, command, marker string) bool {
	t.Helper()
	b := newOneShotBashBackend(t, command)
	parentReg := tools.New()
	parentReg.Add(stubParentTool{name: "grep"})
	runner := buildSubagentRunner(subagentRunnerOpts{
		client:          deepseek.New(deepseek.WithAPIKey("test"), deepseek.WithBaseURL(b.srv.URL)),
		parentReg:       parentReg,
		hooksFn:         func() *hooks.Registry { return hooks.NewRegistry() },
		getModel:        func() string { return deepseek.ModelV41Flash },
		getEffort:       func() string { return "" },
		bashSandboxYolo: yoloGate,
	})
	p, err := permission.New(workDir, permission.PrefYolo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner(context.Background(), subagent.RunnerJob{
		SubSid:       "20261218-100000-sbchild",
		SystemPrompt: "you are a subagent",
		UserPrompt:   "run the probe",
		SessionDir:   t.TempDir(),
		Tracker:      cache.New(),
		Policy:       p,
		ToolNames:    []string{"bash"},
	}); err != nil {
		t.Fatalf("runner: %v", err)
	}
	_, statErr := os.Stat(marker)
	return statErr == nil
}

func TestSubagentYoloSandbox_ConfinesChildBash(t *testing.T) {
	if !sandbox.Available() {
		t.Skip("OS sandbox unavailable on this host")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home dir")
	}
	root, err := os.MkdirTemp(home, ".seek-sbsub-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	work := filepath.Join(root, "work")
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}

	outside := filepath.Join(root, "outside.txt")
	if runSandboxedChild(t, true, work, "touch ../outside.txt", outside) {
		t.Fatal("a yolo child's bash wrote outside its cwd — the sandbox gate did not reach the subagent")
	}
	// ...while the write inside it lands.
	inside := filepath.Join(work, "in.txt")
	if !runSandboxedChild(t, true, work, "echo ok > ./in.txt", inside) {
		t.Fatal("a yolo child's bash must still write inside its cwd")
	}

	// Gate OFF (the shipped posture, i.e. no `sandbox` section): the same
	// command through the same runner lands.
	off := filepath.Join(root, "outside-off.txt")
	if !runSandboxedChild(t, false, work, "touch ../outside-off.txt", off) {
		t.Fatal("with the gate off, a yolo child's bash must not be confined")
	}
}

// bashSandboxYolo defaults to false, so a plain session's children behave
// exactly as before this card: the option is opt-in, wired only when the
// config section resolved to a gate.
func TestSubagentYoloSandbox_OffByDefault(t *testing.T) {
	var opts subagentRunnerOpts
	if opts.bashSandboxYolo || opts.bashSandbox {
		t.Fatal("both sandbox options must default to false")
	}
}
