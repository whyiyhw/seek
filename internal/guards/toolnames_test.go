package guards

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/agenttypes"
)

// toolDirs is where every built-in tool lives (cmd/seek only wires them).
var toolDirs = []string{"internal/tools"}

// toolNamesDynamicPinned lists the Name() methods whose result is not a
// static string — MCP bridges carry a per-server name. Pinned both ways:
// a NEW dynamic shape fails (it would silently vanish from the known
// set), and a stale pin fails too.
var toolNamesDynamicPinned = []string{
	"internal/tools/mcptool/bridge.go",
}

// TestGuardBuiltinAgentTools_RealTree: every tool named by a built-in
// typed agent (agenttypes.Builtins — explore / plan whitelists) must be
// declared by some tool under internal/tools. subagent.Template.Filter
// intersects those whitelists with the live registry silently and
// built-ins skip the startup D13 check, so retiring a listed tool
// (`references`, `schedule_wakeup`) quietly narrowed explore/plan. A
// retirement must edit internal/agenttypes/builtin.go in the same change.
//
// Conditional tools (build-tagged, config-gated like web_search) still
// have declaring code, so they pass; MCP tools have no static name and
// must never appear in a built-in whitelist.
func TestGuardBuiltinAgentTools_RealTree(t *testing.T) {
	rep, err := ToolNames(repoRoot(t), toolDirs)
	if err != nil {
		t.Fatal(err)
	}
	// Guard-of-the-guard: an empty known set would flag everything,
	// a tiny one means the scanner lost a Name() shape.
	if len(rep.Names) < 20 {
		t.Fatalf("only %d static tool names found under internal/tools — the scanner looks broken (expect ~28): %v", len(rep.Names), rep.Names)
	}
	for _, want := range []string{"read", "git", "web_search", "agent"} {
		if _, ok := rep.Names[want]; !ok {
			t.Errorf("scanner missed the %q tool — a literal or const Name() shape is not being resolved", want)
		}
	}

	var dyn []string
	for _, at := range rep.Dynamic {
		file, _, _ := strings.Cut(at, ":")
		dyn = append(dyn, file)
	}
	if strings.Join(dyn, ",") != strings.Join(toolNamesDynamicPinned, ",") {
		t.Errorf("unresolvable Name() methods = %v, pinned %v — resolve the new shape in ToolNames or update the pin", rep.Dynamic, toolNamesDynamicPinned)
	}

	checked := 0
	for _, def := range agenttypes.Builtins() {
		for _, tool := range def.Tools {
			checked++
			if _, ok := rep.Names[tool]; !ok {
				t.Errorf("built-in agent %q lists tool %q, which no code under internal/tools declares — Template.Filter would drop it silently; update internal/agenttypes/builtin.go in the change that retired it", def.Name, tool)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no built-in agent whitelist entries checked — agenttypes.Builtins() lost its explicit whitelists?")
	}
}

// TestGuardToolNames_ResolvesShapes is the fixture case: literal and
// same-package const/var names resolve; a field return is reported as
// dynamic; _test.go stubs are ignored.
func TestGuardToolNames_ResolvesShapes(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"tools/lit/lit.go":     "package lit\n\ntype Tool struct{}\n\nfunc (Tool) Name() string { return \"lit_tool\" }\n",
		"tools/cst/consts.go":  "package cst\n\nconst (\n\ttoolName = \"const_tool\"\n\tother    = 3\n)\n",
		"tools/cst/cst.go":     "package cst\n\ntype Tool struct{}\n\nfunc (*Tool) Name() string { return toolName }\n",
		"tools/vr/vr.go":       "package vr\n\nvar n = \"var_tool\"\n\ntype Tool struct{}\n\nfunc (Tool) Name() string { return n }\n",
		"tools/dyn/dyn.go":     "package dyn\n\ntype Bridge struct{ name string }\n\nfunc (b *Bridge) Name() string { return b.name }\n",
		"tools/stub/x_test.go": "package stub\n\ntype fake struct{}\n\nfunc (fake) Name() string { return \"test_only\" }\n",
	})
	rep, err := ToolNames(root, []string{"tools"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"lit_tool", "const_tool", "var_tool"} {
		if _, ok := rep.Names[want]; !ok {
			t.Errorf("Names missing %q: %v", want, rep.Names)
		}
	}
	if _, ok := rep.Names["test_only"]; ok {
		t.Error("a _test.go stub's Name() was counted as a real tool")
	}
	if len(rep.Dynamic) != 1 || !strings.HasPrefix(rep.Dynamic[0], "tools/dyn/dyn.go:") {
		t.Errorf("Dynamic = %v, want exactly tools/dyn/dyn.go:<line>", rep.Dynamic)
	}
}
