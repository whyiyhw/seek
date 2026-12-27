// Package agentsmgr is the only writer of typed-agent definition files; every
// write and delete stays inside the two loader-visible scope directories.
package agentsmgr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/whyiyhw/seek/internal/agenttypes"
	"github.com/whyiyhw/seek/internal/paths"
)

// CreateOptions controls Create; Name and Description are required.
type CreateOptions struct {
	Name        string
	Description string
	Body        string // "" = scaffold a TODO role prompt
	Tools       []string
	Provider    string
	Model       string
	Effort      string
	Workflow    string
	MaxTurns    int

	// Project=true writes <ProjectDir>/.seek/agents/<name>.md; the default is
	// the user scope.
	Project    bool
	ProjectDir string // base for --project (default ".")
	UserDir    string // base for non-project (default ~/.seek/agents/)
}

// CreateResult records what was written.
type CreateResult struct {
	Name string
	Path string // absolute path of the created .md file
}

// Create scaffolds a definition file, round-tripping it through
// agenttypes.Parse before any filesystem work.
func Create(opts CreateOptions) (*CreateResult, error) {
	if opts.Name == "" {
		return nil, errors.New("agentsmgr: create: Name is required")
	}
	if opts.Description == "" {
		return nil, errors.New("agentsmgr: create: Description is required (agent types won't load without it)")
	}
	body := opts.Body
	if strings.TrimSpace(body) == "" {
		body = scaffoldBody(opts.Name)
	}

	data := []byte(serialize(opts.Name, opts.Description, body, opts))
	if _, err := agenttypes.Parse(data, opts.Name, "create"); err != nil {
		return nil, fmt.Errorf("agentsmgr: create: %w", err)
	}

	dir, err := resolveScopeDir(opts)
	if err != nil {
		return nil, err
	}
	target := filepath.Join(dir, opts.Name+".md")
	if rel, err := filepath.Rel(dir, target); err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return nil, fmt.Errorf("agentsmgr: create: target %q escapes scope dir %q", target, dir)
	}

	// Lstat, not Stat: a dangling symlink must count as existing, or WriteFile
	// would write through it.
	if _, err := os.Lstat(target); err == nil {
		return nil, fmt.Errorf("agentsmgr: create: %s already exists (agent types are single files; edit or delete it, there is no --force)", target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("agentsmgr: stat target: %w", err)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("agentsmgr: mkdir %s: %w", dir, err)
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		return nil, fmt.Errorf("agentsmgr: write %s: %w", target, err)
	}
	return &CreateResult{Name: opts.Name, Path: target}, nil
}

// RemoveOptions controls Remove.
type RemoveOptions struct {
	Name    string
	UserDir string // overrides paths.UserAgents() — tests inject

	// Builtins (optional, mirrors skillmgr.Uninstall): when provided,
	// Remove refuses names whose winning definition is a built-in —
	// built-ins live in the binary, not on disk.
	Builtins *agenttypes.Set
}

// RemoveResult records what was deleted.
type RemoveResult struct {
	Name string
	Path string
}

// Remove deletes a user-scope definition only. The name is validated before
// any filesystem call, so "../x" cannot delete a file outside the scope.
func Remove(opts RemoveOptions) (*RemoveResult, error) {
	if opts.Name == "" {
		return nil, errors.New("agentsmgr: remove: Name is required")
	}
	if !agenttypes.ValidName(opts.Name) {
		return nil, fmt.Errorf("agentsmgr: remove: name %q must be kebab-case ([a-z][a-z0-9-]*)", opts.Name)
	}
	if opts.Builtins != nil {
		if def := opts.Builtins.Get(opts.Name); def != nil && def.Origin == agenttypes.OriginBuiltin {
			return nil, fmt.Errorf("agentsmgr: remove: %q is a built-in agent type and cannot be removed", opts.Name)
		}
	}
	dir := opts.UserDir
	if dir == "" {
		p, err := paths.UserAgents()
		if err != nil {
			return nil, fmt.Errorf("agentsmgr: resolve user agents dir: %w", err)
		}
		dir = p
	}
	target := filepath.Join(dir, opts.Name+".md")
	if rel, err := filepath.Rel(dir, target); err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return nil, fmt.Errorf("agentsmgr: remove: target %q escapes scope dir %q", target, dir)
	}
	if err := os.Remove(target); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("agentsmgr: %q not found in %s (project-level agent types are checked in — remove those via git)", opts.Name, dir)
		}
		return nil, fmt.Errorf("agentsmgr: remove %s: %w", target, err)
	}
	return &RemoveResult{Name: opts.Name, Path: target}, nil
}

// resolveScopeDir picks the one directory Create may write into.
// Compare skillmgr.resolveCreateParent: no --into branch here, by
// design (package doc).
func resolveScopeDir(opts CreateOptions) (string, error) {
	if opts.Project {
		base := opts.ProjectDir
		if base == "" {
			base = "."
		}
		abs, err := filepath.Abs(base)
		if err != nil {
			return "", fmt.Errorf("agentsmgr: resolve project dir: %w", err)
		}
		return filepath.Join(abs, ".seek", "agents"), nil
	}
	if opts.UserDir != "" {
		return opts.UserDir, nil
	}
	p, err := paths.UserAgents()
	if err != nil {
		return "", fmt.Errorf("agentsmgr: resolve user agents dir: %w", err)
	}
	return p, nil
}

// serialize renders frontmatter and body; description is flattened and quoted
// so it reads back as a scalar, not a list.
func serialize(name, description, body string, opts CreateOptions) string {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "name: %s\n", name)
	fmt.Fprintf(&b, "description: %s\n", scalarValue(sanitizeLine(description)))
	if len(opts.Tools) > 0 {
		fmt.Fprintf(&b, "tools: [%s]\n", strings.Join(opts.Tools, ", "))
	}
	if opts.Provider != "" {
		fmt.Fprintf(&b, "provider: %s\n", opts.Provider)
	}
	if opts.Model != "" {
		fmt.Fprintf(&b, "model: %s\n", opts.Model)
	}
	if opts.Effort != "" {
		fmt.Fprintf(&b, "effort: %s\n", opts.Effort)
	}
	if opts.Workflow != "" {
		fmt.Fprintf(&b, "workflow: %s\n", opts.Workflow)
	}
	if opts.MaxTurns > 0 {
		fmt.Fprintf(&b, "max_turns: %d\n", opts.MaxTurns)
	}
	b.WriteString("---\n\n")
	b.WriteString(body)
	if !strings.HasSuffix(body, "\n") {
		b.WriteString("\n")
	}
	return b.String()
}

// scaffoldBody is the TODO role prompt written when Create got no
// Body. It parses (non-empty) so the scaffold is immediately loadable
// — the author fills in the role, not the required fields.
func scaffoldBody(name string) string {
	return fmt.Sprintf(`You are a %s subagent.

TODO: describe the role prompt — what this type should do, how it
should work, and how it should report back. This body replaces the
built-in template's role clause, so be specific about the job.
`, name)
}

// sanitizeLine collapses newlines/tabs to spaces so a multi-line
// description can't smuggle extra frontmatter lines into the file.
func sanitizeLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, s)
}

// scalarValue double-quotes a value that would otherwise parse as an
// inline list (leading `[`), letting unquote restore it verbatim.
func scalarValue(s string) string {
	if strings.HasPrefix(s, "[") {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return s
}
