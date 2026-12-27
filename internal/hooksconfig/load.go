package hooksconfig

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// TrustPrompt asks whether to trust a project's hooks.toml: true records the
// sha, false drops project hooks for this session only.
type TrustPrompt interface {
	AskTrustHooks(req TrustRequest) bool
}

type TrustRequest struct {
	ProjectPath string
	HookCount   int
	Events      []string // unique events touched, e.g. ["pre_tool", "post_tool"]
	Names       []string // hook names in declaration order
	// DenyRules lists the file's [deny] rules by label (DenyRule.String),
	// so the user sees what the project would forbid before approving —
	// a file carrying only [deny] has HookCount 0 and Names empty.
	DenyRules []string
	SHA256    string // hex; the value that will be saved on Approve
	Path      string // absolute path to hooks.toml for "show me the file" UX
}

// Gate loads and merges both hooks files. Project hooks are included only if
// their sha256 is trusted or the user approves; the user file has no gate.
func Gate(userPath, projectPath, projectAbsDir string, store *TrustStore, prompt TrustPrompt, syntax SyntaxChecker) (Config, []string) {
	var warnings []string

	user, err := Load(userPath, SourceUser)
	if err != nil {
		warnings = append(warnings, fmt.Sprintf("hooks: user file %s: %v", userPath, err))
		// continue with empty user config
		user = Config{}
	}

	project, projectWarnings, projectAllowed := loadProjectGated(projectPath, projectAbsDir, store, prompt)
	warnings = append(warnings, projectWarnings...)
	if !projectAllowed {
		project = Config{}
	}

	merged := Merge(project, user)

	if err := Validate(merged); err != nil {
		warnings = append(warnings, fmt.Sprintf("hooks: %v", err))
		// Drop malformed entries individually so the rest still load.
		merged = dropMalformed(merged)
	}

	if !merged.IsEmpty() {
		warnings = append(warnings, StaticCheck(&merged, syntax)...)
	}

	return merged, warnings
}

func loadProjectGated(projectPath, projectAbsDir string, store *TrustStore, prompt TrustPrompt) (Config, []string, bool) {
	if projectPath == "" {
		return Config{}, nil, true
	}
	// Read the bytes and sha them before anything else: no `bash` may run
	// before the user approves.
	body, err := os.ReadFile(projectPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, nil, true
		}
		return Config{}, []string{fmt.Sprintf("hooks: project file %s: %v", projectPath, err)}, true
	}
	sha := Sha256Hex(body)

	if store == nil {
		// Defensive: without a store we have no way to remember
		// approval. Skip project hooks rather than re-prompt every
		// command.
		return Config{}, []string{"hooks: trust store unavailable; project hooks disabled"}, false
	}
	if !store.IsTrusted(projectAbsDir, sha) {
		// Need to ask. If no prompt available (non-interactive
		// launches: -p / piped stdin), refuse with a clear note.
		if prompt == nil {
			return Config{}, []string{fmt.Sprintf(
				"hooks: project hooks at %s are untrusted (no interactive prompt available — run `seek hooks trust` in TUI to approve)",
				projectPath)}, false
		}
		// Decode just enough to produce a summary, but DO NOT shell
		// out yet — the toml parse is byte-level safe per BurntSushi/toml.
		preview, decodeErr := DecodeBytes(body, SourceProject)
		if decodeErr != nil {
			return Config{}, []string{fmt.Sprintf("hooks: project file %s parse: %v", projectPath, decodeErr)}, false
		}
		req := buildTrustRequest(projectAbsDir, projectPath, sha, preview)
		ok := prompt.AskTrustHooks(req)
		if !ok {
			return Config{}, []string{fmt.Sprintf("hooks: project hooks at %s declined (use `seek hooks trust --reset` to clear)", projectPath)}, false
		}
		if err := store.Approve(projectAbsDir, sha, time.Now().UTC().Format(time.RFC3339)); err != nil {
			return Config{}, []string{fmt.Sprintf("hooks: trust save: %v", err)}, true
		}
	}

	cfg, err := DecodeBytes(body, SourceProject)
	if err != nil {
		return Config{}, []string{fmt.Sprintf("hooks: project file %s: %v", projectPath, err)}, true
	}
	return cfg, nil, true
}

func buildTrustRequest(projectAbsDir, path, sha string, cfg Config) TrustRequest {
	all := cfg.All()
	req := TrustRequest{
		ProjectPath: projectAbsDir,
		HookCount:   len(all),
		SHA256:      sha,
		Path:        path,
	}
	seenEvent := map[string]bool{}
	for _, h := range all {
		if !seenEvent[h.Event] {
			req.Events = append(req.Events, h.Event)
			seenEvent[h.Event] = true
		}
		req.Names = append(req.Names, h.Name)
	}
	for _, r := range cfg.Deny.Rules() {
		req.DenyRules = append(req.DenyRules, r.String())
	}
	return req
}

func dropMalformed(c Config) Config {
	drop := func(h []Hook) []Hook {
		out := make([]Hook, 0, len(h))
		for _, e := range h {
			if e.Name == "" || e.Command == "" {
				continue
			}
			out = append(out, e)
		}
		return out
	}
	// Every event slice must be listed here: Validate walks Config.All, so a
	// missing slice lets malformed hooks of that event survive Gate.
	return Config{
		PreTool:         drop(c.PreTool),
		PostTool:        drop(c.PostTool),
		PrePrompt:       drop(c.PrePrompt),
		SessionStart:    drop(c.SessionStart),
		SessionEnd:      drop(c.SessionEnd),
		SubagentStart:   drop(c.SubagentStart),
		SubagentStop:    drop(c.SubagentStop),
		Stop:            drop(c.Stop),
		PreCompact:      drop(c.PreCompact),
		Notification:    drop(c.Notification),
		PrePromptInject: drop(c.PrePromptInject),
		Deny:            dropBlankDeny(c.Deny),
	}
}

// dropBlankDeny is drop's [deny] twin: Validate reports the first blank
// entry, this removes all of them.
func dropBlankDeny(d Deny) Deny {
	keep := func(list []string) []string {
		out := make([]string, 0, len(list))
		for _, p := range list {
			if strings.TrimSpace(p) != "" {
				out = append(out, p)
			}
		}
		return out
	}
	return Deny{Paths: keep(d.Paths), Commands: keep(d.Commands)}
}
