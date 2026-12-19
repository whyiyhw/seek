package hooks

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/whyiyhw/seek/internal/hooksconfig"
)

// Declarative [deny] (c_ueixka). Acceptance ② lives at the bottom:
// through Gate → ShellRunner → Registry, the two card-named calls are
// refused with the rule's name in the reason.

const testHome = "/home/tester"

func denyCfg(paths, commands []string) hooksconfig.Config {
	return hooksconfig.Config{Deny: hooksconfig.Deny{Paths: paths, Commands: commands}}
}

func newDenyForTest(t *testing.T, cfg hooksconfig.Config) *DenyRunner {
	t.Helper()
	r, _ := newRunnerForTest(t, cfg, newFakeExec())
	t.Cleanup(func() { _ = r.Close() })
	return newDenyRunner(r, testHome)
}

func denyCall(name, args string) PreToolUseIn {
	return PreToolUseIn{CallID: "c1", Name: name, Args: json.RawMessage(args)}
}

func bashCall(command string) PreToolUseIn {
	return denyCall("bash", `{"command":`+jsonQuote(command)+`}`)
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestDenyHook_MatchTable(t *testing.T) {
	cfg := denyCfg(
		[]string{"~/.ssh/id_rsa", ".env", "secrets/"},
		[]string{"git clean -fdx"},
	)
	for _, tc := range []struct {
		name string
		in   PreToolUseIn
		want string // "" = allowed
	}{
		// The two calls the card names.
		{"bash cat ssh key", bashCall("cat ~/.ssh/id_rsa"), `[deny] paths "~/.ssh/id_rsa"`},
		{"bash git clean", bashCall("git clean -fdx"), `[deny] commands "git clean -fdx"`},

		// paths rules: path arguments…
		{"read tilde path", denyCall("read", `{"path":"~/.ssh/id_rsa"}`), `[deny] paths "~/.ssh/id_rsa"`},
		{"read absolute path, rule written with ~", denyCall("read", `{"path":"/home/tester/.ssh/id_rsa"}`), `[deny] paths "~/.ssh/id_rsa"`},
		{"edit env", denyCall("edit", `{"path":".env","old_string":"A","new_string":"B"}`), `[deny] paths ".env"`},
		{"write env", denyCall("write", `{"path":"config/.env","content":"x"}`), `[deny] paths ".env"`},
		{"grep under secrets", denyCall("grep", `{"pattern":"k","path":"config/secrets/keys.json"}`), `[deny] paths "secrets/"`},
		{"file_path key", denyCall("mcp__ide__read", `{"file_path":"secrets/token"}`), `[deny] paths "secrets/"`},
		// …and the command text, since `cat` reads the file as surely
		// as the read tool does.
		{"bash redirected input", bashCall("openssl aes-256-cbc -in ~/.ssh/id_rsa"), `[deny] paths "~/.ssh/id_rsa"`},
		{"bash absolute home", bashCall("cat /home/tester/.ssh/id_rsa"), `[deny] paths "~/.ssh/id_rsa"`},
		{"git tool reads history", denyCall("git", `{"subcommand":"show","args":["HEAD~3:.env"]}`), `[deny] paths ".env"`},

		// commands rules: the command text, wherever it sits.
		{"chained", bashCall("cd repo && git clean -fdx"), `[deny] commands "git clean -fdx"`},
		{"with extra flag", bashCall("git clean -fdx --dry-run"), `[deny] commands "git clean -fdx"`},

		// Substring semantics err toward refusing.
		{"env lookalike", denyCall("read", `{"path":".env.example"}`), `[deny] paths ".env"`},

		// Allowed.
		{"plain bash", bashCall("git status"), ""},
		{"plain read", denyCall("read", `{"path":"README.md"}`), ""},
		{"free text mentioning a secret", denyCall("edit", `{"path":"scripts/deploy.sh","old_string":"source .env","new_string":"git clean -fdx"}`), ""},
		{"commands rule is not a path rule", denyCall("read", `{"path":"notes/git clean -fdx.md"}`), ""},
		{"other tool args are not read", denyCall("webfetch", `{"url":"https://x/.env"}`), ""},
		{"git tool read elsewhere", denyCall("git", `{"subcommand":"log","args":["--oneline"]}`), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDenyForTest(t, cfg)
			out, err := d.OnPreToolUse(context.Background(), tc.in)
			if err != nil {
				t.Fatalf("OnPreToolUse: %v", err)
			}
			if tc.want == "" {
				if out.Deny != "" || out.Args != nil {
					t.Errorf("should be allowed, got %+v", out)
				}
				return
			}
			if !strings.Contains(out.Deny, tc.want) {
				t.Errorf("deny text lacks rule name %q:\n%s", tc.want, out.Deny)
			}
		})
	}
}

// A rule written as an absolute path still catches the `~` spelling,
// and forward-slash rules match backslash (Windows) path arguments.
func TestDenyHook_CanonBothSides(t *testing.T) {
	d := newDenyForTest(t, denyCfg([]string{"/home/tester/.ssh/id_rsa", `cfg\secrets`}, nil))
	for _, in := range []PreToolUseIn{
		bashCall("cat ~/.ssh/id_rsa"),
		denyCall("read", `{"path":"cfg/secrets/keys.json"}`),
	} {
		out, err := d.OnPreToolUse(context.Background(), in)
		if err != nil || out.Deny == "" {
			t.Errorf("%s %s: want deny, got %+v err=%v", in.Name, in.Args, out, err)
		}
	}
}

// Without a home dir the rules match `~` literally rather than going
// blind: the constructor's error path leaves the feature usable.
func TestDenyHook_NoHomeDirMatchesTildeLiterally(t *testing.T) {
	r := NewShellRunner(denyCfg([]string{"~/.ssh/id_rsa"}, nil))
	d := newDenyRunner(r, "")
	out, _ := d.OnPreToolUse(context.Background(), bashCall("cat ~/.ssh/id_rsa"))
	if out.Deny == "" {
		t.Errorf("literal ~ rule stopped matching without a home dir")
	}
}

func TestDenyHook_DenyTextNamesRuleAndItsLimits(t *testing.T) {
	d := newDenyForTest(t, denyCfg(nil, []string{"git clean -fdx"}))
	out, _ := d.OnPreToolUse(context.Background(), bashCall("git clean -fdx"))
	for _, want := range []string{
		`[deny] commands "git clean -fdx"`, // rule name
		"declaration", "not a sandbox", "Do not work around it",
	} {
		if !strings.Contains(out.Deny, want) {
			t.Errorf("deny text lacks %q:\n%s", want, out.Deny)
		}
	}
}

// Two rules hit → the first declared is named: the reason is stable
// for a given call, so an audit trail is comparable across sessions.
func TestDenyHook_FirstDeclaredRuleWins(t *testing.T) {
	d := newDenyForTest(t, denyCfg([]string{"id_rsa", "~/.ssh/id_rsa"}, []string{"cat"}))
	out, _ := d.OnPreToolUse(context.Background(), bashCall("cat ~/.ssh/id_rsa"))
	if !strings.Contains(out.Deny, `[deny] paths "id_rsa"`) {
		t.Errorf("want the first declared rule named, got:\n%s", out.Deny)
	}
}

// Malformed arguments (model JSON) and absent arguments: no deny, no
// error. The tool reports the bad arguments itself if the call
// proceeds; the hook never turns a parse failure into a veto or a
// failed turn. A well-formed argument next to a malformed one still
// counts.
func TestDenyHook_MalformedArgsNeitherDenyNorError(t *testing.T) {
	cfg := denyCfg([]string{"~/.ssh/id_rsa"}, []string{"git clean"})
	for _, tc := range []struct {
		args string
		deny bool
	}{
		{``, false},
		{`null`, false},
		{`[]`, false},
		{`"x"`, false},
		{`{`, false},
		{`{"path":42}`, false},
		{`{"command":{"a":1}}`, false},
		{`{"command":"git clean -fdx","timeout_ms":"soon"}`, true},
	} {
		d := newDenyForTest(t, cfg)
		for _, name := range []string{"bash", "read", "git"} {
			out, err := d.OnPreToolUse(context.Background(), PreToolUseIn{Name: name, Args: json.RawMessage(tc.args)})
			if err != nil {
				t.Fatalf("%s %q: err = %v", name, tc.args, err)
			}
			if (out.Deny != "") != tc.deny {
				t.Errorf("%s %q: deny = %q, want deny=%v", name, tc.args, out.Deny, tc.deny)
			}
		}
	}
}

// The git tool's {subcommand, args} rebuild tolerates every missing or
// mistyped piece: the rebuilt line only gets shorter.
func TestGitCommandLine_Tolerant(t *testing.T) {
	for args, want := range map[string]string{
		`{"subcommand":"show","args":["HEAD:.env"]}`: "git show HEAD:.env",
		`{}`:                               "git ",
		`{"subcommand":5}`:                 "git ",
		`{"subcommand":"log"}`:             "git log",
		`{"subcommand":"log","args":"-p"}`: "git log",
	} {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(args), &m); err != nil {
			t.Fatalf("fixture %q: %v", args, err)
		}
		if got := gitCommandLine(m); got != want {
			t.Errorf("gitCommandLine(%s) = %q, want %q", args, got, want)
		}
	}
}

// A blank pattern would contain-match every call. Deny.Rules never
// emits one; should one reach the matcher anyway, it must match
// nothing.
func TestDenyHook_BlankPatternNeverMatches(t *testing.T) {
	r := NewShellRunner(hooksconfig.Config{})
	d := &DenyRunner{r: r, home: testHome, rules: []compiledDeny{
		{rule: hooksconfig.DenyRule{Kind: hooksconfig.DenyPaths}, pattern: ""},
	}}
	out, err := d.OnPreToolUse(context.Background(), denyCall("read", `{"path":"anything"}`))
	if err != nil || out.Deny != "" {
		t.Errorf("blank pattern: %+v err=%v", out, err)
	}
}

func TestDenyHook_NothingConfiguredIsNoop(t *testing.T) {
	var nilRunner *ShellRunner
	if nilRunner.HasDenyRules() {
		t.Errorf("nil runner: HasDenyRules")
	}
	// Blank-only lists are "nothing configured" too.
	blank, err := hooksconfig.DecodeBytes([]byte("[deny]\npaths = [\"\", \" \"]\n"), hooksconfig.SourceUser)
	if err != nil {
		t.Fatal(err)
	}
	for name, cfg := range map[string]hooksconfig.Config{
		"empty":       {},
		"blank rules": blank,
		"hooks only":  {PreTool: []hooksconfig.Hook{{Name: "h", Command: "true"}}},
	} {
		if NewShellRunner(cfg).HasDenyRules() {
			t.Errorf("%s: HasDenyRules", name)
		}
	}
	for _, d := range []*DenyRunner{nil, nilRunner.DenyHook(), NewShellRunner(hooksconfig.Config{}).DenyHook()} {
		out, err := d.OnPreToolUse(context.Background(), bashCall("cat ~/.ssh/id_rsa"))
		if err != nil || out.Deny != "" {
			t.Errorf("%#v: %+v err=%v", d, out, err)
		}
	}
}

// Every declarative denial lands in the audit log in the shape a
// denying shell hook produces, so `seek hooks audit --denied` is one
// list. The arguments that triggered it are deliberately absent: a
// denied command may carry the secret its rule protects.
func TestDenyHook_WritesAuditRowWithoutArguments(t *testing.T) {
	fe := newFakeExec()
	r, audit := newRunnerForTest(t, denyCfg([]string{"~/.ssh/id_rsa"}, nil), fe)
	defer r.Close()
	d := newDenyRunner(r, testHome)

	if out, _ := d.OnPreToolUse(context.Background(), bashCall("ls")); out.Deny != "" {
		t.Fatalf("allowed call denied: %q", out.Deny)
	}
	const secret = "hunter2-or-better"
	if out, _ := d.OnPreToolUse(context.Background(), bashCall("cat ~/.ssh/id_rsa # "+secret)); out.Deny == "" {
		t.Fatalf("want deny")
	}
	_ = audit.Close()
	entries, err := hooksconfig.ReadAuditLog(audit.Path())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("audit rows = %d, want 1 (allowed calls write nothing)", len(entries))
	}
	e := entries[0]
	if e.Event != hooksconfig.EventPreTool || !e.Denied || e.ExitCode != 1 || e.Tool != "bash" || e.SessionID != "sess1" {
		t.Errorf("row shape: %+v", e)
	}
	if want := `[deny] paths "~/.ssh/id_rsa"`; e.Hook != want {
		t.Errorf("hook label = %q, want %q", e.Hook, want)
	}
	if strings.Contains(e.Reason, secret) {
		t.Errorf("audit row leaked the denied command: %+v", e)
	}
	if n := len(fe.Calls()); n != 0 {
		t.Errorf("declarative deny ran a shell: %d execs", n)
	}
}

func TestDenyHook_ConcurrentCalls(t *testing.T) {
	d := newDenyForTest(t, denyCfg([]string{"~/.ssh/id_rsa"}, []string{"git clean"}))
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out, err := d.OnPreToolUse(context.Background(), bashCall([]string{"git clean -fdx", "ls"}[i%2]))
			if err != nil {
				t.Errorf("err: %v", err)
			}
			if want := i%2 == 0; (out.Deny != "") != want {
				t.Errorf("call %d: deny = %q", i, out.Deny)
			}
		}(i)
	}
	wg.Wait()
}

// ---- integration (acceptance ②) ----

type approveAll struct{}

func (approveAll) AskTrustHooks(hooksconfig.TrustRequest) bool { return true }

type refuseAll struct{}

func (refuseAll) AskTrustHooks(hooksconfig.TrustRequest) bool { return false }

// wireHooks mirrors cmd/seek/main.go's registration order: the deny
// face first, then the shell hooks.
func wireHooks(t *testing.T, cfg hooksconfig.Config, fe *fakeExec) *Registry {
	t.Helper()
	audit, err := hooksconfig.NewAuditLog(filepath.Join(t.TempDir(), "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	runner := NewShellRunner(cfg, WithAuditLog(audit), WithExecutor(fe.Exec), WithProjectContext("pp", "/tmp/p"))
	runner.OnSessionStart(context.Background(), SessionStartEvent{ID: "s"})
	t.Cleanup(func() { _ = runner.Close() })
	reg := NewRegistry()
	if runner.HasDenyRules() {
		reg.Register(runner.DenyHook())
	}
	if runner.HasHooks() {
		reg.Register(runner)
	}
	return reg
}

// gateProject loads a user + a project hooks.toml through the real
// Gate ("" = no such file), with a no-op `bash -n`.
func gateProject(t *testing.T, userTOML, projectTOML string, prompt hooksconfig.TrustPrompt) hooksconfig.Config {
	t.Helper()
	dir := t.TempDir()
	userPath := filepath.Join(dir, "user.toml")
	projectPath := filepath.Join(dir, "project.toml")
	for path, body := range map[string]string{userPath: userTOML, projectPath: projectTOML} {
		if body == "" {
			continue
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	store, err := hooksconfig.NewTrustStore(filepath.Join(dir, "trust.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, warnings := hooksconfig.Gate(userPath, projectPath, "/abs/proj", store, prompt, func(string) error { return nil })
	for _, w := range warnings {
		t.Logf("gate warning: %s", w)
	}
	return cfg
}

const denyRunnerType = "*hooks.DenyRunner"

// Acceptance ②: registered through the real loader and trust gate, the
// Registry refuses `cat ~/.ssh/id_rsa` and `git clean -fdx`, naming
// the rule; everything else still reaches the shell hooks; and the
// refusal survives the subagent clone.
func TestRegistry_DeclarativeDenyFromGate(t *testing.T) {
	cfg := gateProject(t,
		"", // no user file
		`[deny]
paths    = ["~/.ssh/id_rsa"]
commands = ["git clean -fdx"]

[[pre_tool]]
name = "audit"
command = "echo audited"
`, approveAll{})
	fe := newFakeExec()
	reg := wireHooks(t, cfg, fe)

	for _, tc := range []struct {
		command string
		want    string // "" = allowed
	}{
		{"cat ~/.ssh/id_rsa", `[deny] paths "~/.ssh/id_rsa"`},
		{"git clean -fdx", `[deny] commands "git clean -fdx"`},
		{"ls -la", ""},
	} {
		out, err := reg.ApplyPreToolUse(context.Background(), bashCall(tc.command))
		if err != nil {
			t.Fatalf("%q: ApplyPreToolUse: %v", tc.command, err)
		}
		if tc.want == "" {
			if out.Deny != "" {
				t.Errorf("%q: want allowed, got %q", tc.command, out.Deny)
			}
			continue
		}
		if !strings.Contains(out.Deny, tc.want) {
			t.Errorf("%q: reason lacks rule name %q:\n%s", tc.command, tc.want, out.Deny)
		}
	}
	// Deny sits in front of the shell hooks: two denied calls spawned
	// nothing, the one allowed call ran the audit hook.
	if n := len(fe.Calls()); n != 1 {
		t.Errorf("shell hook execs = %d, want 1 (only the allowed call)", n)
	}

	// Subagents get a CloneWithout snapshot — the rules go with it.
	child := reg.CloneWithout(nil)
	out, err := child.ApplyPreToolUse(context.Background(), bashCall("git clean -fdx"))
	if err != nil || !strings.Contains(out.Deny, `[deny] commands "git clean -fdx"`) {
		t.Errorf("clone lost the deny rules: %+v err=%v", out, err)
	}
}

func TestRegistry_StackPutsDenyBeforeShellHooks(t *testing.T) {
	withBoth := gateProject(t, "", "[deny]\ncommands = [\"x\"]\n\n[[pre_tool]]\nname = \"h\"\ncommand = \"true\"\n", approveAll{})
	if got := wireHooks(t, withBoth, newFakeExec()).Stack().PreToolUse; len(got) != 2 || got[0] != denyRunnerType {
		t.Errorf("preToolUse stack = %v, want DenyRunner first, then the shell runner", got)
	}
	// A rules-only file registers the deny face and nothing else: no
	// shell hook exists, and the ShellRunner stays out entirely.
	denyOnly := gateProject(t, "", "[deny]\ncommands = [\"git clean -fdx\"]\n", approveAll{})
	if denyOnly.IsEmpty() || denyOnly.Deny.IsEmpty() {
		t.Fatalf("deny-only file: IsEmpty=%v rules=%v", denyOnly.IsEmpty(), denyOnly.Deny.Rules())
	}
	reg := wireHooks(t, denyOnly, newFakeExec())
	if got := reg.Stack().PreToolUse; len(got) != 1 || got[0] != denyRunnerType {
		t.Fatalf("preToolUse stack = %v, want exactly DenyRunner", got)
	}
	out, _ := reg.ApplyPreToolUse(context.Background(), bashCall("git clean -fdx"))
	if !strings.Contains(out.Deny, `[deny] commands "git clean -fdx"`) {
		t.Errorf("deny = %q", out.Deny)
	}
}

// The trust gate is the whole authority for project rules: refused, or
// no one to ask, the file contributes nothing. The user's own rules
// are not gated and survive.
func TestRegistry_UntrustedProjectRulesNeverRegistered(t *testing.T) {
	const projectTOML = "[deny]\ncommands = [\"git clean -fdx\"]\n"
	const userTOML = "[deny]\npaths = [\"~/.aws/credentials\"]\n"

	for name, prompt := range map[string]hooksconfig.TrustPrompt{"refused": refuseAll{}, "no prompt": nil} {
		t.Run(name, func(t *testing.T) {
			cfg := gateProject(t, userTOML, projectTOML, prompt)
			reg := wireHooks(t, cfg, newFakeExec())
			out, err := reg.ApplyPreToolUse(context.Background(), bashCall("git clean -fdx"))
			if err != nil || out.Deny != "" {
				t.Errorf("untrusted project rule fired: %+v err=%v", out, err)
			}
			out, _ = reg.ApplyPreToolUse(context.Background(), bashCall("cat ~/.aws/credentials"))
			if !strings.Contains(out.Deny, `[deny] paths "~/.aws/credentials"`) {
				t.Errorf("user rule lost: %q", out.Deny)
			}
		})
	}
}
