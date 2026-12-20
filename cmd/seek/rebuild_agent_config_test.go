package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"testing"

	"github.com/whyiyhw/seek/internal/guidance"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/pkg/agent"
	"github.com/whyiyhw/seek/pkg/llm"
)

// rebuildResets is the documented set of fields rebuildAgentConfig
// overrides — every other agent.Config field must survive /new, /reset.
var rebuildResets = map[string]bool{
	"SystemPrompt": true, "Model": true, "Effort": true,
	"InitialMessages": true, "Guidance": true,
}

type rebuildStubProvider struct{ llm.Provider }

type rebuildStubImageStore struct{ agent.ToolImageStore }

// TestRebuildAgentConfigCarriesEveryField fills EVERY agent.Config field
// with a non-zero value and checks the rebuilt config keeps all of them
// except the documented resets. A field added to agent.Config later is
// covered without editing this test (interface fields need a value
// below — the test says so rather than going blind).
func TestRebuildAgentConfigCarriesEveryField(t *testing.T) {
	ifaces := map[string]any{
		"Provider": rebuildStubProvider{},
		"Hooks":    hooks.NewRegistry(),
		"Guidance": guidance.New(),
		// read-vision's asset store is session-wide like ImageLoader,
		// so /new and /reset must carry it.
		"ToolImageStore": rebuildStubImageStore{},
	}
	var base agent.Config
	bv := reflect.ValueOf(&base).Elem()
	for i := 0; i < bv.NumField(); i++ {
		f, sf := bv.Field(i), bv.Type().Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString("x-" + sf.Name)
		case reflect.Int:
			f.SetInt(7)
		case reflect.Int64: // e.g. time.Duration fields (MaxWallClock)
			f.SetInt(7)
		case reflect.Bool:
			f.SetBool(true)
		case reflect.Pointer:
			f.Set(reflect.New(f.Type().Elem()))
		case reflect.Slice:
			f.Set(reflect.MakeSlice(f.Type(), 1, 1))
		case reflect.Func:
			f.Set(reflect.MakeFunc(f.Type(), func(in []reflect.Value) []reflect.Value {
				out := make([]reflect.Value, f.Type().NumOut())
				for j := range out {
					out[j] = reflect.Zero(f.Type().Out(j))
				}
				return out
			}))
		case reflect.Interface:
			v, ok := ifaces[sf.Name]
			if !ok {
				t.Fatalf("agent.Config.%s: new interface field — add a value to ifaces", sf.Name)
			}
			f.Set(reflect.ValueOf(v))
		default:
			t.Fatalf("agent.Config.%s: unhandled kind %s — teach this guard", sf.Name, f.Kind())
		}
	}

	freshGuide := guidance.New()
	got := rebuildAgentConfig(base, "new-sp", "new-model", "low", freshGuide)
	gv := reflect.ValueOf(got)
	for i := 0; i < bv.NumField(); i++ {
		name := bv.Type().Field(i).Name
		if rebuildResets[name] {
			continue
		}
		b, g := bv.Field(i), gv.Field(i)
		same := false
		switch b.Kind() {
		case reflect.Func, reflect.Pointer:
			same = !g.IsNil() && b.Pointer() == g.Pointer()
		default:
			same = reflect.DeepEqual(b.Interface(), g.Interface())
		}
		if !same {
			t.Errorf("agent.Config.%s dropped/changed by rebuild (base %v, rebuilt %v)", name, b, g)
		}
	}

	if got.SystemPrompt != "new-sp" || got.Model != "new-model" || got.Effort != "low" {
		t.Errorf("overrides not applied: sp=%q model=%q effort=%q", got.SystemPrompt, got.Model, got.Effort)
	}
	if got.InitialMessages != nil {
		t.Errorf("rebuilt agent must start a fresh history, got %d messages", len(got.InitialMessages))
	}
	if got.Guidance != agent.Guidance(freshGuide) {
		t.Error("rebuilt agent must get the fresh Guide (counters are per-conversation)")
	}
	// The base must be untouched: a later rebuild copies it again.
	if len(base.InitialMessages) != 1 || base.SystemPrompt != "x-SystemPrompt" {
		t.Error("rebuildAgentConfig mutated its base")
	}
}

// TestRebuildAgentConfigNilGuidance: $SEEK_GUIDANCE=0 makes guidanceFor
// return nil; the rebuild must then be guidance-free too, not inherit the
// startup Guide.
func TestRebuildAgentConfigNilGuidance(t *testing.T) {
	base := agent.Config{Guidance: guidance.New(), Hooks: hooks.NewRegistry()}
	got := rebuildAgentConfig(base, "", "", "", nil)
	if got.Guidance != nil {
		t.Errorf("Guidance = %v, want nil", got.Guidance)
	}
	if got.Hooks == nil {
		t.Error("Hooks dropped")
	}
}

// TestMainGoHasOneAgentConfigLiteral is the source half of the guard:
// main.go's TUI agent and its /new, /reset rebuild once each carried a
// hand-written agent.Config literal, and the rebuild silently lost Hooks,
// ImageLoader, FileResolver, PrepareMessages and Guidance (c_6bz57e;
// AskTools before that). One literal plus rebuildAgentConfig's copy is
// the fix — a second literal reopens the drift.
func TestMainGoHasOneAgentConfigLiteral(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var sites []string
	ast.Inspect(f, func(n ast.Node) bool {
		if lit, ok := n.(*ast.CompositeLit); ok && isAgentConfigType(lit.Type) {
			sites = append(sites, fset.Position(lit.Pos()).String())
		}
		return true
	})
	if len(sites) != 1 {
		t.Fatalf("main.go has %d agent.Config literals %v, want 1 — derive variants with rebuildAgentConfig", len(sites), sites)
	}
}

func isAgentConfigType(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Config" {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "agent"
}
