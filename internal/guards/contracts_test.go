package guards

import (
	"reflect"
	"strings"
	"testing"
)

func TestGuardDeepSeekImports_RealTree(t *testing.T) {
	root := repoRoot(t)
	mod, err := ModulePath(root)
	if err != nil {
		t.Fatal(err)
	}
	viol, scanned, err := DeepSeekImports(root, mod)
	if err != nil {
		t.Fatal(err)
	}
	if len(viol) != 0 {
		t.Errorf("pkg/deepseek import contract violated:\n  %s", strings.Join(viol, "\n  "))
	}
	if scanned < 10 {
		t.Errorf("only %d production files scanned under pkg/deepseek — scanner looks broken (expect ~17)", scanned)
	}
}

func TestGuardDeepSeekImports_CatchesViolations(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"go.mod": "module example.com/x\n\ngo 1.22\n",
		"pkg/deepseek/clean.go": `package deepseek

import (
	"bytes"
	"context"

	"example.com/x/pkg/retry"
)

var _ = bytes.MinRead
var _ = context.Background
var _ = retry.Something
`,
		"pkg/deepseek/llm_edge.go": `package deepseek

import "example.com/x/pkg/llm"

var _ = llm.Message{}
`,
		"pkg/deepseek/third_party.go": `package deepseek

import "github.com/some/dep"

var _ = dep.X
`,
		"pkg/deepseek/inmodule.go": `package deepseek

import "example.com/x/internal/session"

var _ = session.Store{}
`,
		"pkg/deepseek/skip_test.go": `package deepseek

import "example.com/x/pkg/llm"

var _ = llm.Message{}
`,
	})
	viol, scanned, err := DeepSeekImports(root, "example.com/x")
	if err != nil {
		t.Fatal(err)
	}
	if scanned != 4 {
		t.Errorf("scanned = %d, want 4 production files (the _test.go one excluded)", scanned)
	}
	joined := strings.Join(viol, "\n")
	for _, want := range []string{
		"llm_edge.go: imports example.com/x/pkg/llm",
		"third_party.go: imports github.com/some/dep",
		"inmodule.go: imports in-module example.com/x/internal/session",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("violations missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "clean.go") {
		t.Errorf("clean.go was flagged:\n%s", joined)
	}
	if len(viol) != 3 {
		t.Errorf("got %d violations, want 3:\n%s", len(viol), joined)
	}
}

func TestGuardUserTreeWrites_RealTree(t *testing.T) {
	root := repoRoot(t)
	mod, err := ModulePath(root)
	if err != nil {
		t.Fatal(err)
	}
	viol, scanned, err := UserTreeWrites(root, mod, []string{"cmd", "internal", "pkg"})
	if err != nil {
		t.Fatal(err)
	}
	if len(viol) != 0 {
		t.Errorf("user-state tree write boundary violated (only skillmgr/skillstats for skills, agentsmgr for agents):\n  %s", strings.Join(viol, "\n  "))
	}
	if scanned < 6 {
		t.Errorf("only %d production files reference a paths.User* helper — scanner looks broken (expect ~7)", scanned)
	}
}

func TestGuardUserTreeWrites_CatchesUnauthorisedWriter(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"go.mod": "module example.com/x\n\ngo 1.22\n",
		"internal/paths/paths.go": `package paths

func UserSkills() (string, error) { return "/tmp/s", nil }
func UserSkillStats() (string, error) { return "/tmp/s/.stats", nil }
func UserAgents() (string, error) { return "/tmp/a", nil }
`,
		"internal/skillmgr/writer.go": `package skillmgr

import (
	"os"

	"example.com/x/internal/paths"
)

func install() error {
	d, _ := paths.UserSkills()
	return os.MkdirAll(d, 0o755)
}
`,
		"internal/skill/loader.go": `package skill

import (
	"os"
	"example.com/x/internal/paths"
)

func Load() string {
	d, _ := paths.UserSkills()
	_ = os.ReadFile(d) // read only: allowed
	return d
}

func sneakyWrite() error {
	d, _ := paths.UserSkills()
	b, _ := os.ReadFile(d)
	return os.WriteFile(d+"/x.md", b, 0o644)
}
`,
		"internal/agenttypes/loader.go": `package agenttypes

import (
	"os"
	"example.com/x/internal/paths"
	"example.com/x/internal/atomicfile"
)

func Load() string {
	d, _ := paths.UserAgents()
	atomicfile.Write(d+"/x", nil, 0o644) // read-only package must not write
	return d
}
`,
		"internal/skillstats/stats.go": `package skillstats

import (
	"os"
	"example.com/x/internal/paths"
)

func Append() error {
	p, _ := paths.UserSkillStats()
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		_ = f.Close()
	}
	return err
}
`,
		"internal/tui/view.go": `package tui

import "example.com/x/internal/paths"

func render() string {
	d, _ := paths.UserSkills()
	return d // read only: allowed
}
`,
	})
	viol, scanned, err := UserTreeWrites(root, "example.com/x", []string{"internal"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(viol, "\n")
	for _, want := range []string{
		"internal/skill/loader.go: references paths.UserSkills/UserSkillStats and mutates",
		"internal/agenttypes/loader.go: references paths.UserAgents and mutates",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("violations missing %q:\n%s", want, joined)
		}
	}
	for _, ok := range []string{"internal/skillmgr/writer.go", "internal/skillstats/stats.go", "internal/tui/view.go"} {
		if strings.Contains(joined, ok) {
			t.Errorf("%s was flagged:\n%s", ok, joined)
		}
	}
	if len(viol) != 2 {
		t.Errorf("got %d violations, want 2:\n%s", len(viol), joined)
	}
	if scanned != 5 {
		t.Errorf("scanned = %d, want 5 files referencing paths.User* (tui read-only included)", scanned)
	}
}

// displayReadsPinned is the exact set of Action.Display reads inside the
// permission package. Action.Display is documented as render-only data
// that Check never gates on, but the two gate helpers DO read the
// identity fields: prefGate rejects a memory_remember / skill_install /
// mcp action whose Display name is empty (a malformed-action guard) and
// every denial message names the action from Display. That is the only
// sanctioned use — a NEW field read here (e.g. branching on Diff or
// MemoryTagline) fails until someone decides whether it is gating data
// (belongs on Action) or stays render-only.
var displayReadsPinned = []string{
	"planAnalyzeGate.MCPServer",
	"planAnalyzeGate.MCPTool",
	"prefGate.MCPServer",
	"prefGate.MCPTool",
	"prefGate.MemoryName",
	"prefGate.SkillName",
	"prefGate.SkillSource",
}

func TestGuardPermissionDisplayReads_RealTree(t *testing.T) {
	got, err := DisplayReads(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, displayReadsPinned) {
		t.Errorf("Action.Display reads in internal/permission = %v, pinned %v\n  a new read is either gating data (move it to Action) or a stale pin (update displayReadsPinned)", got, displayReadsPinned)
	}
}

func TestGuardPermissionDisplayReads_Fixture(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"internal/permission/p.go": `package permission

type Display struct {
	Diff      string
	SkillName string
	SkillTarget string
}

type Action struct {
	Kind    string
	Display Display
}

func (p *Policy) Check(a Action) error {
	_ = a.Display.SkillName // read: reported
	if a.Display.Diff == "" { // read: reported
		return nil
	}
	c := a
	_ = c.Display // whole-struct copy: NOT a field read
	s := Display{SkillName: "x"} // literal: NOT a read
	_ = s
	return nil
}

func helper(d Display) string { return d.SkillTarget }
`,
	})
	got, err := DisplayReads(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Policy.Check.Diff", "Policy.Check.SkillName"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DisplayReads = %v, want %v", got, want)
	}
}

func TestGuardModelcapCapabilityDecls_RealTree(t *testing.T) {
	viol, scanned, err := CapabilityDeclViolations(repoRoot(t), []string{"cmd", "internal", "pkg"})
	if err != nil {
		t.Fatal(err)
	}
	if len(viol) != 0 {
		t.Errorf("per-model capability authority leaked out of internal/modelcap:\n  %s", strings.Join(viol, "\n  "))
	}
	if scanned < 100 {
		t.Errorf("only %d production files scanned — scanner looks broken (expect many hundred)", scanned)
	}
}

func TestGuardModelcapCapabilityDecls_Fixture(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"internal/modelcap/modelcap.go": `package modelcap

func Vision(model string) bool { return true }
`,
		"pkg/deepseek/vision.go": `package deepseek

func IsVisionModel(model string) bool { return model == "deepseek-vl" }

type Files struct{}
`,
		"internal/other/other.go": `package other

var SupportsVision = map[string]bool{}

type files struct{}

func filesFor(model string) bool { return true }
`,
	})
	viol, scanned, err := CapabilityDeclViolations(root, []string{"internal", "pkg"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(viol, "\n")
	for _, want := range []string{"pkg/deepseek/vision.go:3: declares IsVisionModel", "pkg/deepseek/vision.go:5: declares Files", "internal/other/other.go:3: declares SupportsVision"} {
		if !strings.Contains(joined, want) {
			t.Errorf("violations missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "internal/modelcap/modelcap.go") {
		t.Errorf("internal/modelcap flagged:\n%s", joined)
	}
	if len(viol) != 3 {
		t.Errorf("got %d violations, want 3:\n%s", len(viol), joined)
	}
	if scanned != 2 {
		t.Errorf("scanned = %d, want 2 non-modelcap files", scanned)
	}
}

func TestGuardSchemaMaxima_RealTree(t *testing.T) {
	viol, schemas, err := SchemaMaximaViolations(repoRoot(t), []string{"internal/tools"})
	if err != nil {
		t.Fatal(err)
	}
	if len(viol) != 0 {
		t.Errorf("tool schema integer/array parameters must carry `maximum` / `maxItems`:\n  %s", strings.Join(viol, "\n  "))
	}
	// Guard-of-the-guard: zero violations must not mean zero schemas
	// parsed.
	if schemas < 20 {
		t.Errorf("only %d schema literals parsed under internal/tools — the scanner looks broken (expect ~25)", schemas)
	}
}

func TestGuardSchemaMaxima_Fixture(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"tools/bad/bad.go": `package bad

var schemaBytes = []byte(` + "`" + `{
  "type": "object",
  "properties": {
    "count": {"type": "integer", "minimum": 1},
    "items": {"type": "array", "items": {"type": "string"}},
    "nested": {
      "type": "array",
      "maxItems": 4,
      "items": {
        "type": "object",
        "properties": {
          "opts": {"type": "array", "items": {"type": "string"}},
          "n": {"type": "integer", "maximum": 9}
        }
      }
    }
  }
}` + "`" + `)
`,
		"tools/good/good.go": `package good

var schemaBytes = []byte(` + "`" + `{
  "type": "object",
  "properties": {
    "count": {"type": "integer", "minimum": 1, "maximum": 50},
    "items": {"type": "array", "maxItems": 4, "items": {"type": "string"}}
  }
}` + "`" + `)
`,
		"tools/tmpl/tmpl.go": `package tmpl

const schemaTmpl = ` + "`" + `{
  "type": "object",
  "properties": {
    "kind": {"type": "string", "enum": %s, "description": %s},
    "limit": {"type": "integer", "maximum": 10}
  }
}` + "`" + `
`,
		"tools/broken/broken.go": `package broken

var schemaBytes = []byte(` + "`" + `{"properties": {` + "`" + `)
`,
	})
	viol, schemas, err := SchemaMaximaViolations(root, []string{"tools"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(viol, "\n")
	for _, want := range []string{
		"tools/bad/bad.go: schemaBytes: property count is an integer with no `maximum`",
		"tools/bad/bad.go: schemaBytes: property items is an array with no `maxItems`",
		"tools/bad/bad.go: schemaBytes: property nested[].opts is an array with no `maxItems`",
		"tools/broken/broken.go:3: schemaBytes: schema literal is not valid JSON",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("violations missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "nested[].n") {
		t.Errorf("nested integer WITH maximum flagged:\n%s", joined)
	}
	for _, ok := range []string{"good/good.go", "tmpl/tmpl.go"} {
		if strings.Contains(joined, ok) {
			t.Errorf("%s flagged:\n%s", ok, joined)
		}
	}
	if len(viol) != 4 {
		t.Errorf("got %d violations, want 4:\n%s", len(viol), joined)
	}
	if schemas != 3 {
		t.Errorf("schemas = %d, want 3 valid schema literals (bad + good + tmpl; broken fails to parse)", schemas)
	}
}
