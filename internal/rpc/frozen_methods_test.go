package rpc

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"testing"
)

// frozenMethodsPinned is the stdio `--rpc` surface: three methods, frozen.
//
// AGENTS.md Architecture: "`--rpc` stdio's three methods are a frozen
// legacy surface — never add methods." Until this test the only thing
// holding that line was a comment in server.go and registry.go — a new
// `case "agent/foo":` in dispatch would have shipped green. Data-plane
// methods belong in the Registry (serve POST /rpc); stdio never adopts it.
var frozenMethodsPinned = []string{
	"agent/info",
	"agent/prompt",
	"session/list",
}

// dispatchMethods reads the string-literal cases of Server.dispatch's
// switch in server.go. It parses SOURCE rather than exercising the server
// so a newly added branch is caught even if it needs configuration the
// tests do not provide.
func dispatchMethods(t *testing.T, dir string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filepath.Join(dir, "server.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	found := false
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "dispatch" || fn.Recv == nil {
			continue
		}
		found = true
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			for _, st := range sw.Body.List {
				cc, ok := st.(*ast.CaseClause)
				if !ok {
					continue
				}
				for _, e := range cc.List {
					lit, ok := e.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						out = append(out, "<non-literal>")
						continue
					}
					s, err := strconv.Unquote(lit.Value)
					if err != nil {
						out = append(out, "<unquote-error>")
						continue
					}
					out = append(out, s)
				}
			}
			return true
		})
	}
	if !found {
		t.Fatal("Server.dispatch not found in server.go — the pin needs updating, not deleting")
	}
	sort.Strings(out)
	return out
}

func TestFrozenStdioMethods(t *testing.T) {
	got := dispatchMethods(t, ".")
	if !reflect.DeepEqual(got, frozenMethodsPinned) {
		t.Errorf("stdio --rpc dispatch methods = %v, pinned %v — the stdio surface is frozen at three methods; put new read-only data-plane methods in the Registry (serve /rpc), never here", got, frozenMethodsPinned)
	}
}

// TestFrozenStdioMethods_CatchesAddedCase is the fixture half: a switch
// with an extra case must be reported by the same parser.
func TestFrozenStdioMethods_CatchesAddedCase(t *testing.T) {
	dir := t.TempDir()
	src := `package rpc

func (s *Server) dispatch(method string) {
	switch method {
	case "agent/prompt":
	case "agent/info":
	case "session/list":
	case "agent/extra":
	}
}
`
	if err := os.WriteFile(filepath.Join(dir, "server.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got := dispatchMethods(t, dir)
	if len(got) != 4 {
		t.Fatalf("dispatchMethods = %v, want 4 entries (parser missed the extra case)", got)
	}
	if reflect.DeepEqual(got, frozenMethodsPinned) {
		t.Error("an extra case compared equal to the pin")
	}
}
