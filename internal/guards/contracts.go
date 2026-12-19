package guards

// This file holds the architecture-contract guards added after the
// 2026-12-19 audit: prose rules in AGENTS.md / docs/agents-detail.md
// that up to then had no mechanical check behind them.
//
// Each guard returns the offending sites as "path:line: message" (or a
// pinned key list) so a test can print them and a fixture test can
// manufacture exactly one violation.

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// relSlash renders a file path relative to root with forward slashes.
func relSlash(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// isExternalImport reports whether an import path belongs to a
// third-party module: its first path element carries a dot (the go
// command's own rule). Stdlib paths and the stdlib's vendored
// golang.org/x/... entries (which begin with "vendor/") are not external
// to pkg/deepseek's dependency contract — the former are stdlib, the
// latter are part of the toolchain, not module requirements.
func isExternalImport(path string) bool {
	if strings.HasPrefix(path, "vendor/") {
		return false
	}
	first, _, _ := strings.Cut(path, "/")
	return strings.Contains(first, ".")
}

// DeepSeekImports checks pkg/deepseek's two architecture rules on its
// production files:
//
//   - it must not import pkg/llm (first-tier vs second-tier split;
//     AGENTS.md "DeepSeek-first, two-tier providers" — before this guard
//     only a grep in CI's layer-lint job enforced it, and the local
//     merge gate runs `go test`, not CI);
//   - Stdlib first: zero external dependencies; pkg/retry is the one
//     in-module sibling it may import.
//
// scanned is the number of production files inspected so a caller can
// prove the guard did not go vacuously green over an empty walk.
func DeepSeekImports(root, mod string) (viol []string, scanned int, err error) {
	err = walkGoFiles(root, []string{"pkg/deepseek"}, false, func(path string, f *ast.File, _ *token.FileSet) {
		scanned++
		rel := relSlash(root, path)
		for _, imp := range f.Imports {
			ip, uerr := strconv.Unquote(imp.Path.Value)
			if uerr != nil {
				continue
			}
			switch {
			case ip == mod+"/pkg/llm" || strings.HasPrefix(ip, mod+"/pkg/llm/"):
				viol = append(viol, fmt.Sprintf("%s: imports %s — pkg/deepseek is the first-tier client and must not import the second-tier llm interface", rel, ip))
			case strings.HasPrefix(ip, mod+"/"):
				if ip != mod+"/pkg/retry" {
					viol = append(viol, fmt.Sprintf("%s: imports in-module %s — pkg/deepseek may import only pkg/retry besides the stdlib", rel, ip))
				}
			case isExternalImport(ip):
				viol = append(viol, fmt.Sprintf("%s: imports %s — pkg/deepseek has zero external dependencies (Stdlib first)", rel, ip))
			}
		}
	})
	sort.Strings(viol)
	return viol, scanned, err
}

// userTreeWriters is the sanctioned-writer allowlist for the home-rooted
// user-state trees (AGENTS.md Architecture: "Only skillmgr and
// skillstats may write under ~/.seek/skills/"; "only internal/agentsmgr
// may write under ~/.seek/agents/"). Keys are slash-separated package
// directories relative to the module root.
var (
	userSkillWriters = map[string]bool{
		"internal/skillmgr":   true, // install / update / drafts
		"internal/skillstats": true, // call-stats JSONL
	}
	userAgentWriters = map[string]bool{
		"internal/agentsmgr": true, // agents create / remove
	}
)

// mutationCallNames are the os / io/ioutil entry points that create,
// modify or delete filesystem entries.
var mutationCallNames = map[string]bool{
	"WriteFile": true, "MkdirAll": true, "Mkdir": true, "Create": true,
	"CreateTemp": true, "OpenFile": true, "Remove": true, "RemoveAll": true,
	"Rename": true, "Chmod": true, "Chtimes": true, "Truncate": true,
	"Symlink": true, "Link": true,
}

// UserTreeWrites reports production files that reach a home-rooted
// user-state path helper (paths.UserSkills / paths.UserSkillStats /
// paths.UserAgents) AND contain a filesystem mutation, unless the file's
// package is on the sanctioned-writer allowlist for that helper.
//
// The loader packages (internal/skill, internal/agenttypes) and the read
// surfaces (skillcli, tui, cmd) must stay read-only: they may resolve the
// path to READ, but writing there is the managers' job. Before this guard
// the rule lived only in prose; agenttypes has a behavioural no-write
// test, the skill side had none at the package boundary.
//
// scanned counts production files that reference a paths.User* helper at
// all (read-only ones included) — the guard-of-the-guard number.
func UserTreeWrites(root, mod string, dirs []string) (viol []string, scanned int, err error) {
	const pathsPkg = "/internal/paths"
	err = walkGoFiles(root, dirs, false, func(path string, f *ast.File, _ *token.FileSet) {
		// local import identifier -> import path
		imports := map[string]string{}
		for _, imp := range f.Imports {
			ip, e := strconv.Unquote(imp.Path.Value)
			if e != nil {
				continue
			}
			name := filepath.Base(ip)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			imports[name] = ip
		}
		var skillRef, agentRef, mutates bool
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			ip := imports[id.Name]
			switch {
			case ip == mod+pathsPkg:
				switch sel.Sel.Name {
				case "UserSkills", "UserSkillStats":
					skillRef = true
				case "UserAgents":
					agentRef = true
				}
			case ip == "os" || ip == "io/ioutil":
				if mutationCallNames[sel.Sel.Name] {
					mutates = true
				}
			case ip == mod+"/internal/atomicfile":
				if sel.Sel.Name == "Write" || sel.Sel.Name == "WriteFunc" {
					mutates = true
				}
			}
			return true
		})
		if !skillRef && !agentRef {
			return
		}
		scanned++
		rel := relSlash(root, path)
		pkg := filepath.ToSlash(filepath.Dir(rel))
		if !mutates {
			return
		}
		if skillRef && !userSkillWriters[pkg] {
			viol = append(viol, fmt.Sprintf("%s: references paths.UserSkills/UserSkillStats and mutates the filesystem — only internal/skillmgr and internal/skillstats may write under ~/.seek/skills/", rel))
		}
		if agentRef && !userAgentWriters[pkg] {
			viol = append(viol, fmt.Sprintf("%s: references paths.UserAgents and mutates the filesystem — only internal/agentsmgr may write under ~/.seek/agents/", rel))
		}
	})
	sort.Strings(viol)
	return viol, scanned, err
}

// DisplayReads lists every `x.Display.<Field>` read in the permission
// package's production files as "<enclosing func>.<Field>", sorted and
// unique.
//
// Action.Display is documented as render-only data that Check never
// gates on. The code does not fully match that today: the two gate
// helpers read identity fields to validate them and to name the action
// in the denial text. The caller pins the accepted set (both ways), so
// a NEW field read inside the permission package fails until a human
// decides whether it is a gating fact or render data. `vm.Display{...}`
// composite literals and value copies are not reads.
func DisplayReads(root string) ([]string, error) {
	seen := map[string]bool{}
	err := walkGoFiles(root, []string{"internal/permission"}, false, func(_ string, f *ast.File, _ *token.FileSet) {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			name := fn.Name.Name
			if fn.Recv != nil && len(fn.Recv.List) > 0 {
				name = recvTypeName(fn.Recv.List[0].Type) + "." + name
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				inner, ok := sel.X.(*ast.SelectorExpr)
				if !ok || inner.Sel.Name != "Display" {
					return true
				}
				seen[name+"."+sel.Sel.Name] = true
				return true
			})
		}
	})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

// recvTypeName renders a receiver type expression's base name.
func recvTypeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return recvTypeName(t.X)
	case *ast.IndexExpr:
		return recvTypeName(t.X)
	}
	return "?"
}

// capabilityDeclNames are the exported declaration names that look like
// per-model capability tables. AGENTS.md: model capabilities live in
// internal/modelcap, never in a provider package — this used to be
// deepseek.IsVisionModel, a one-id allow-list that made every second-
// tier lane silently answer "no vision".
var capabilityDeclNames = map[string]bool{
	"Vision": true, "Files": true,
	"IsVisionModel": true, "IsFilesModel": true,
	"SupportsVision": true, "SupportsFiles": true,
	"IsVision": true, "IsFiles": true,
}

// CapabilityDeclViolations reports package-level declarations outside
// internal/modelcap whose name is one of the capability authorities
// (funcs, types, vars, consts). internal/modelcap is skipped by path.
func CapabilityDeclViolations(root string, dirs []string) (viol []string, scanned int, err error) {
	err = walkGoFiles(root, dirs, false, func(path string, f *ast.File, fset *token.FileSet) {
		rel := relSlash(root, path)
		if strings.HasPrefix(rel, "internal/modelcap/") {
			return
		}
		scanned++
		at := func(pos token.Pos, what string) {
			line := fset.Position(pos).Line
			viol = append(viol, fmt.Sprintf("%s:%d: declares %s — per-model capability authority lives in internal/modelcap, never in a provider package", rel, line, what))
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && capabilityDeclNames[d.Name.Name] {
					at(d.Pos(), d.Name.Name)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if capabilityDeclNames[s.Name.Name] {
							at(s.Pos(), s.Name.Name)
						}
					case *ast.ValueSpec:
						for _, n := range s.Names {
							if capabilityDeclNames[n.Name] {
								at(n.Pos(), n.Name)
							}
						}
					}
				}
			}
		}
	})
	sort.Strings(viol)
	return viol, scanned, err
}
