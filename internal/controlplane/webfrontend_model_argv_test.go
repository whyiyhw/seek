package controlplane

// Card c_sbiect acceptance (d)+(e) — the argv half. The per-binding model
// override is only real if it reaches the child's argv as `--model <id>`,
// together with `-resume <sid>` when the conversation has a session.
//
// (e) 绑定级 model 覆盖 resumed session.Model 的端到端证据: the argv
// carries BOTH flags, and cmd/seek's own rule — pinned in
// cmd/seek/config_model_temperature_test.go (TestConfigModelE2E_Precedence,
// "resume with an explicit --model: the flag wins") — is that a present
// --model beats a loaded session's saved model. So this test is the
// argv-layer proof that the chip's choice lands, end to end; no special
// case was added for "keep the sticky session model" (the card forbids it).

import (
	"context"
	"testing"
)

// (d) Empty Model must not change the existing argv shape (byte-identical
// pre-chip invocation): no --model flag appears at all. config `model`
// is NOT a fallback here — the child reads it itself at startup
// (c_rek5gq rework; a serve-snapshot flag would shadow the settings write).
func TestExecutor_BindingModelEmptyKeepsArgv(t *testing.T) {
	ex, dir := newStubExecutor(t, nil)
	if _, err := ex.Run(context.Background(), ExecRequest{
		Conv: "web:c1", Dir: t.TempDir(), Message: "m",
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	inv := readInvocations(t, dir)[0]
	if argvHas(inv, "--model", "") {
		t.Errorf("empty binding model must leave config resolution to the child (no flag): %q", inv.Argv)
	}
}

// (d) Non-empty Model → exactly one `--model <id>` on the child argv, and
// nothing else (c_rek5gq's rework removed the config-snapshot flag, so a
// second --model can only be a regression).
func TestExecutor_BindingModelIsTheOnlyModelFlag(t *testing.T) {
	ex, dir := newStubExecutor(t, nil)
	if _, err := ex.Run(context.Background(), ExecRequest{
		Conv: "web:c1", Dir: t.TempDir(), Message: "m", Model: "binding-model",
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	inv := readInvocations(t, dir)[0]
	if !argvHas(inv, "--model", "binding-model") {
		t.Errorf("binding model not passed as --model: %q", inv.Argv)
	}
	if n := countFlag(inv.Argv, "--model"); n != 1 {
		t.Errorf("--model appears %d times, want exactly 1: %q", n, inv.Argv)
	}
}

// (e) Resume + binding override: both flags ride the same argv, so the
// child resumes the transcript AND is told which model to run it on.
func TestExecutor_ResumeWithBindingModel(t *testing.T) {
	ex, dir := newStubExecutor(t, nil)
	if _, err := ex.Run(context.Background(), ExecRequest{
		Conv: "web:c1", Dir: t.TempDir(), Message: "m", SessionID: "S-old", Model: "binding-model",
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	inv := readInvocations(t, dir)[0]
	if !argvHas(inv, "-resume", "S-old") {
		t.Errorf("-resume lost when a model override rides along: %q", inv.Argv)
	}
	if !argvHas(inv, "--model", "binding-model") {
		t.Errorf("binding model missing next to -resume: %q", inv.Argv)
	}
}

// countFlag counts occurrences of a bare flag in argv.
func countFlag(argv []string, flag string) int {
	n := 0
	for _, a := range argv {
		if a == flag {
			n++
		}
	}
	return n
}

// Router level: a binding carrying Model reaches the child's argv through
// the full inbound path (this is the wiring the chip depends on — the
// store row is the only thing the page writes).
func TestRouter_BindingModelReachesArgv(t *testing.T) {
	r, _, store, stubDir := newTestRouter(t, nil, RouterConfig{})
	project := t.TempDir()
	if err := store.Put(Binding{
		ConvID: conv1, ProjectPath: project, SessionID: "S-keep", Model: "deepseek-v4-pro",
	}); err != nil {
		t.Fatal(err)
	}

	r.Handle(context.Background(), inbound("hello", "e-model-1"))

	invs := readInvocations(t, stubDir)
	if len(invs) != 1 {
		t.Fatalf("invocations = %d, want 1", len(invs))
	}
	if !argvHas(invs[0], "--model", "deepseek-v4-pro") {
		t.Errorf("binding.Model did not reach the child argv: %q", invs[0].Argv)
	}
	if !argvHas(invs[0], "-resume", "S-keep") {
		t.Errorf("session resume lost: %q", invs[0].Argv)
	}

	// The writeback must not have disturbed the override (Put is a whole-row
	// upsert fed by the row the router read).
	b, err := store.Get(conv1)
	if err != nil {
		t.Fatal(err)
	}
	if b.Model != "deepseek-v4-pro" {
		t.Errorf("model override lost on session writeback: %+v", b)
	}
}

// A binding without an override keeps the child's argv free of --model
// (the pre-chip shape) even with a session to resume.
func TestRouter_NoBindingModelNoFlag(t *testing.T) {
	r, _, store, stubDir := newTestRouter(t, nil, RouterConfig{})
	project := t.TempDir()
	if err := store.Put(Binding{ConvID: conv1, ProjectPath: project, SessionID: "S-keep"}); err != nil {
		t.Fatal(err)
	}

	r.Handle(context.Background(), inbound("hello", "e-model-2"))

	invs := readInvocations(t, stubDir)
	if len(invs) != 1 {
		t.Fatalf("invocations = %d, want 1", len(invs))
	}
	if argvHas(invs[0], "--model", "") {
		t.Errorf("no override must mean no --model: %q", invs[0].Argv)
	}
}
