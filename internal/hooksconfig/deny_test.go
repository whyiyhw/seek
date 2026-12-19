package hooksconfig

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// [deny] — declarative deny rules (c_ueixka). Acceptance ① of the
// card lives here (parse N rules; sha256 change re-asks trust), as
// does ③ (a TOML without [deny] decodes exactly as before).

const sampleDenyTOML = `
[deny]
paths    = ["~/.ssh/id_rsa", "  .env  ", "", "secrets/"]
commands = ["git clean -fdx", "git reset --hard"]

[[pre_tool]]
name = "audit"
command = "echo audited"
`

func TestDecode_DenyRules(t *testing.T) {
	cfg, err := DecodeBytes([]byte(sampleDenyTOML), SourceProject)
	if err != nil {
		t.Fatalf("DecodeBytes: %v", err)
	}
	rules := cfg.Deny.Rules()
	if len(rules) != 5 {
		t.Fatalf("rules: want 5 (3 paths + 2 commands), got %d (%v)", len(rules), rules)
	}
	want := []DenyRule{
		{DenyPaths, "~/.ssh/id_rsa"},
		{DenyPaths, ".env"}, // trimmed
		{DenyPaths, "secrets/"},
		{DenyCommands, "git clean -fdx"},
		{DenyCommands, "git reset --hard"},
	}
	for i, w := range want {
		if rules[i] != w {
			t.Errorf("rules[%d] = %+v, want %+v", i, rules[i], w)
		}
	}
	if cfg.IsEmpty() {
		t.Errorf("[deny] rules must make IsEmpty false — Gate's caller registers nothing otherwise")
	}
	// The shell hook next to it is untouched.
	if len(cfg.PreTool) != 1 || cfg.PreTool[0].Name != "audit" {
		t.Errorf("PreTool drift: %+v", cfg.PreTool)
	}
}

func TestDecode_DenyOnlyFile(t *testing.T) {
	cfg, err := DecodeBytes([]byte("[deny]\ncommands = [\"rm -rf /\"]\n"), SourceUser)
	if err != nil {
		t.Fatalf("DecodeBytes: %v", err)
	}
	if cfg.IsEmpty() {
		t.Errorf("deny-only file must not read as empty")
	}
	// Rules are not hooks: nothing for Validate / StaticCheck / Summarize.
	if n := len(cfg.All()); n != 0 {
		t.Errorf("All() = %d hooks, want 0 (deny rules are not hooks)", n)
	}
	if err := Validate(cfg); err != nil {
		t.Errorf("Validate on a deny-only file: %v", err)
	}
}

func TestDenyRule_String(t *testing.T) {
	got := DenyRule{Kind: DenyPaths, Pattern: "~/.ssh/id_rsa"}.String()
	if want := `[deny] paths "~/.ssh/id_rsa"`; got != want {
		t.Errorf("label = %q, want %q", got, want)
	}
}

// A [deny] list that is not a list of strings is a parse error for the
// whole file, exactly like a malformed hook: half a policy must not
// load.
func TestDecode_DenyNotAStringList_IsParseError(t *testing.T) {
	for name, body := range map[string]string{
		"string for list": "[deny]\npaths = \"~/.ssh\"\n",
		"table entry":     "[[deny.paths]]\npath = \"~/.ssh\"\n",
		"integer entry":   "[deny]\ncommands = [1]\n",
	} {
		cfg, err := DecodeBytes([]byte(body), SourceProject)
		if err == nil {
			t.Errorf("%s: expected parse error, got cfg %+v", name, cfg)
		}
	}
}

// Acceptance ③: a TOML without [deny] decodes to exactly what it
// decoded before the section existed — every field of Config spelled
// out, including the untouched zero Deny.
func TestDecode_WithoutDeny_FieldByFieldUnchanged(t *testing.T) {
	want := Config{
		PreTool: []Hook{
			{Name: "block kubectl delete", Command: "grep -v 'kubectl delete'", Match: Match{Tool: "bash"}, TimeoutMs: 1500, Source: SourceUser, Event: EventPreTool},
			{Name: "audit all", Command: "echo audited", Match: Match{Tool: "*"}, Source: SourceUser, Event: EventPreTool},
		},
		PostTool:     []Hook{{Name: "lint after edit", Command: "make lint", Match: Match{Tool: "edit"}, TimeoutMs: 10000, Source: SourceUser, Event: EventPostTool}},
		PrePrompt:    []Hook{{Name: "ping", Command: "echo ping", Source: SourceUser, Event: EventPrePrompt}},
		SessionStart: []Hook{{Name: "warm", Command: "true", Source: SourceUser, Event: EventSessionStart}},
		SessionEnd:   []Hook{{Name: "report", Command: "true", Source: SourceUser, Event: EventSessionEnd}},
	}
	got, err := DecodeBytes([]byte(sampleTOML), SourceUser)
	if err != nil {
		t.Fatalf("DecodeBytes: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("old TOML decode drifted:\n got %+v\nwant %+v", got, want)
	}
	// Absent arrays stay nil (no new required field, no default fill):
	// the zero value of Config is what an empty file decodes to.
	empty, err := DecodeBytes([]byte(""), SourceProject)
	if err != nil {
		t.Fatalf("DecodeBytes(empty): %v", err)
	}
	if !reflect.DeepEqual(empty, Config{}) || !empty.IsEmpty() {
		t.Errorf("empty file = %+v, want zero Config", empty)
	}
	// And the fixtures that cover every later event decode with Deny
	// still zero.
	for name, body := range map[string]string{
		"p3":     sampleP3TOML,
		"inject": sampleInjectTOML,
	} {
		cfg, err := DecodeBytes([]byte(body), SourceUser)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(cfg.Deny, Deny{}) {
			t.Errorf("%s: Deny = %+v, want zero", name, cfg.Deny)
		}
	}
}

func TestMerge_DenyProjectFirst(t *testing.T) {
	project, _ := DecodeBytes([]byte("[deny]\npaths = [\"proj-secret\"]\n"), SourceProject)
	user, _ := DecodeBytes([]byte("[deny]\npaths = [\"my-secret\"]\ncommands = [\"rm -rf\"]\n"), SourceUser)
	merged := Merge(project, user)
	want := []DenyRule{
		{DenyPaths, "proj-secret"},
		{DenyPaths, "my-secret"},
		{DenyCommands, "rm -rf"},
	}
	if got := merged.Deny.Rules(); !reflect.DeepEqual(got, want) {
		t.Errorf("merged rules = %v, want %v", got, want)
	}
}

// A blank entry would match every call. Validate reports it, Gate
// warns and drops it, and nothing enforces it.
func TestValidate_ReportsBlankDenyRule(t *testing.T) {
	cfg, _ := DecodeBytes([]byte("[deny]\npaths = [\"ok\", \"  \"]\n"), SourceUser)
	err := Validate(cfg)
	if !errors.Is(err, ErrEmptyDenyRule) {
		t.Fatalf("Validate = %v, want ErrEmptyDenyRule", err)
	}
	if !strings.Contains(err.Error(), "[deny].paths[1]") {
		t.Errorf("error should name the entry: %v", err)
	}
	if rules := cfg.Deny.Rules(); len(rules) != 1 || rules[0].Pattern != "ok" {
		t.Errorf("Rules() must skip the blank entry regardless: %v", rules)
	}
}

func TestGate_BlankDenyRulesDroppedWithWarning(t *testing.T) {
	dir := t.TempDir()
	projPath := filepath.Join(dir, "project.toml")
	writeFile(t, projPath, "[deny]\npaths = [\"\", \"~/.ssh/id_rsa\"]\ncommands = [\"\\t\"]\n")
	store, _ := NewTrustStore(filepath.Join(dir, "trust.json"))
	cfg, warnings := Gate("", projPath, "/abs", store, &fakePrompt{answer: true}, func(string) error { return nil })
	if len(cfg.Deny.Rules()) != 1 {
		t.Fatalf("rules after Gate = %v, want only the id_rsa rule", cfg.Deny.Rules())
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "blank [deny] rule") {
		t.Errorf("warnings = %v, want one blank-rule warning", warnings)
	}
}

// Acceptance ①, trust half: [deny] rules ride the existing gate. The
// approved sha is recorded; editing the file changes the sha; the old
// trust no longer covers it and the user is asked again.
func TestGate_DenyRules_ShaChangeReasksTrust(t *testing.T) {
	dir := t.TempDir()
	projPath := filepath.Join(dir, "project.toml")
	v1 := "[deny]\npaths = [\"~/.ssh/id_rsa\"]\n"
	writeFile(t, projPath, v1)
	store, _ := NewTrustStore(filepath.Join(dir, "trust.json"))
	prompt := &fakePrompt{answer: true}

	cfg, warnings := Gate("", projPath, "/abs", store, prompt, func(string) error { return nil })
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	if prompt.called != 1 {
		t.Fatalf("first visit: prompted %d times, want 1", prompt.called)
	}
	if got := cfg.Deny.Rules(); len(got) != 1 || got[0].Pattern != "~/.ssh/id_rsa" {
		t.Fatalf("rules after approval = %v", got)
	}
	// The prompt showed the rule it was asking about.
	if want := []string{`[deny] paths "~/.ssh/id_rsa"`}; !reflect.DeepEqual(prompt.lastReq.DenyRules, want) {
		t.Errorf("prompt DenyRules = %v, want %v", prompt.lastReq.DenyRules, want)
	}
	sha1 := Sha256Hex([]byte(v1))
	if !store.IsTrusted("/abs", sha1) {
		t.Fatalf("approved sha not recorded")
	}
	// Unchanged file: no second prompt.
	prompt.called = 0
	_, _ = Gate("", projPath, "/abs", store, prompt, func(string) error { return nil })
	if prompt.called != 0 {
		t.Fatalf("unchanged file re-prompted %d times", prompt.called)
	}

	// Tighten the policy — one more rule — and the trust expires.
	v2 := v1 + "commands = [\"git clean -fdx\"]\n"
	writeFile(t, projPath, v2)
	sha2 := Sha256Hex([]byte(v2))
	if store.IsTrusted("/abs", sha2) {
		t.Fatalf("edited file must not be trusted at its new sha")
	}
	prompt.answer = false // the user has not seen the edit
	cfg, _ = Gate("", projPath, "/abs", store, prompt, func(string) error { return nil })
	if prompt.called != 1 {
		t.Fatalf("changed file: prompted %d times, want 1", prompt.called)
	}
	if want := []string{`[deny] paths "~/.ssh/id_rsa"`, `[deny] commands "git clean -fdx"`}; !reflect.DeepEqual(prompt.lastReq.DenyRules, want) {
		t.Errorf("re-ask DenyRules = %v, want %v", prompt.lastReq.DenyRules, want)
	}
	if !cfg.IsEmpty() {
		t.Errorf("declined edit must leave no project rules: %v", cfg.Deny.Rules())
	}
	// Approve the edit: both rules live, new sha recorded.
	prompt.answer = true
	cfg, _ = Gate("", projPath, "/abs", store, prompt, func(string) error { return nil })
	if got := cfg.Deny.Rules(); len(got) != 2 {
		t.Errorf("rules after re-approval = %v, want 2", got)
	}
	if !store.IsTrusted("/abs", sha2) {
		t.Errorf("re-approved sha not recorded")
	}
}

// Refused or unaskable project files contribute no [deny] rules — a
// rule from a file the user never approved must never fire. The user's
// own rules survive either way.
func TestGate_DenyRules_ProjectDroppedWhenUntrusted(t *testing.T) {
	userPath := filepath.Join(t.TempDir(), "user.toml")
	writeFile(t, userPath, "[deny]\npaths = [\"my-secret\"]\n")
	for name, tc := range map[string]struct {
		prompt  TrustPrompt
		warning string
	}{
		"refused":     {&fakePrompt{answer: false}, "declined"},
		"no prompt":   {nil, "untrusted"},
		"store nil":   {nil, "trust store unavailable"},
		"parse error": {&fakePrompt{answer: true}, "parse"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			projPath := filepath.Join(dir, "project.toml")
			writeFile(t, projPath, "[deny]\ncommands = [\"git clean -fdx\"]\n")
			if name == "parse error" {
				writeFile(t, projPath, "[deny]\ncommands = \"git clean -fdx\"\n")
			}
			var store *TrustStore
			if name != "store nil" {
				store, _ = NewTrustStore(filepath.Join(dir, "trust.json"))
			}
			cfg, warnings := Gate(userPath, projPath, "/abs", store, tc.prompt, func(string) error { return nil })
			for _, r := range cfg.Deny.Rules() {
				if r.Pattern == "git clean -fdx" {
					t.Errorf("project rule survived an untrusted file: %v", cfg.Deny.Rules())
				}
			}
			if got := cfg.Deny.Rules(); len(got) != 1 || got[0].Pattern != "my-secret" {
				t.Errorf("user rule lost: %v", got)
			}
			if len(warnings) == 0 || !strings.Contains(strings.Join(warnings, "\n"), tc.warning) {
				t.Errorf("warnings = %v, want one mentioning %q", warnings, tc.warning)
			}
		})
	}
}

// The "no `bash -c` before trust" contract covers [deny] too: a
// deny-only project file never reaches the syntax checker until the
// user approves it — and has nothing to check even then.
func TestGate_DenyOnly_NoBashExecBeforeTrust(t *testing.T) {
	dir := t.TempDir()
	projPath := filepath.Join(dir, "project.toml")
	writeFile(t, projPath, "[deny]\npaths = [\"~/.ssh/id_rsa\"]\n")
	store, _ := NewTrustStore(filepath.Join(dir, "trust.json"))
	calls := 0
	checker := func(string) error { calls++; return nil }

	_, _ = Gate("", projPath, "/abs", store, &fakePrompt{answer: false}, checker)
	if calls != 0 {
		t.Fatalf("syntax checker ran %d times on a refused file", calls)
	}
	cfg, _ := Gate("", projPath, "/abs", store, &fakePrompt{answer: true}, checker)
	if calls != 0 {
		t.Errorf("syntax checker ran %d times; a deny-only file has no shell to check", calls)
	}
	if cfg.IsEmpty() {
		t.Errorf("approved deny-only file must not be empty")
	}
}
