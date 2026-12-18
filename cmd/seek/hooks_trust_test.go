package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/hooksconfig"
)

func TestStdinTrustPrompt_NoTTY_AlwaysRefuses(t *testing.T) {
	var stderr bytes.Buffer
	p := &stdinTrustPrompt{
		in:  strings.NewReader("y\n"), // even with "y" on the pipe, no-TTY refuses
		out: &stderr,
		tty: false,
	}
	ok := p.AskTrustHooks(hooksconfig.TrustRequest{
		ProjectPath: "/x",
		HookCount:   2,
		Names:       []string{"a", "b"},
	})
	if ok {
		t.Errorf("non-TTY should refuse")
	}
	if !strings.Contains(stderr.String(), "no TTY") {
		t.Errorf("expected explanation in stderr, got %q", stderr.String())
	}
}

// The no-TTY line must describe the file that was actually skipped:
// "defines 0 shell hook(s)" for a [deny]-only file reads as "nothing
// here" while the session silently loses the owner's rules (c_ueixka).
// It also has to say the file stayed untrusted, which is what the
// operator's log grep looks for.
func TestStdinTrustPrompt_NoTTY_SummaryNamesDenyRules(t *testing.T) {
	var stderr bytes.Buffer
	p := &stdinTrustPrompt{in: strings.NewReader(""), out: &stderr, tty: false}
	if p.AskTrustHooks(hooksconfig.TrustRequest{
		ProjectPath: "/x",
		DenyRules:   []string{`[deny] paths "~/.ssh/id_rsa"`, `[deny] commands "git clean -fdx"`},
	}) {
		t.Fatalf("non-TTY should refuse")
	}
	out := stderr.String()
	for _, want := range []string{"2 deny rule(s), no shell hooks", "untrusted"} {
		if !strings.Contains(out, want) {
			t.Errorf("no-TTY summary lacks %q:\n%s", want, out)
		}
	}
}

func TestTrustRequestSummary(t *testing.T) {
	cases := []struct {
		req  hooksconfig.TrustRequest
		want string
	}{
		{hooksconfig.TrustRequest{}, "no hooks and no deny rules"},
		{hooksconfig.TrustRequest{DenyRules: []string{"[deny] paths \".env\""}}, "1 deny rule(s), no shell hooks"},
		{hooksconfig.TrustRequest{HookCount: 3}, "3 shell hook(s)"},
		{hooksconfig.TrustRequest{HookCount: 1, DenyRules: []string{"[deny] commands \"git clean -fdx\""}}, "1 shell hook(s) and 1 deny rule(s)"},
	}
	for _, tc := range cases {
		if got := trustRequestSummary(tc.req); got != tc.want {
			t.Errorf("trustRequestSummary(%+v) = %q, want %q", tc.req, got, tc.want)
		}
	}
}

func TestStdinTrustPrompt_TTY_AcceptsY(t *testing.T) {
	var stderr bytes.Buffer
	p := &stdinTrustPrompt{
		in:  strings.NewReader("y\n"),
		out: &stderr,
		tty: true,
	}
	ok := p.AskTrustHooks(hooksconfig.TrustRequest{ProjectPath: "/x", HookCount: 1, Names: []string{"a"}})
	if !ok {
		t.Errorf("y should accept")
	}
}

func TestStdinTrustPrompt_TTY_AcceptsYesAnyCase(t *testing.T) {
	var stderr bytes.Buffer
	for _, in := range []string{"y", "Y", "yes\n", "YES\n"} {
		p := &stdinTrustPrompt{
			in:  strings.NewReader(in + "\n"),
			out: &stderr,
			tty: true,
		}
		if !p.AskTrustHooks(hooksconfig.TrustRequest{ProjectPath: "/x", HookCount: 1}) {
			t.Errorf("input %q should accept", in)
		}
	}
}

func TestStdinTrustPrompt_TTY_RefusesOnBlank(t *testing.T) {
	var stderr bytes.Buffer
	p := &stdinTrustPrompt{
		in:  strings.NewReader("\n"),
		out: &stderr,
		tty: true,
	}
	if p.AskTrustHooks(hooksconfig.TrustRequest{ProjectPath: "/x", HookCount: 1}) {
		t.Errorf("blank input should refuse (default no)")
	}
}

func TestStdinTrustPrompt_TTY_RefusesOnN(t *testing.T) {
	var stderr bytes.Buffer
	p := &stdinTrustPrompt{
		in:  strings.NewReader("n\n"),
		out: &stderr,
		tty: true,
	}
	if p.AskTrustHooks(hooksconfig.TrustRequest{ProjectPath: "/x", HookCount: 1}) {
		t.Errorf("n should refuse")
	}
}

func TestStdinTrustPrompt_TTY_RefusesOnEOF(t *testing.T) {
	var stderr bytes.Buffer
	p := &stdinTrustPrompt{
		in:  strings.NewReader(""), // EOF
		out: &stderr,
		tty: true,
	}
	if p.AskTrustHooks(hooksconfig.TrustRequest{ProjectPath: "/x", HookCount: 1}) {
		t.Errorf("EOF should refuse")
	}
}

// The prompt shows what the file would forbid, by the rule label it is
// enforced under, so the user approves what the file actually says.
func TestStdinTrustPrompt_ShowsDenyRules(t *testing.T) {
	var stderr bytes.Buffer
	p := &stdinTrustPrompt{in: strings.NewReader("y\n"), out: &stderr, tty: true}
	req := hooksconfig.TrustRequest{
		ProjectPath: "/x",
		HookCount:   1,
		Names:       []string{"audit"},
		Events:      []string{"pre_tool"},
		DenyRules:   []string{`[deny] paths "~/.ssh/id_rsa"`, `[deny] commands "git clean -fdx"`},
	}
	if !p.AskTrustHooks(req) {
		t.Fatalf("y should accept")
	}
	out := stderr.String()
	for _, want := range []string{`[deny] paths "~/.ssh/id_rsa"`, `[deny] commands "git clean -fdx"`, "Trust them?"} {
		if !strings.Contains(out, want) {
			t.Errorf("prompt lacks %q:\n%s", want, out)
		}
	}
}

// A deny-only file runs no shell; asking "these hooks will run shell
// commands" about it would be false.
func TestStdinTrustPrompt_DenyOnlyFileDoesNotPromiseShell(t *testing.T) {
	var stderr bytes.Buffer
	p := &stdinTrustPrompt{in: strings.NewReader("y\n"), out: &stderr, tty: true}
	if !p.AskTrustHooks(hooksconfig.TrustRequest{ProjectPath: "/x", DenyRules: []string{`[deny] paths ".env"`}}) {
		t.Fatalf("y should accept")
	}
	out := stderr.String()
	if strings.Contains(out, "will run shell commands") || strings.Contains(out, "0 shell hook") {
		t.Errorf("deny-only prompt talks about shell hooks:\n%s", out)
	}
	if !strings.Contains(out, `[deny] paths ".env"`) || !strings.Contains(out, "Trust this file?") {
		t.Errorf("deny-only prompt lacks the rule or the question:\n%s", out)
	}
}
