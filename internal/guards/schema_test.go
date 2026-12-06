package guards

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// TestGuardSchemaShape_RealTree runs the guard over every tool package.
// A Tool.Schema() that rebuilds its bytes per call is the shape that
// collapses DeepSeek's prefix cache (PRD §4.8.1); the per-tool idempotency
// tests only exist for tools someone remembered to write one for.
func TestGuardSchemaShape_RealTree(t *testing.T) {
	root := repoRoot(t)
	viol, err := SchemaShapeViolations(root, []string{"internal/tools"})
	if err != nil {
		t.Fatal(err)
	}
	if len(viol) != 0 {
		t.Errorf("Schema() implementations must return a package-level value or a struct field:\n  %s", strings.Join(viol, "\n  "))
	}
	// Guard-of-the-guard: zero violations must not mean zero methods
	// inspected. If the walk or the receiver check breaks, the guard goes
	// quietly green over an empty set.
	n, err := CountSchemaMethods(root, []string{"internal/tools"})
	if err != nil {
		t.Fatal(err)
	}
	if n < 20 {
		t.Errorf("only %d Schema() methods found under internal/tools — the guard's scanner looks broken (expect ~25)", n)
	}
}

// TestGuardSchemaShape_CatchesComputedReturn is the negative case: a
// Schema() that builds its bytes (a call) or inlines them (a literal)
// must be reported with file:line and a message naming the consequence.
func TestGuardSchemaShape_CatchesComputedReturn(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"tools/called/called.go": `package called

import "encoding/json"

func build() json.RawMessage { return json.RawMessage(` + "`" + `{"type":"object"}` + "`" + `) }

type Tool struct{}

func (Tool) Schema() json.RawMessage { return build() }
`,
		"tools/literal/literal.go": `package literal

import "encoding/json"

type Tool struct{}

func (Tool) Schema() json.RawMessage { return json.RawMessage(` + "`" + `{"type":"object"}` + "`" + `) }
`,
		"tools/two-stmt/two.go": `package twostmt

import "encoding/json"

type Tool struct{}

func (Tool) Schema() json.RawMessage {
	s := json.RawMessage(` + "`" + `{"type":"object"}` + "`" + `)
	return s
}
`,
		"tools/good/good.go": `package good

import "encoding/json"

var schemaBytes = []byte(` + "`" + `{"type":"object"}` + "`" + `)

type Tool struct{}

func (Tool) Schema() json.RawMessage { return schemaBytes }
`,
	})
	viol, err := SchemaShapeViolations(root, []string{"tools"})
	if err != nil {
		t.Fatal(err)
	}
	if len(viol) != 3 {
		t.Fatalf("got %d violations, want 3 (call / literal / multi-statement):\n  %s", len(viol), strings.Join(viol, "\n  "))
	}
	wantFiles := []string{"called/called.go", "literal/literal.go", "two-stmt/two.go"}
	for _, want := range wantFiles {
		found := false
		for _, v := range viol {
			if strings.Contains(v, filepath.FromSlash(want)) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("violation list does not name %s:\n  %s", want, strings.Join(viol, "\n  "))
		}
	}
	for _, v := range viol {
		if !strings.Contains(v, "Schema()") {
			t.Errorf("violation %q does not name the offending method", v)
		}
	}
}

// TestGuardSchemaShape_AcceptsStructFieldReturn keeps the road open for
// tools that copy a definition at construction time (mcptool.Bridge
// returns b.def.InputSchema): reading a struct field is stable per
// instance and must not be flagged.
func TestGuardSchemaShape_AcceptsStructFieldReturn(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"tools/bridge/bridge.go": `package bridge

import "encoding/json"

type def struct{ InputSchema json.RawMessage }

type Bridge struct{ def def }

func (b *Bridge) Schema() json.RawMessage { return b.def.InputSchema }
`,
	})
	viol, err := SchemaShapeViolations(root, []string{"tools"})
	if err != nil {
		t.Fatal(err)
	}
	if len(viol) != 0 {
		t.Fatalf("struct-field return flagged as a violation:\n  %s", strings.Join(viol, "\n  "))
	}
}

// TestGuardSchemaShape_IgnoresTestFixtures pins the _test.go exclusion:
// stub tools in tests legitimately inline a one-line schema.
func TestGuardSchemaShape_IgnoresTestFixtures(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"tools/stub/stub_test.go": `package stub

import (
	"encoding/json"
	"testing"
)

type fakeTool struct{}

func (fakeTool) Schema() json.RawMessage { return json.RawMessage(` + "`" + `{"type":"object"}` + "`" + `) }

func TestNothing(t *testing.T) {}
`,
	})
	viol, err := SchemaShapeViolations(root, []string{"tools"})
	if err != nil {
		t.Fatal(err)
	}
	if len(viol) != 0 {
		t.Fatalf("_test.go fixture flagged:\n  %s", strings.Join(viol, "\n  "))
	}
}

// TestGuardSchemaShape_ParseErrorIsLoud: an unparsable file must surface
// as an error, never as "no violations".
func TestGuardSchemaShape_ParseErrorIsLoud(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"tools/broken/broken.go": "package broken\n\nfunc (Tool) Schema() json.RawMessage { return nope(\n",
	})
	if _, err := SchemaShapeViolations(root, []string{"tools"}); err == nil {
		t.Fatal("SchemaShapeViolations swallowed a parse error")
	}
}

// TestGuardSchemaShape_ReportsLineNumber guards the actionable half of
// the message: the author must be able to jump straight to the method.
func TestGuardSchemaShape_ReportsLineNumber(t *testing.T) {
	root := t.TempDir()
	const src = `package x

import "encoding/json"

type Tool struct{}

func (Tool) Schema() json.RawMessage { return json.RawMessage(` + "`" + `{"type":"object"}` + "`" + `) }
`
	writeFixture(t, root, map[string]string{"tools/x/x.go": src})
	viol, err := SchemaShapeViolations(root, []string{"tools"})
	if err != nil {
		t.Fatal(err)
	}
	if len(viol) != 1 {
		t.Fatalf("got %d violations, want 1", len(viol))
	}
	line := strings.Count(src[:strings.Index(src, "func (Tool) Schema")], "\n") + 1
	if !strings.Contains(viol[0], fmt.Sprintf("x.go:%d", line)) {
		t.Errorf("violation %q does not carry file:line %d", viol[0], line)
	}
}
