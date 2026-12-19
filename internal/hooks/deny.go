// Declarative deny: the [deny] section of hooks.toml compiled onto
// PreToolUseHook (c_ueixka).
//
// [deny] is data — two lists of literals (hooksconfig.Deny) — where the
// only way to say "never read the deploy key, never run git clean" used
// to be a [[pre_tool]] shell hook a reviewer cannot audit. This file is
// the whole enforcement: a literal-substring match over the tool call's
// arguments, in-process, no exec.
//
// Where it sits in the deny chain: registered BEFORE ShellRunner in the
// preToolUse slot, so (a) a call the rules deny never pays for a
// `bash -c` — the reasoning Merge applies to project-vs-user order —
// and (b) it sees the model's original arguments, not a later hook's
// rewrite. The deny POINT does not move: Registry.ApplyPreToolUse is
// still the one place a PreToolUseOut.Deny becomes a refused call.
//
// What this is not: a sandbox. Anything that avoids the literal —
// `$HOME` for `~`, `-f -d -x` for `-fdx`, a wrapper script — passes.
// The rules make an owner's intent reviewable and deny its plain
// spelling; isolation is the OS sandbox's job (internal/sandbox).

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

// DenyRunner adapts ShellRunner's [deny] rules onto the PreToolUseHook
// interface. Its own type (not a method set on ShellRunner) for the
// same reason as InjectRunner: registration order is a wiring decision.
// The runner underneath supplies the audit log and session id; it runs
// no shell and is not dispatched itself when it has no shell hook.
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

// canon puts a rule and a subject in one comparable form: `~/` becomes
// the home dir, so a rule written with `~` matches an absolute path
// argument and an absolute rule matches a `~` in a command; `\`
// becomes `/`, so a rule written with forward slashes also matches
// Windows path arguments.
func (d *DenyRunner) canon(s string) string {
	if d.home != "" && strings.Contains(s, "~/") {
		s = strings.ReplaceAll(s, "~/", d.home+"/")
	}
	return strings.ReplaceAll(s, `\`, "/")
}

// denyPathKeys are the argument names whose value names a file or
// directory on disk (read / write / edit / grep / listdir all use
// "path"). Keyed by argument name, not by tool: a new tool that takes
// a path is covered without a change here.
var denyPathKeys = []string{"path", "file_path"}

// denySubjects pulls what the rules are matched against out of a tool
// call: the path arguments, and the command text — the bash tool's
// `command`, plus the read-only git tool's query rebuilt as one
// `git <subcommand> <args…>` line, so `git show HEAD:.env` is caught
// like `cat .env` would be.
//
// Free-text arguments (edit bodies, prompts, URLs, MCP payloads) are
// deliberately not read: a rule like `.env` must not veto editing a
// script that merely mentions the file.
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

// containsLiteral reports whether any subject contains the pattern. An
// empty pattern matches nothing: hooksconfig.Deny.Rules never emits
// one, and a matcher able to deny every call because of a blank string
// is not a risk worth keeping.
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
	// Same shape as a pre_tool shell hook that exited non-zero, so
	// `seek hooks audit --denied` lists declarative denials too. The
	// matching arguments are NOT recorded: a denied command may carry
	// the very secret its rule exists to keep out of logs.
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

// denyText is the tool result the model sees in place of the call. It
// names the rule — the same label as in the toml, the trust prompt and
// the audit log — and says plainly that the rule is a declaration, not
// a boundary. The honest framing is also the useful one: "the owner
// forbade this" is what keeps a model from hunting a spelling that
// slips past.
func denyText(rule hooksconfig.DenyRule) string {
	return fmt.Sprintf("denied by hooks.toml %s: this call would touch a path or run a command "+
		"the file's owner declared off-limits. The rule matches literally and is a declaration, "+
		"not a sandbox — rephrasing the same action is still the same action. "+
		"Do not work around it; ask the user if you genuinely need it.", rule)
}
