// Package hooksconfig parses, validates, and merges the user/project
// hooks.toml files that configure seek's shell-hook subsystem (PRD v3 pillar B
// / feature-shell-hooks).
package hooksconfig

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

type Source string

const (
	SourceUser    Source = "user"
	SourceProject Source = "project"
)

// Event names. Wire format — these strings appear in toml keys, in
// `seek hooks check --event`, and in audit log JSON. NEVER change the
// spelling once shipped without a migration story.
const (
	EventPreTool      = "pre_tool"
	EventPostTool     = "post_tool"
	EventPrePrompt    = "pre_prompt"
	EventSessionStart = "session_start"
	EventSessionEnd   = "session_end"

	// Observer-only events: pre_tool remains the only event whose exit code
	// can veto anything.
	EventSubagentStart = "subagent_start"
	EventSubagentStop  = "subagent_stop"
	EventStop          = "stop"
	EventPreCompact    = "pre_compact"
	EventNotification  = "notification"

	// EventPrePromptInject is the one exception to "shell stdout never enters
	// the prompt": opt-in per hook, and failure never blocks the turn.
	EventPrePromptInject = "pre_prompt_inject"
)

// Injected bytes are committed to history permanently, hence a conservative
// default and a hard ceiling.
const (
	DefaultMaxBytes = 2048
	MaxBytesCeiling = 8192
)

// DefaultTimeoutMs is the per-hook wall-clock timeout if the toml
// entry omits timeout_ms. Per PRD §3.4.
const DefaultTimeoutMs = 5000

// `Tool` is "*" or an exact name; no glob, to avoid permission bypass through
// glob surprises.
type Match struct {
	Tool string `toml:"tool"`
}

// Hook is one entry from hooks.toml after decoding + merge. The Source
// + Event fields are filled by the loader (toml doesn't carry them),
// the rest map directly to toml keys.
type Hook struct {
	// Name is the human-readable identifier shown in status bar /
	// audit log / `seek hooks list`. Required.
	Name string `toml:"name"`

	// Command is the shell string passed to `bash -c`. Required.
	Command string `toml:"command"`

	// Match scopes pre_tool / post_tool hooks to a single tool or
	// "*" for all. Ignored for non-tool events. Empty Match{} means
	// match-all.
	Match Match `toml:"match"`

	// TimeoutMs caps wall-clock duration. <=0 means use default
	// (DefaultTimeoutMs). The pre_tool path treats timeout as deny
	// (PRD §3.4); observer paths just log it.
	TimeoutMs int `toml:"timeout_ms"`

	// MaxBytes caps a pre_prompt_inject hook's stdout; <=0 means
	// DefaultMaxBytes, larger than MaxBytesCeiling clamps.
	MaxBytes int `toml:"max_bytes"`

	// SkipReason marks a hook that failed `bash -n`; always check it before
	// invoking.
	SkipReason string `toml:"-"`

	// Source + Event are populated by Load/Merge; never written by
	// the user.
	Source Source `toml:"-"`
	Event  string `toml:"-"`
}

// EffectiveTimeoutMs returns TimeoutMs if positive, otherwise the
// package default. Centralised so call sites can't disagree.
func (h Hook) EffectiveTimeoutMs() int {
	if h.TimeoutMs > 0 {
		return h.TimeoutMs
	}
	return DefaultTimeoutMs
}

// EffectiveMaxBytes returns MaxBytes if positive, clamped to
// MaxBytesCeiling; <=0 means DefaultMaxBytes. Centralised so call sites
// can't disagree (mirrors EffectiveTimeoutMs).
func (h Hook) EffectiveMaxBytes() int {
	if h.MaxBytes <= 0 {
		return DefaultMaxBytes
	}
	if h.MaxBytes > MaxBytesCeiling {
		return MaxBytesCeiling
	}
	return h.MaxBytes
}

func (h Hook) MatchTool(toolName string) bool {
	t := strings.TrimSpace(h.Match.Tool)
	if t == "" || t == "*" {
		return true
	}
	return t == toolName
}

type Config struct {
	PreTool      []Hook `toml:"pre_tool"`
	PostTool     []Hook `toml:"post_tool"`
	PrePrompt    []Hook `toml:"pre_prompt"`
	SessionStart []Hook `toml:"session_start"`
	SessionEnd   []Hook `toml:"session_end"`

	SubagentStart []Hook `toml:"subagent_start"`
	SubagentStop  []Hook `toml:"subagent_stop"`
	Stop          []Hook `toml:"stop"`
	PreCompact    []Hook `toml:"pre_compact"`
	Notification  []Hook `toml:"notification"`

	PrePromptInject []Hook `toml:"pre_prompt_inject"`

	// Deny is the declarative [deny] section — rules, not
	// hooks: no entry in All(), so Validate / StaticCheck / Summarize
	// never see it. internal/hooks compiles it onto PreToolUseHook.
	Deny Deny `toml:"deny"`
}

// IsEmpty reports whether this Config registers any hooks or deny
// rules at all. Useful so the wiring layer can skip ShellRunner
// registration entirely when both user and project files are missing.
func (c Config) IsEmpty() bool {
	return len(c.PreTool) == 0 && len(c.PostTool) == 0 && len(c.PrePrompt) == 0 &&
		len(c.SessionStart) == 0 && len(c.SessionEnd) == 0 &&
		len(c.SubagentStart) == 0 && len(c.SubagentStop) == 0 &&
		len(c.Stop) == 0 && len(c.PreCompact) == 0 && len(c.Notification) == 0 &&
		len(c.PrePromptInject) == 0 && c.Deny.IsEmpty()
}

// What it is NOT: a sandbox. A rule hits when its literal appears in the tool
// call's arguments (which arguments: internal/hooks/deny.go); anything that
// avoids the literal — a variable, another flag spelling — passes. It is an
// auditable declaration enforced on the literal text; isolation is the OS
// sandbox's job (internal/sandbox).
type Deny struct {
	Paths    []string `toml:"paths"`
	Commands []string `toml:"commands"`
}

// DenyKind names the list a rule was declared in. Wire format — it is
// the toml key and the middle word of the rule label (DenyRule.String).
type DenyKind string

const (
	DenyPaths    DenyKind = "paths"
	DenyCommands DenyKind = "commands"
)

// DenyRule is one flattened [deny] entry: the list it came from plus
// the declared literal, trimmed.
type DenyRule struct {
	Kind    DenyKind
	Pattern string
}

func (r DenyRule) String() string {
	return fmt.Sprintf("[deny] %s %q", r.Kind, r.Pattern)
}

// Blank entries are not rules: a blank pattern would match every call.
func (d Deny) Rules() []DenyRule {
	var out []DenyRule
	for _, l := range []struct {
		kind DenyKind
		list []string
	}{{DenyPaths, d.Paths}, {DenyCommands, d.Commands}} {
		for _, p := range l.list {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, DenyRule{Kind: l.kind, Pattern: p})
			}
		}
	}
	return out
}

// IsEmpty reports whether d carries any rule.
func (d Deny) IsEmpty() bool { return len(d.Rules()) == 0 }

func (c Config) All() []Hook {
	out := make([]Hook, 0,
		len(c.PreTool)+len(c.PostTool)+len(c.PrePrompt)+len(c.SessionStart)+len(c.SessionEnd)+
			len(c.SubagentStart)+len(c.SubagentStop)+len(c.Stop)+len(c.PreCompact)+len(c.Notification)+
			len(c.PrePromptInject))
	out = append(out, c.PreTool...)
	out = append(out, c.PostTool...)
	out = append(out, c.PrePrompt...)
	out = append(out, c.SessionStart...)
	out = append(out, c.SessionEnd...)
	out = append(out, c.SubagentStart...)
	out = append(out, c.SubagentStop...)
	out = append(out, c.Stop...)
	out = append(out, c.PreCompact...)
	out = append(out, c.Notification...)
	out = append(out, c.PrePromptInject...)
	return out
}

// ErrEmptyHook is returned by Load when a hook is missing required
// fields (name / command). Callers display the message verbatim in
// startup warnings.
var ErrEmptyHook = errors.New("hooksconfig: hook missing required name or command")

// A missing file returns (Config{}, nil). On a decode error the caller warns
// and loads no hooks.
func Load(path string, src Source) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, nil
		}
		return Config{}, fmt.Errorf("hooksconfig: open %s: %w", path, err)
	}
	defer f.Close()
	return Decode(f, src)
}

func Decode(r io.Reader, src Source) (Config, error) {
	body, err := io.ReadAll(r)
	if err != nil {
		return Config{}, fmt.Errorf("hooksconfig: read: %w", err)
	}
	return DecodeBytes(body, src)
}

// DecodeBytes is the []byte variant. Used by Gate when it has already
// read the file (to compute sha256) and wants to decode without a
// second open.
func DecodeBytes(body []byte, src Source) (Config, error) {
	var c Config
	if err := toml.Unmarshal(body, &c); err != nil {
		return Config{}, fmt.Errorf("hooksconfig: parse: %w", err)
	}
	stampSourceEvent(&c.PreTool, src, EventPreTool)
	stampSourceEvent(&c.PostTool, src, EventPostTool)
	stampSourceEvent(&c.PrePrompt, src, EventPrePrompt)
	stampSourceEvent(&c.SessionStart, src, EventSessionStart)
	stampSourceEvent(&c.SessionEnd, src, EventSessionEnd)
	stampSourceEvent(&c.SubagentStart, src, EventSubagentStart)
	stampSourceEvent(&c.SubagentStop, src, EventSubagentStop)
	stampSourceEvent(&c.Stop, src, EventStop)
	stampSourceEvent(&c.PreCompact, src, EventPreCompact)
	stampSourceEvent(&c.Notification, src, EventNotification)
	stampSourceEvent(&c.PrePromptInject, src, EventPrePromptInject)
	return c, nil
}

func stampSourceEvent(hooks *[]Hook, src Source, event string) {
	for i := range *hooks {
		(*hooks)[i].Source = src
		(*hooks)[i].Event = event
	}
}

// Project hooks go first on purpose, so the team's pre_tool deny fires before
// a user's slow audit hook.
func Merge(project, user Config) Config {
	return Config{
		PreTool:         append(append([]Hook{}, project.PreTool...), user.PreTool...),
		PostTool:        append(append([]Hook{}, project.PostTool...), user.PostTool...),
		PrePrompt:       append(append([]Hook{}, project.PrePrompt...), user.PrePrompt...),
		SessionStart:    append(append([]Hook{}, project.SessionStart...), user.SessionStart...),
		SessionEnd:      append(append([]Hook{}, project.SessionEnd...), user.SessionEnd...),
		SubagentStart:   append(append([]Hook{}, project.SubagentStart...), user.SubagentStart...),
		SubagentStop:    append(append([]Hook{}, project.SubagentStop...), user.SubagentStop...),
		Stop:            append(append([]Hook{}, project.Stop...), user.Stop...),
		PreCompact:      append(append([]Hook{}, project.PreCompact...), user.PreCompact...),
		Notification:    append(append([]Hook{}, project.Notification...), user.Notification...),
		PrePromptInject: append(append([]Hook{}, project.PrePromptInject...), user.PrePromptInject...),
		Deny: Deny{
			Paths:    append(append([]string{}, project.Deny.Paths...), user.Deny.Paths...),
			Commands: append(append([]string{}, project.Deny.Commands...), user.Deny.Commands...),
		},
	}
}

// A blank [deny] entry would match every call, so it is reported here and
// dropped by Gate.
var ErrEmptyDenyRule = errors.New("hooksconfig: blank [deny] rule")

// Static `bash -n` checking is NOT done here — that's StaticCheck
// below, separated because it shells out and Validate is pure.
func Validate(c Config) error {
	for _, h := range c.All() {
		if strings.TrimSpace(h.Name) == "" || strings.TrimSpace(h.Command) == "" {
			return fmt.Errorf("%w: source=%s event=%s name=%q",
				ErrEmptyHook, h.Source, h.Event, h.Name)
		}
	}
	for _, l := range []struct {
		kind DenyKind
		list []string
	}{{DenyPaths, c.Deny.Paths}, {DenyCommands, c.Deny.Commands}} {
		for i, p := range l.list {
			if strings.TrimSpace(p) == "" {
				return fmt.Errorf("%w: [deny].%s[%d]", ErrEmptyDenyRule, l.kind, i)
			}
		}
	}
	return nil
}

// A non-nil error must mean bash rejected the syntax, not that bash is
// missing, or every hook gets skipped on Windows.
type SyntaxChecker func(command string) error

func DefaultSyntaxChecker(command string) error {
	cmd := exec.Command("bash", "-n", "-c", command)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return err
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

// Failed hooks are kept in the config, so list can show them, but are not
// dispatched.
func StaticCheck(c *Config, chk SyntaxChecker) []string {
	if chk == nil {
		chk = DefaultSyntaxChecker
	}
	var warnings []string
	check := func(hooks []Hook) {
		for i := range hooks {
			if hooks[i].Command == "" {
				continue
			}
			if err := chk(hooks[i].Command); err != nil {
				hooks[i].SkipReason = err.Error()
				warnings = append(warnings, fmt.Sprintf(
					"hooks: skipping %s/%s %q: %v",
					hooks[i].Source, hooks[i].Event, hooks[i].Name, err))
			}
		}
	}
	check(c.PreTool)
	check(c.PostTool)
	check(c.PrePrompt)
	check(c.SessionStart)
	check(c.SessionEnd)
	check(c.SubagentStart)
	check(c.SubagentStop)
	check(c.Stop)
	check(c.PreCompact)
	check(c.Notification)
	check(c.PrePromptInject)
	return warnings
}

type HookSummary struct {
	Source     Source
	Event      string
	Name       string
	Command    string
	Tool       string // "*" or specific tool name
	TimeoutMs  int
	SkipReason string
	// MaxBytes is the effective stdout byte budget; meaningful only
	// for pre_prompt_inject rows (0 elsewhere, matching EffectiveMaxBytes
	// callers that check the event first).
	MaxBytes int
}

func Summarize(c Config) []HookSummary {
	groups := []struct {
		event string
		hooks []Hook
	}{
		{EventPreTool, c.PreTool},
		{EventPostTool, c.PostTool},
		{EventPrePrompt, c.PrePrompt},
		{EventSessionStart, c.SessionStart},
		{EventSessionEnd, c.SessionEnd},
		{EventSubagentStart, c.SubagentStart},
		{EventSubagentStop, c.SubagentStop},
		{EventStop, c.Stop},
		{EventPreCompact, c.PreCompact},
		{EventNotification, c.Notification},
		{EventPrePromptInject, c.PrePromptInject},
	}
	var out []HookSummary
	for _, g := range groups {
		for _, h := range g.hooks {
			tool := strings.TrimSpace(h.Match.Tool)
			if tool == "" {
				tool = "*"
			}
			maxBytes := 0
			if g.event == EventPrePromptInject {
				maxBytes = h.EffectiveMaxBytes()
			}
			out = append(out, HookSummary{
				Source:     h.Source,
				Event:      g.event,
				Name:       h.Name,
				Command:    h.Command,
				Tool:       tool,
				TimeoutMs:  h.EffectiveTimeoutMs(),
				SkipReason: h.SkipReason,
				MaxBytes:   maxBytes,
			})
		}
	}
	return out
}

// SortByName sorts a HookSummary slice alphabetically by name. Used by
// `seek hooks list --by-name` (optional surface) — keeping this here
// means the CLI doesn't have to know the field name.
func SortByName(s []HookSummary) {
	sort.SliceStable(s, func(i, j int) bool {
		return s[i].Name < s[j].Name
	})
}
