// Declarative deny: the [deny] section of hooks.toml, a literal-substring
// match. Registered before ShellRunner, so it sees the model's original args.

package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/whyiyhw/seek/internal/hooksconfig"
)

var _ PreToolUseHook = (*DenyRunner)(nil)

type DenyRunner struct {
	r     *ShellRunner
	rules []compiledDeny
	home  string
}

// compiledDeny is one rule in comparable form: the rule plus its
// pattern after canon (below).
type compiledDeny struct {
	rule    hooksconfig.DenyRule
	pattern string
}

// DenyHook returns the declarative-deny face of the runner. The wiring
// layer registers the result only when HasDenyRules is true.
func (r *ShellRunner) DenyHook() *DenyRunner {
	if r == nil {
		return &DenyRunner{}
	}
	home, _ := os.UserHomeDir() // "" on failure: rules then match `~` literally
	return newDenyRunner(r, home)
}

// HasDenyRules reports whether the merged config declares at least one
// [deny] rule. Independent of HasHooks: a file may declare rules and
// no shell hook at all.
func (r *ShellRunner) HasDenyRules() bool {
	if r == nil {
		return false
	}
	return !r.cfg.Deny.IsEmpty()
}

func newDenyRunner(r *ShellRunner, home string) *DenyRunner {
	d := &DenyRunner{r: r, home: home}
	for _, rule := range r.cfg.Deny.Rules() {
		d.rules = append(d.rules, compiledDeny{rule: rule, pattern: d.canon(rule.Pattern)})
	}
	return d
}

// canon makes a rule and a subject comparable: `~/` becomes the home dir and
// `\` becomes `/`, so Windows paths match forward-slash rules.
func (d *DenyRunner) canon(s string) string {
	if d.home != "" && strings.Contains(s, "~/") {
		s = strings.ReplaceAll(s, "~/", d.home+"/")
	}
	return strings.ReplaceAll(s, `\`, "/")
}

var denyPathKeys = []string{"path", "file_path"}

// Free-text arguments (edit bodies, prompts, URLs, MCP payloads) are
// deliberately not read: a rule like `.env` must not veto editing a script
// that merely mentions the file.
func denySubjects(in PreToolUseIn) (paths, commands []string) {
	var args map[string]json.RawMessage
	if err := json.Unmarshal(in.Args, &args); err != nil {
		// Malformed arguments: nothing to match. The tool itself
		// rejects them if the call gets that far.
		return nil, nil
	}
	for _, k := range denyPathKeys {
		if s, ok := argString(args[k]); ok {
			paths = append(paths, s)
		}
	}
	if s, ok := argString(args["command"]); ok {
		commands = append(commands, s)
	}
	if in.Name == "git" {
		commands = append(commands, gitCommandLine(args))
	}
	return paths, commands
}

func argString(raw json.RawMessage) (string, bool) {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

// gitCommandLine rebuilds the git tool's {subcommand, args} pair as the
// shell line it is equivalent to. A missing or non-string piece
// contributes nothing — the line only ever gets shorter, never wrong.
func gitCommandLine(args map[string]json.RawMessage) string {
	sub, _ := argString(args["subcommand"])
	var extra []string
	_ = json.Unmarshal(args["args"], &extra)
	return strings.Join(append([]string{"git", sub}, extra...), " ")
}

// match returns the first rule the call hits, in declaration order.
func (d *DenyRunner) match(in PreToolUseIn) (hooksconfig.DenyRule, bool) {
	paths, commands := denySubjects(in)
	for i := range paths {
		paths[i] = d.canon(paths[i])
	}
	for i := range commands {
		commands[i] = d.canon(commands[i])
	}
	for _, c := range d.rules {
		// A paths rule guards the command text too: `cat ~/.ssh/id_rsa`
		// reads the file as surely as the read tool does. A commands
		// rule stays a command rule.
		if containsLiteral(commands, c.pattern) ||
			(c.rule.Kind == hooksconfig.DenyPaths && containsLiteral(paths, c.pattern)) {
			return c.rule, true
		}
	}
	return hooksconfig.DenyRule{}, false
}

// An empty pattern matches nothing, so a blank string can never deny every
// call.
func containsLiteral(subjects []string, pattern string) bool {
	if pattern == "" {
		return false
	}
	for _, s := range subjects {
		if strings.Contains(s, pattern) {
			return true
		}
	}
	return false
}

// OnPreToolUse vetoes the call when a rule hits it. It never returns an
// error: the matcher is pure string comparison, and a hook that can
// fail the turn is a larger blast radius than the one it prevents.
func (d *DenyRunner) OnPreToolUse(_ context.Context, in PreToolUseIn) (PreToolUseOut, error) {
	if d == nil || len(d.rules) == 0 {
		return PreToolUseOut{}, nil
	}
	rule, ok := d.match(in)
	if !ok {
		return PreToolUseOut{}, nil
	}
	// The matching arguments are not recorded: a denied command may carry the
	// very secret its rule exists to keep out of logs.
	d.r.writeAudit(hooksconfig.AuditEntry{
		Event:    hooksconfig.EventPreTool,
		Hook:     rule.String(),
		Tool:     in.Name,
		ExitCode: 1,
		Denied:   true,
		Reason:   "declarative [deny] rule matched",
	})
	return PreToolUseOut{Deny: denyText(rule)}, nil
}

// The text says plainly the rule is a declaration, not a boundary: "the owner
// forbade this" keeps a model from hunting a spelling that slips past.
func denyText(rule hooksconfig.DenyRule) string {
	return fmt.Sprintf("denied by hooks.toml %s: this call would touch a path or run a command "+
		"the file's owner declared off-limits. The rule matches literally and is a declaration, "+
		"not a sandbox — rephrasing the same action is still the same action. "+
		"Do not work around it; ask the user if you genuinely need it.", rule)
}
