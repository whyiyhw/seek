// Package guards turns repo-wide conventions that used to live only in
// prose into mechanically checkable predicates.
//
// Each guard answers one question about the CURRENT tree and returns a
// list of violations (nil == clean). The tests in this package run them
// against the real repository (must be clean) and against synthesised
// fixture trees that manufacture exactly one violation (must be caught) —
// so a guard that silently stops detecting anything fails loudly.
//
// The four guards, and the prose rule each replaces:
//
//   - KernelEdges: the kernel must not import non-kernel packages
//     (scripts/kernel-packages.txt admission rule, docs/prd/v8.md §3).
//     scripts/kernel-deps.sh reports this advisory-only (exit code stays
//     0 by design), so nothing ever went red when an edge appeared. The
//     accepted inversions are pinned by the CALLER (see kernelEdgesPinned
//     in guards_test.go), so both a NEW edge and a STALE pin fail.
//
//   - SchemaShapeViolations: every Tool.Schema() must return a
//     package-level constant or a struct field — never a call or literal.
//     Rebuilding the bytes per call breaks DeepSeek's prefix cache
//     (PRD §4.8.1); the per-tool idempotency tests only cover tools that
//     already exist, this covers the one being added.
//
//   - HomeIsolationCheck: a test that reaches a home-rooted
//     internal/paths helper must pin SEEK_HOME, or it writes into the
//     real ~/.seek (docs/pitfalls/testing/ "A test that builds a project
//     asset store writes into the real ~/.seek unless SEEK_HOME is set").
//
//   - ToolNames: every tool a built-in typed agent lists must still be
//     declared somewhere (the check lives in toolnames_test.go, which owns
//     the agenttypes import). Template.Filter intersects whitelists with
//     the live registry SILENTLY, so retiring a listed tool narrowed
//     explore/plan without a sound (docs/pitfalls/typed-agents-orchestration/
//     "Retiring a tool silently narrows the built-in agent whitelists").
//
// contracts.go adds five architecture-contract guards with the same
// shape (2026-12-19 audit of prose rules that had no mechanical check):
//
//   - DeepSeekImports: pkg/deepseek must not import pkg/llm (only CI's
//     layer-lint grepped for it) and stays stdlib-only + pkg/retry.
//   - UserTreeWrites: only skillmgr/skillstats may mutate under
//     ~/.seek/skills/ and only agentsmgr under ~/.seek/agents/.
//   - DisplayReads: pins the Action.Display fields the permission gates
//     actually read (the rest is render-only).
//   - CapabilityDeclViolations: per-model capability authorities live in
//     internal/modelcap, never in a provider package.
//   - SchemaMaximaViolations: every tool-schema integer property carries
//     `maximum` and every array `maxItems`.
//
// Deliberately no panic/exit: guards return violations so a test can
// print the full, actionable list instead of dying on the first one.
package guards

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ModulePath reads the `module` line out of <root>/go.mod.
func ModulePath(root string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(line, "module "); ok {
			if mod := strings.TrimSpace(after); mod != "" {
				return mod, nil
			}
		}
	}
	return "", fmt.Errorf("%s: no `module` directive", filepath.Join(root, "go.mod"))
}

// ReadKernelPackages parses the kernel package list: one module-relative
// path per line, '#' comments and blank lines ignored, './' and trailing
// '/' tolerated (same grammar scripts/kernel-deps.sh applies).
func ReadKernelPackages(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), "./"), "/")
		if line != "" {
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: kernel list is empty", path)
	}
	return out, nil
}

// KernelEdges returns every in-module "kernel -> non-kernel" import edge
// as "from -> to" (module-relative, one entry per pair, sorted).
//
// targets are "goos/goarch" pairs (e.g. "linux/amd64"): the guard scans the
// release matrix rather than the host, for two reasons. (a) It parses
// production files directly instead of asking `go list`, so there is no
// toolchain spawn and this runs inside `go test` cheaply. (b) `go list` and
// scripts/kernel-deps.sh only ever see the host's GOOS/GOARCH, so an edge
// declared in a `_windows.go` or `_amd64.go` file is invisible from a
// darwin/arm64 checkout — every target whose files the toolchain would
// compile has to be scanned, or the gate silently covers half the tree.
//
// _test.go imports are excluded on purpose: kernel tests borrowing
// non-kernel helpers is explicitly out of scope in kernel-deps.sh.
func KernelEdges(root, mod string, kernels, targets []string) ([]string, error) {
	kernelSet := make(map[string]bool, len(kernels))
	for _, k := range kernels {
		kernelSet[k] = true
	}
	seen := map[string]bool{}
	var edges []string
	fset := token.NewFileSet()
	for _, target := range targets {
		ctxt := build.Default
		goos, goarch, ok := strings.Cut(target, "/")
		if !ok || goos == "" || goarch == "" {
			return nil, fmt.Errorf("target %q is not a goos/goarch pair", target)
		}
		ctxt.GOOS, ctxt.GOARCH = goos, goarch
		// CgoEnabled is derived from the host environment at init; pinning it
		// keeps a `//go:build cgo` kernel file's imports visible regardless of
		// where the test runs (a host-dependent edge set would make the gate
		// flaky across CI runners).
		ctxt.CgoEnabled = true
		for _, from := range kernels {
			dir := filepath.Join(root, filepath.FromSlash(from))
			ents, err := os.ReadDir(dir)
			if err != nil {
				return nil, fmt.Errorf("kernel package %s: %w (renamed without updating the kernel list?)", from, err)
			}
			for _, ent := range ents {
				name := ent.Name()
				if ent.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
					continue
				}
				// MatchFile applies the same //go:build + _GOOS/_GOARCH
				// constraints the toolchain would for this target.
				ok, err := ctxt.MatchFile(dir, name)
				if err != nil || !ok {
					continue
				}
				f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ImportsOnly)
				if err != nil {
					return nil, fmt.Errorf("parse %s/%s: %w", from, name, err)
				}
				for _, imp := range f.Imports {
					ip, err := strconv.Unquote(imp.Path.Value)
					if err != nil || !strings.HasPrefix(ip, mod+"/") {
						continue
					}
					to := strings.TrimPrefix(ip, mod+"/")
					if to == from || kernelSet[to] {
						continue
					}
					if edge := from + " -> " + to; !seen[edge] {
						seen[edge] = true
						edges = append(edges, edge)
					}
				}
			}
		}
	}
	sort.Strings(edges)
	return edges, nil
}

// walkGoFiles parses every .go file under root/dirs and hands each to fn.
// testFiles selects _test.go (true) or production files (false) — the two
// guard kinds look at opposite halves of the tree.
func walkGoFiles(root string, dirs []string, testFiles bool, fn func(path string, f *ast.File, fset *token.FileSet)) error {
	fset := token.NewFileSet()
	for _, rel := range dirs {
		base := filepath.Join(root, filepath.FromSlash(rel))
		err := filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") != testFiles {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			fn(path, f, fset)
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// schemaMethods walks dirs and reports each declared `Schema()` method via
// fn (nil fn = count only). Shared so the shape guard and the
// "did it scan anything" counter can never disagree about which methods
// exist.
func schemaMethods(root string, dirs []string, fn func(f *ast.File, decl *ast.FuncDecl, fset *token.FileSet)) (int, error) {
	n := 0
	err := walkGoFiles(root, dirs, false, func(_ string, f *ast.File, fset *token.FileSet) {
		for _, decl := range f.Decls {
			m, ok := decl.(*ast.FuncDecl)
			if !ok || m.Recv == nil || m.Name.Name != "Schema" {
				continue
			}
			n++
			if fn != nil {
				fn(f, m, fset)
			}
		}
	})
	return n, err
}

// SchemaShapeViolations reports Tool.Schema() implementations whose body
// is anything other than a single `return <package-level value | struct
// field>`.
//
// The prefix-cache contract (internal/tools doc, PRD §4.8.1) needs byte
// stability across turns. A Schema() that calls a builder or returns a
// literal recomputes the bytes at each call site's mercy and is the shape
// that historically drifted; returning a package-level value makes
// stability a property of the declaration, not of discipline.
//
// _test.go files are skipped so fixture stubs that legitimately inline a
// one-line schema do not trip the guard.
func SchemaShapeViolations(root string, dirs []string) ([]string, error) {
	var out []string
	_, err := schemaMethods(root, dirs, func(_ *ast.File, fn *ast.FuncDecl, fset *token.FileSet) {
		pos := fset.Position(fn.Pos())
		if fn.Body == nil || len(fn.Body.List) != 1 {
			n := 0
			if fn.Body != nil {
				n = len(fn.Body.List)
			}
			out = append(out, fmt.Sprintf("%s: Schema() body has %d statements, want exactly one `return <const|field>` (schemas must not be rebuilt per call)", pos, n))
			return
		}
		rs, ok := fn.Body.List[0].(*ast.ReturnStmt)
		if !ok || len(rs.Results) != 1 {
			out = append(out, fmt.Sprintf("%s: Schema() body is not a single-value return", pos))
			return
		}
		switch rs.Results[0].(type) {
		case *ast.Ident, *ast.SelectorExpr:
			// package-level schema value, or a field copied at construction
			// time (struct value type) — both stable.
		default:
			out = append(out, fmt.Sprintf("%s: Schema() returns a computed expression (%s), not a package-level value or struct field — wire bytes would be rebuilt per call and the prefix cache would collapse",
				pos, exprKind(rs.Results[0])))
		}
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// CountSchemaMethods returns how many `func (recv) Schema()` declarations
// live under the given directories (test files excluded). Tests use it to
// prove the schema guard inspects a non-empty set — "no violations" is
// meaningless if nothing was scanned.
func CountSchemaMethods(root string, dirs []string) (int, error) {
	return schemaMethods(root, dirs, nil)
}

func exprKind(e ast.Expr) string {
	switch e.(type) {
	case *ast.CallExpr:
		return "call"
	case *ast.CompositeLit:
		return "literal"
	case *ast.BasicLit:
		return "string literal"
	case *ast.UnaryExpr:
		return "unary expr"
	case *ast.BinaryExpr:
		return "binary expr"
	}
	return fmt.Sprintf("%T", e)
}

// homeHelpers are the internal/paths entry points that resolve under
// ~/.seek (i.e. that read $SEEK_HOME or fall back to the real user home).
// path-const-only helpers (ProjectHooksToml) are deliberately absent —
// they never touch the home root.
var homeHelpers = map[string]bool{
	"Home": true, "Sessions": true, "MCPConfig": true, "Cache": true,
	"UserSkills": true, "UserSkillStats": true, "UserAgents": true,
	"Projects": true, "ProjectDir": true, "ProjectPlans": true,
	"ProjectAssets": true, "Soul": true, "ProjectSessionDir": true,
	"SessionCheckpointDir": true, "SubagentsIndex": true,
	"SubagentSessionDir": true, "CronDir": true, "CronJobs": true,
	"CronTickLock": true, "CronRuns": true, "CronEnv": true,
	"CronTriggers": true, "TasksDir": true, "ServeDir": true,
	"AutopilotDir": true, "AutopilotReports": true, "UserKeybindings": true,
	"TrustedProjectsJSON": true, "HooksAuditLog": true, "UITraceLog": true,
}

// HomeIsolationReport is one HomeIsolationCheck run's outcome.
type HomeIsolationReport struct {
	// Violations are the leaking test functions, "pkg: TestName — why".
	Violations []string
	// Reaching is how many test functions in the module reach a home-rooted
	// helper; Isolated how many of those also pin SEEK_HOME. Both exist so a
	// caller can prove the check is not vacuously green — a broken matcher
	// reports zero violations over zero inspected tests, which looks exactly
	// like a clean tree.
	Reaching, Isolated int
}

// HomeIsolationCheck reports test/benchmark/fuzz functions that reach a
// home-rooted paths helper without also pinning SEEK_HOME somewhere on the
// same call path.
//
// The scope is deliberately per-package: helper functions in THIS package's
// test files are followed transitively (a shared fixture like newTestWeb or
// withSeekHome is exactly how the original leak travelled — the helper's
// hidden requirement does not appear in the failing test's body).
// Cross-package helpers are out of reach for a static check; the
// per-package rule still covers the recurrence the pitfall documents.
//
// internal/paths is exempt: it DEFINES Home(), and its tests must exercise
// the no-override default. Its tests are still counted in Reaching/Isolated
// — they are the densest population of home-reaching call sites.
func HomeIsolationCheck(root, mod string) (HomeIsolationReport, error) {
	var rep HomeIsolationReport
	dirs, err := testDirs(root)
	if err != nil {
		return rep, err
	}
	pathsImport := mod + "/internal/paths"
	pathsDir := filepath.Join(root, "internal", "paths")
	fset := token.NewFileSet()
	for _, dir := range dirs {
		exempt := filepath.Clean(dir) == filepath.Clean(pathsDir)
		ents, err := os.ReadDir(dir)
		if err != nil {
			return rep, err
		}
		rel, _ := filepath.Rel(root, dir)
		for _, pkgName := range testPackageClauses(fset, dir, ents) {
			funcs, err := collectTestFuncs(fset, dir, ents, pkgName, pathsImport)
			if err != nil {
				return rep, err
			}
			for _, name := range sortedTestFuncs(funcs) {
				if !reaches(funcs, name, func(f *testFunc) bool { return f.home }, 0) {
					continue
				}
				rep.Reaching++
				if reaches(funcs, name, func(f *testFunc) bool { return f.seekHome }, 0) {
					rep.Isolated++
					continue
				}
				if exempt {
					continue
				}
				rep.Violations = append(rep.Violations, fmt.Sprintf("%s: %s reaches a home-rooted paths helper without pinning SEEK_HOME — it would read/write the real ~/.seek", rel, name))
			}
		}
	}
	sort.Strings(rep.Violations)
	return rep, nil
}

// testDirs lists every directory under root that holds *_test.go files,
// skipping trees that are not part of the module's own test surface.
func testDirs(root string) ([]string, error) {
	var dirs []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // unreadable subtree: not our problem
		}
		if !info.IsDir() {
			return nil
		}
		switch info.Name() {
		case ".git", "testdata", "vendor", "node_modules", "out", ".seek":
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		if rel == "." {
			return nil
		}
		first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		switch first {
		case "docs", "eval", "scripts", "examples", "deploy":
			return filepath.SkipDir
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), "_test.go") {
				dirs = append(dirs, path)
				break
			}
		}
		return nil
	})
	return dirs, err
}

func testPackageClauses(fset *token.FileSet, dir string, ents []os.DirEntry) []string {
	var names []string
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.PackageClauseOnly)
		if err != nil {
			continue
		}
		names = append(names, f.Name.Name)
	}
	sort.Strings(names)
	out := names[:0]
	for i, n := range names {
		if i > 0 && n == names[i-1] {
			continue
		}
		out = append(out, n)
	}
	return out
}

type testFunc struct {
	home     bool
	seekHome bool
	calls    []string // unqualified identifier = same-package call; ".x" = method call
}

// collectTestFuncs folds the test files of one package clause into a
// call graph: which funcs reach a home helper / pin SEEK_HOME, and which
// same-package funcs they call.
func collectTestFuncs(fset *token.FileSet, dir string, ents []os.DirEntry, pkgName, pathsImport string) (map[string]*testFunc, error) {
	funcs := map[string]*testFunc{}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return nil, err
		}
		if f.Name.Name != pkgName {
			continue
		}
		alias, dotImported, imported := pathsAlias(f.Imports, pathsImport)
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || fn.Recv != nil || fn.Name.Name == "init" {
				continue
			}
			info := funcs[fn.Name.Name]
			if info == nil {
				info = &testFunc{}
				funcs[fn.Name.Name] = info
			}
			recordCalls(info, fn.Body, alias, dotImported && imported)
		}
	}
	return funcs, nil
}

// pathsAlias reports how a test file refers to internal/paths: the local
// identifier ("paths" for a plain import, the alias otherwise), and
// dotImported when the import is a dot-import — bare identifiers then
// resolve to the helpers. imported=false means the file never mentions the
// package, so a same-named bare call is some other function and must NOT
// be counted as a home reach.
func pathsAlias(imports []*ast.ImportSpec, pathsImport string) (alias string, dotImported, imported bool) {
	for _, imp := range imports {
		ip, err := strconv.Unquote(imp.Path.Value)
		if err != nil || ip != pathsImport {
			continue
		}
		if imp.Name == nil {
			return "paths", false, true
		}
		if imp.Name.Name == "." {
			return "", true, true
		}
		return imp.Name.Name, false, true
	}
	return "", false, false
}

func recordCalls(info *testFunc, body *ast.BlockStmt, alias string, dotImport bool) {
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch fn := call.Fun.(type) {
		case *ast.Ident:
			// Bare identifier: a same-package function, or — in a file that
			// dot-imports internal/paths — one of its helpers.
			if dotImport && homeHelpers[fn.Name] {
				info.home = true
			}
			info.calls = append(info.calls, fn.Name)
			if fn.Name == "Setenv" || fn.Name == "Unsetenv" {
				info.seekHome = info.seekHome || mentionsSeekHome(call.Args)
			}
		case *ast.SelectorExpr:
			info.calls = append(info.calls, "."+fn.Sel.Name)
			if alias != "" {
				if id, ok := fn.X.(*ast.Ident); ok && id.Name == alias && homeHelpers[fn.Sel.Name] {
					info.home = true
				}
			}
			if fn.Sel.Name == "Setenv" || fn.Sel.Name == "Unsetenv" || fn.Sel.Name == "LookupEnv" {
				info.seekHome = info.seekHome || mentionsSeekHome(call.Args)
			}
		}
		return true
	})
}

func mentionsSeekHome(args []ast.Expr) bool {
	for _, a := range args {
		switch v := a.(type) {
		case *ast.BasicLit:
			if s, err := strconv.Unquote(v.Value); err == nil && s == "SEEK_HOME" {
				return true
			}
		case *ast.Ident:
			// paths.envHome / a local const named envHome.
			if v.Name == "envHome" {
				return true
			}
		}
	}
	return false
}

// reaches walks the same-package call graph (bounded depth) asking
// whether any function on the path satisfies pred.
func reaches(funcs map[string]*testFunc, name string, pred func(*testFunc) bool, depth int) bool {
	if depth > 6 {
		return false
	}
	f := funcs[name]
	if f == nil {
		return false
	}
	if pred(f) {
		return true
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, ".") || c == name {
			continue
		}
		if reaches(funcs, c, pred, depth+1) {
			return true
		}
	}
	return false
}

func sortedTestFuncs(funcs map[string]*testFunc) []string {
	var names []string
	for name := range funcs {
		if strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Benchmark") || strings.HasPrefix(name, "Fuzz") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// ToolNameReport is one ToolNames scan.
type ToolNameReport struct {
	// Names maps each statically known tool name to the "file:line" of
	// the Name() method declaring it.
	Names map[string]string
	// Dynamic lists "file:line" of Name() methods whose result is not a
	// string literal or a same-package string const/var (the MCP bridge
	// returns a per-server field). Callers pin this set, so a new
	// unresolvable shape fails loudly instead of silently shrinking Names.
	Dynamic []string
}

// ToolNames collects the tool names declared under dirs by scanning every
// production `func (recv) Name() <T> { return X }`, X being a string
// literal or a package-level string const/var of the same package.
//
// Build constraints are deliberately ignored (every file is parsed), so a
// tool compiled only under some tag, or registered only when config
// enables it (web_search), still counts as existing — those are
// legitimately conditional and Filter's silent intersection is right for
// them. What this catches is a name no code declares at all.
func ToolNames(root string, dirs []string) (ToolNameReport, error) {
	rep := ToolNameReport{Names: map[string]string{}}
	consts := map[string]map[string]string{} // pkg dir -> ident -> value
	type nameRet struct {
		dir, at string
		expr    ast.Expr
	}
	var rets []nameRet
	err := walkGoFiles(root, dirs, false, func(path string, f *ast.File, fset *token.FileSet) {
		dir := filepath.Dir(path)
		if consts[dir] == nil {
			consts[dir] = map[string]string{}
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok || len(vs.Names) != len(vs.Values) {
						continue
					}
					for i, id := range vs.Names {
						if s, ok := stringLit(vs.Values[i]); ok {
							consts[dir][id.Name] = s
						}
					}
				}
			case *ast.FuncDecl:
				if d.Recv == nil || d.Name.Name != "Name" || d.Type.Params.NumFields() != 0 || d.Body == nil {
					continue
				}
				pos := fset.Position(d.Pos())
				rel, _ := filepath.Rel(root, pos.Filename)
				r := nameRet{dir: dir, at: fmt.Sprintf("%s:%d", filepath.ToSlash(rel), pos.Line)}
				if len(d.Body.List) == 1 {
					if rs, ok := d.Body.List[0].(*ast.ReturnStmt); ok && len(rs.Results) == 1 {
						r.expr = rs.Results[0]
					}
				}
				rets = append(rets, r)
			}
		}
	})
	if err != nil {
		return rep, err
	}
	for _, r := range rets {
		name, ok := stringLit(r.expr)
		if id, isIdent := r.expr.(*ast.Ident); isIdent {
			name, ok = consts[r.dir][id.Name]
		}
		if !ok {
			rep.Dynamic = append(rep.Dynamic, r.at)
			continue
		}
		rep.Names[name] = r.at
	}
	sort.Strings(rep.Dynamic)
	return rep, nil
}

func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

// CallSites lists every production call of a method or function named
// name under root/dirs as "<slash path>:<enclosing func>", sorted. A call
// outside any function (a package-level var initialiser) reports "-".
// Selector calls (x.name(...)) and plain calls (name(...)) both count —
// the guards that use this pin WHERE something may be invoked, and a
// receiver's type is beside the point for that.
func CallSites(root string, dirs []string, name string) ([]string, error) {
	var sites []string
	err := walkGoFiles(root, dirs, false, func(path string, f *ast.File, _ *token.FileSet) {
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		for _, decl := range f.Decls {
			encl := "-"
			if fd, ok := decl.(*ast.FuncDecl); ok {
				encl = fd.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch fn := call.Fun.(type) {
				case *ast.SelectorExpr:
					if fn.Sel.Name == name {
						sites = append(sites, rel+":"+encl)
					}
				case *ast.Ident:
					if fn.Name == name {
						sites = append(sites, rel+":"+encl)
					}
				}
				return true
			})
		}
	})
	sort.Strings(sites)
	return sites, err
}
