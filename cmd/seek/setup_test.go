package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/mattn/go-isatty"
	"github.com/whyiyhw/seek/internal/config"
)

// drive runs the named prompt against canned input + collects output.
// Lets us test the parser without mucking with os.Stdin or running a
// real PTY.
func drive(t *testing.T, fn func(*bufio.Scanner, *bytes.Buffer) (string, error), input string) (got string, out string, err error) {
	t.Helper()
	in := strings.NewReader(input)
	scanner := bufio.NewScanner(in)
	var buf bytes.Buffer
	got, err = fn(scanner, &buf)
	return got, buf.String(), err
}

func TestPromptProvider_AcceptsDigit(t *testing.T) {
	got, _, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptProvider(b, s)
		},
		"1\n")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got != "deepseek" {
		t.Errorf("got %q, want deepseek (option 1)", got)
	}
}

func TestPromptProvider_AcceptsName(t *testing.T) {
	// Power users will type the name rather than scroll-and-count.
	got, _, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptProvider(b, s)
		},
		"anthropic\n")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got != "anthropic" {
		t.Errorf("got %q, want anthropic", got)
	}
}

func TestPromptProvider_AcceptsCaseInsensitiveName(t *testing.T) {
	got, _, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptProvider(b, s)
		},
		"OpenAI\n")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got != "openai" {
		t.Errorf("got %q, want openai (case-insensitive)", got)
	}
}

func TestPromptProvider_RetriesOnBadInput(t *testing.T) {
	// First line is gibberish, second is valid. The wizard should
	// re-prompt rather than abort — otherwise typos abort setup.
	got, out, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptProvider(b, s)
		},
		"xyz\n2\n")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got != "anthropic" {
		t.Errorf("after retry got %q, want anthropic (option 2)", got)
	}
	if !strings.Contains(out, "unrecognised") {
		t.Errorf("expected diagnostic on bad input, got: %s", out)
	}
}

func TestPromptProvider_EmptyInputReprompts(t *testing.T) {
	// Pressing Enter at the prompt shouldn't abort — it should re-prompt.
	got, out, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptProvider(b, s)
		},
		"\n3\n")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got != "openai" {
		t.Errorf("got %q, want openai", got)
	}
	if !strings.Contains(out, "enter a number") {
		t.Errorf("expected hint on empty input, got: %s", out)
	}
}

func TestPromptProvider_EOFAborts(t *testing.T) {
	// Closed stdin (Ctrl+D, broken pipe, killed parent) returns an
	// error rather than looping forever.
	_, _, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptProvider(b, s)
		},
		"") // no input → scanner.Scan() returns false immediately
	if err == nil {
		t.Errorf("expected error on EOF, got nil")
	}
}

func TestPromptAPIKey_StripsWhitespace(t *testing.T) {
	got, _, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptAPIKey(b, s, "deepseek")
		},
		"   sk-abc-123   \n")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got != "sk-abc-123" {
		t.Errorf("got %q, want trimmed key", got)
	}
}

func TestPromptAPIKey_EmptyReprompts(t *testing.T) {
	// Empty line shouldn't be accepted as a key — re-prompt instead.
	got, out, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptAPIKey(b, s, "deepseek")
		},
		"\nsk-real\n")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got != "sk-real" {
		t.Errorf("got %q, want sk-real", got)
	}
	if !strings.Contains(out, "empty") {
		t.Errorf("expected diagnostic for empty input: %s", out)
	}
}

func TestEnvVarFor_KnownProviders(t *testing.T) {
	// Sanity-check the table — easy to silently typo "DEEPSEEK_API_KEY".
	cases := map[string]string{
		"deepseek":   "DEEPSEEK_API_KEY",
		"anthropic":  "ANTHROPIC_API_KEY",
		"openai":     "OPENAI_API_KEY",
		"gemini":     "GEMINI_API_KEY",
		"glm":        "GLM_API_KEY",
		"opencode":   "OPENCODE_API_KEY",
		"opendesign": "OPENDESIGN_API_KEY",
		"unknown":    "",
	}
	for provider, want := range cases {
		if got := envVarFor(provider); got != want {
			t.Errorf("envVarFor(%q) = %q, want %q", provider, got, want)
		}
	}
}

func TestPromptProvider_MenuRendersAllOptions(t *testing.T) {
	// Every providerOption must appear as a numbered row — a row
	// missing from the render is a row the user can't pick.
	_, out, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptProvider(b, s)
		},
		"1\n")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	for i, p := range providerOptions {
		want := fmt.Sprintf("    %d) %s\n", i+1, p.label)
		if !strings.Contains(out, want) {
			t.Errorf("menu missing row %d (%s); got menu:\n%s", i+1, p.id, out)
		}
	}
	if n := len(providerOptions); n != 7 {
		t.Errorf("providerOptions has %d entries, want 7 (wizard menu row count)", n)
	}
}

func TestPromptProvider_AcceptsDigitForNewLanes(t *testing.T) {
	// opencode sits at slot 5 — the digit channel must reach past the
	// original four rows.
	got, _, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptProvider(b, s)
		},
		"5\n")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got != "opencode" {
		t.Errorf("got %q, want opencode (option 5)", got)
	}
}

func TestPromptProvider_AcceptsNameForNewLanes(t *testing.T) {
	got, _, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptProvider(b, s)
		},
		"glm\n")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got != "glm" {
		t.Errorf("got %q, want glm", got)
	}
}

func TestPromptProvider_HintShowsDynamicRange(t *testing.T) {
	// The retry hints must state the real menu size, derived from
	// len(providerOptions) — a hardcoded range would lie the moment a
	// provider is added. Expected range is computed, not hardcoded, so
	// this test also stays truthful if rows are added later.
	wantRange := fmt.Sprintf("1–%d", len(providerOptions))
	_, out, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptProvider(b, s)
		},
		"nope\n\n1\n")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	bad := fmt.Sprintf("unrecognised choice %q — enter %s or a provider name", "nope", wantRange)
	if !strings.Contains(out, bad) {
		t.Errorf("unrecognised-input hint lacks dynamic range %q, got: %s", wantRange, out)
	}
	empty := fmt.Sprintf("(enter a number %s, or Ctrl+C to abort)", wantRange)
	if !strings.Contains(out, empty) {
		t.Errorf("empty-input hint lacks dynamic range %q, got: %s", wantRange, out)
	}
}

func TestPromptAPIKey_OmitsFormatLineWhenHintUnknown(t *testing.T) {
	// opencode's key shape is unverified, so its keyHint is empty and
	// the "Format usually starts with" line must be omitted entirely —
	// printing it with an empty prefix would look broken.
	_, out, err := drive(t,
		func(s *bufio.Scanner, b *bytes.Buffer) (string, error) {
			return promptAPIKey(b, s, "opencode")
		},
		"some-key\n")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if strings.Contains(out, "Format usually starts with") {
		t.Errorf("expected no format line for empty keyHint, got: %s", out)
	}
	if !strings.Contains(out, "https://console.opencode.ai") {
		t.Errorf("expected docs URL for opencode, got: %s", out)
	}
}

func TestSetKey_RoundTripsMenuProviderIDs(t *testing.T) {
	// The wizard persists via config.SetKey(cfg, p.id, key) — every
	// menu id must land on (and survive a config-file round-trip under)
	// its own provider key, glm/opencode included.
	for _, p := range providerOptions {
		var cfg config.Config
		config.SetKey(&cfg, p.id, "wizard-test-key")
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var back config.Config
		if err := json.Unmarshal(data, &back); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if got := back.Providers[p.id].APIKey; got != "wizard-test-key" {
			t.Errorf("round-trip for %q: got key %q, want wizard-test-key", p.id, got)
		}
	}
}

// ── in-place key gap (seek --provider=X, c_rg4nl2) ──

// isolateSeekHome points SEEK_HOME at a fresh dir and neutralises every
// provider's canonical env var, so key presence is decided by what the
// test writes to config.json alone.
func isolateSeekHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("SEEK_HOME", home)
	for _, p := range providerOptions {
		t.Setenv(envVarFor(p.id), "")
	}
	return home
}

func TestMissingKeyProvider_TTYGuidesEvenWithAnotherLaneKey(t *testing.T) {
	// The bug: shouldTriggerWizard scans ALL lanes, so a machine holding a
	// DeepSeek key could never be walked through adding an OpenDesign one.
	// The in-place path keys off the TARGET lane only.
	home := isolateSeekHome(t)
	if err := os.WriteFile(home+"/config.json",
		[]byte(`{"providers": {"deepseek": {"api_key": "sk-existing"}}}`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if lane := missingKeyProvider("opendesign", cfg, nil, true); lane != "opendesign" {
		t.Fatalf("missingKeyProvider(opendesign, TTY) = %q, want opendesign (deepseek's key must not mask the gap)", lane)
	}
	// shouldTriggerWizard stays false — the historical no-op that stranded
	// the user; asserting it here documents WHY a second entry point exists.
	if shouldTriggerWizard() {
		t.Errorf("shouldTriggerWizard() = true with a saved deepseek key; the wizard cannot be the fix")
	}
}

func TestMissingKeyProvider_NonTTYNeverGuides(t *testing.T) {
	// A script / headless spawn must get buildProvider's one-liner, never a
	// hanging paste prompt.
	isolateSeekHome(t)
	if lane := missingKeyProvider("opendesign", config.Config{}, nil, false); lane != "" {
		t.Errorf("missingKeyProvider(non-TTY) = %q, want \"\" (no interactive prompt)", lane)
	}
}

func TestMissingKeyProvider_SkipsWhenCredentialPresent(t *testing.T) {
	cases := []struct {
		name   string
		prov   string
		key    string
		tty    bool
		cfgErr error
		want   string
	}{
		{"no flag", "", "", true, nil, ""},
		{"key already saved", "glm", `{"providers":{"glm":{"api_key":"k"}}}`, true, nil, ""},
		{"key in env", "glm", "", true, nil, ""}, // see t.Setenv below
		{"unknown lane (compatible has no wizard row)", "compatible", "", true, nil, ""},
		{"opencode has a better route (browser login)", "opencode", "", true, nil, ""},
		{"unparsable config must not be overwritten by a prompt", "opendesign", "", true, fmt.Errorf("parse"), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := isolateSeekHome(t)
			if c.key != "" {
				if err := os.WriteFile(home+"/config.json", []byte(c.key), 0o600); err != nil {
					t.Fatalf("write config: %v", err)
				}
			}
			if c.name == "key in env" {
				t.Setenv("GLM_API_KEY", "from-env")
			}
			cfg, _ := config.Load()
			if got := missingKeyProvider(c.prov, cfg, c.cfgErr, c.tty); got != c.want {
				t.Errorf("missingKeyProvider = %q, want %q", got, c.want)
			}
		})
	}
}

func TestPromptMissingKey_SavesTargetAndLeavesOtherState(t *testing.T) {
	// The card's two invariants at once: (1) an existing other lane's key
	// survives, (2) default_provider is NOT moved by a targeted refill —
	// `--provider=opendesign` is a one-off selection, not a new default.
	home := isolateSeekHome(t)
	before := `{"default_provider": "deepseek", "providers": {"deepseek": {"api_key": "sk-existing"}}}`
	if err := os.WriteFile(home+"/config.json", []byte(before), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	out := &bytes.Buffer{}
	if err := promptMissingKey(context.Background(), "opendesign",
		strings.NewReader("sk-amr-newkey\n"), out); err != nil {
		t.Fatalf("promptMissingKey: %v", err)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := cfg.Providers["opendesign"].APIKey; got != "sk-amr-newkey" {
		t.Errorf("opendesign key = %q, want sk-amr-newkey", got)
	}
	if got := cfg.Providers["deepseek"].APIKey; got != "sk-existing" {
		t.Errorf("deepseek key = %q, want the pre-existing sk-existing (refill must not clear other lanes)", got)
	}
	if cfg.DefaultProvider != "deepseek" {
		t.Errorf("default_provider = %q, want deepseek unchanged", cfg.DefaultProvider)
	}
	if !strings.Contains(out.String(), "Saved to") {
		t.Errorf("expected the save confirmation, got: %s", out.String())
	}
	// The lane-specific tips block rides every key entry point, not just
	// the first-run wizard.
	if !strings.Contains(out.String(), "monthly allowance") {
		t.Errorf("expected the OpenDesign allowance notice, got: %s", out.String())
	}
}

func TestPromptMissingKey_AbortsOnEOFWithoutWriting(t *testing.T) {
	// Ctrl+D / closed stdin at the paste prompt: error out and leave the
	// config file byte-identical (no half-written setup).
	home := isolateSeekHome(t)
	before := `{"providers": {"deepseek": {"api_key": "sk-existing"}}}`
	if err := os.WriteFile(home+"/config.json", []byte(before), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if err := promptMissingKey(context.Background(), "opendesign", strings.NewReader(""), &bytes.Buffer{}); err == nil {
		t.Fatal("expected an abort error on EOF, got nil")
	}
	data, err := os.ReadFile(home + "/config.json")
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if string(data) != before {
		t.Errorf("config changed on abort:\n got %s\nwant %s", data, before)
	}
}

// ── seek auth <lane> (reentrant entry) ──

func TestAuthCommand_StatusTableShowsSourcePerLane(t *testing.T) {
	// `seek auth` with no argument must name the lane's credential source:
	// an env key outranks a saved one (config.KeyFor's precedence), so a
	// user debugging a 401 needs to see which source is winning.
	home := isolateSeekHome(t)
	if err := os.WriteFile(home+"/config.json",
		[]byte(`{"providers": {"deepseek": {"api_key": "sk-ds"}}}`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Setenv("OPENDESIGN_API_KEY", "sk-amr-env")

	out := &bytes.Buffer{}
	if err := runAuthCommand(nil, strings.NewReader(""), true, out, &bytes.Buffer{}); err != nil {
		t.Fatalf("runAuthCommand: %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "config file") {
		t.Errorf("expected the deepseek row to read \"config file\":\n%s", text)
	}
	if !strings.Contains(text, "OPENDESIGN_API_KEY") {
		t.Errorf("expected the opendesign row to name its env var:\n%s", text)
	}
	if !strings.Contains(text, "not set") {
		t.Errorf("expected unset lanes to be listed as \"not set\":\n%s", text)
	}
}

func TestAuthCommand_PasteWarnsWhenEnvOutranksTheSavedKey(t *testing.T) {
	// Saving a key while the canonical env var is exported is a silent
	// no-op on the next launch (KeyFor reads env first). The prompt must
	// warn BEFORE the paste, otherwise the user reports "saved, still 401".
	isolateSeekHome(t)
	t.Setenv("OPENDESIGN_API_KEY", "sk-amr-stale")
	out := &bytes.Buffer{}
	if err := runAuthCommand([]string{"opendesign"}, strings.NewReader("sk-amr-new\n"), true, out, &bytes.Buffer{}); err != nil {
		t.Fatalf("runAuthCommand: %v", err)
	}
	if !strings.Contains(out.String(), "OUTRANKS any saved key") {
		t.Errorf("expected the env-shadowing warning, got: %s", out.String())
	}
	// The key is still saved: the warning explains precedence, it does not
	// refuse the write.
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := cfg.Providers["opendesign"].APIKey; got != "sk-amr-new" {
		t.Errorf("saved key = %q, want sk-amr-new (the warning must not block the write)", got)
	}
}

func TestAuthCommand_KeyLanePromptsAndSaves(t *testing.T) {
	// The reentrant entry for a lane whose key is missing — works even
	// though another lane already has one.
	home := isolateSeekHome(t)
	if err := os.WriteFile(home+"/config.json",
		[]byte(`{"providers": {"anthropic": {"api_key": "sk-ant-existing"}}}`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	out := &bytes.Buffer{}
	if err := runAuthCommand([]string{"opendesign"}, strings.NewReader("sk-amr-pasted\n"), true, out, &bytes.Buffer{}); err != nil {
		t.Fatalf("runAuthCommand(opendesign): %v", err)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if got := cfg.Providers["opendesign"].APIKey; got != "sk-amr-pasted" {
		t.Errorf("opendesign key = %q, want sk-amr-pasted", got)
	}
	if got := cfg.Providers["anthropic"].APIKey; got != "sk-ant-existing" {
		t.Errorf("anthropic key = %q, want the pre-existing value", got)
	}
	if cfg.DefaultProvider != "" {
		t.Errorf("default_provider = %q, want empty (a key add must not pick a default)", cfg.DefaultProvider)
	}
}

func TestAuthCommand_UnknownTargetIsUsageError(t *testing.T) {
	isolateSeekHome(t)
	errW := &bytes.Buffer{}
	err := runAuthCommand([]string{"nosuchlane"}, strings.NewReader(""), true, &bytes.Buffer{}, errW)
	if err == nil {
		t.Fatal("expected a usage error on an unknown lane")
	}
	if !strings.Contains(errW.String(), "opendesign") {
		t.Errorf("expected the valid-lane list, got: %s", errW.String())
	}
	if errors.Is(err, errFlagUsage) {
		t.Errorf("an unknown auth lane must NOT share errFlagUsage's exit-2 path")
	}
}

func TestAuthCommand_OpencodeStillDelegates(t *testing.T) {
	// `seek auth opencode --status` keeps its browser-login home; the
	// key-paste path must not swallow the lane's flag surface.
	isolateSeekHome(t)
	out := &bytes.Buffer{}
	if err := runAuthCommand([]string{"opencode", "--status"}, strings.NewReader(""), true, out, &bytes.Buffer{}); err != nil {
		t.Fatalf("runAuthCommand(opencode --status): %v", err)
	}
	if !strings.Contains(out.String(), "Not logged in") {
		t.Errorf("expected opencodeauth's status output, got: %s", out.String())
	}
}

func TestAuthCommand_HelpListsKeyLanes(t *testing.T) {
	// `seek auth help` follows the "<command> help has its detail"
	// convention; the lane list must derive from providerOptions so a new
	// lane cannot be left out of its own help.
	isolateSeekHome(t)
	out := &bytes.Buffer{}
	if err := runAuthCommand([]string{"help"}, strings.NewReader(""), true, out, &bytes.Buffer{}); err != nil {
		t.Fatalf("auth help: %v", err)
	}
	text := out.String()
	for _, id := range keyLaneIDs() {
		if !strings.Contains(text, id) {
			t.Errorf("help omits lane %q:\n%s", id, text)
		}
	}
	if !strings.Contains(text, "opencode") || !strings.Contains(text, "--status") {
		t.Errorf("help omits the opencode flag surface:\n%s", text)
	}
}

func TestAuthCommand_MalformedConfigIsFatalNotAPrompt(t *testing.T) {
	// A config we cannot parse must not be overwritten by a Save from a
	// prompt — report the parse error and exit, before reading stdin.
	home := isolateSeekHome(t)
	if err := os.WriteFile(home+"/config.json", []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	in := &countingReader{}
	if err := runAuthCommand([]string{"opendesign"}, in, true, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("expected the parse error to be fatal")
	}
	if in.reads != 0 {
		t.Errorf("config parse error still consumed %d stdin bytes — it must fail before prompting", in.reads)
	}
}

// countingReader counts Read calls so a test can prove a path never
// touched stdin (i.e. never prompted).
type countingReader struct{ reads int }

func (c *countingReader) Read(p []byte) (int, error) { c.reads++; return 0, io.EOF }

func TestAuthCommand_NonTTYDoesNotHangOnPrompt(t *testing.T) {
	// `seek auth opendesign` in a script / CI must not consume a stdin
	// that may never produce a line: it names the env var and exits
	// non-zero instead.
	isolateSeekHome(t)
	in := &countingReader{}
	errW := &bytes.Buffer{}
	err := runAuthCommand([]string{"opendesign"}, in, false, &bytes.Buffer{}, errW)
	if err == nil {
		t.Fatal("expected a non-zero exit for a non-TTY key paste")
	}
	if in.reads != 0 {
		t.Errorf("non-TTY key paste read %d times from stdin — it must not prompt", in.reads)
	}
	if !strings.Contains(errW.String(), "OPENDESIGN_API_KEY") {
		t.Errorf("expected the env-var route in the message, got: %s", errW.String())
	}
	// Status and opencode delegation still work without a terminal.
	out := &bytes.Buffer{}
	if err := runAuthCommand(nil, in, false, out, &bytes.Buffer{}); err != nil {
		t.Fatalf("status in a non-TTY: %v", err)
	}
	if !strings.Contains(out.String(), "Authentication status") {
		t.Errorf("status table missing in the non-TTY path: %s", out.String())
	}
	if in.reads != 0 {
		t.Errorf("status table read from stdin in the non-TTY path")
	}
}

func TestStartupKeyPromptAllowed_LaneClasses(t *testing.T) {
	// A terminal is NOT the only condition: unattended lanes must never
	// block on a paste prompt even when a human typed the command in a
	// terminal (an embedding host or cron child can hand them a
	// terminal-shaped stdin). The verb is the first POSITIONAL
	// (flag.Args()[0]) so a flag-led shape cannot smuggle an unattended
	// lane past the gate.
	cases := []struct {
		name      string
		isTTY     bool
		tui       bool
		autopilot bool
		verb      string
		want      bool
	}{
		{"plain TUI in a terminal", true, true, false, "", true},
		{"piped stdin", false, true, false, "", false},
		{"print mode", true, false, false, "", false},
		{"acp lane", true, true, false, "acp", false},
		{"goal lane", true, true, false, "goal", false},
		{"autopilot verb", true, true, false, "autopilot", false},
		{"autopilot via flag.Args()", true, true, true, "", false},
		{"serve", true, true, false, "serve", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := startupKeyPromptAllowed(c.isTTY, c.tui, c.autopilot, c.verb); got != c.want {
				t.Errorf("startupKeyPromptAllowed = %v, want %v", got, c.want)
			}
		})
	}
}

func TestStdinIsTTY_DevNullIsNotATerminal(t *testing.T) {
	// The unattended shape (`seek --provider=X < /dev/null` from cron / a
	// service manager) hands us a CHARACTER device that no human can type
	// into. A ModeCharDevice check reads that as interactive and hangs the
	// spawn on a paste prompt — the regression c_rg4nl2's acceptance item 2
	// is about. isatty is the predicate: /dev/null must be false.
	if runtime.GOOS == "windows" {
		t.Skip("NUL is not /dev/null; the Windows shape is covered by IsCygwinTerminal")
	}
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer f.Close()
	if stdinIsTTY(f) {
		t.Errorf("stdinIsTTY(%s) = true; a character device is not a terminal", os.DevNull)
	}
	if isatty.IsTerminal(f.Fd()) {
		t.Log("platform reports /dev/null as a terminal — the assertion above is platform-specific")
	}
}

func TestFirstPositional_FlagLedVerbLane(t *testing.T) {
	// `seek --provider=opendesign goal run "c"`: flag.Parse stops at "goal"
	// and leaves ["goal","run","c"] — the discriminator is that list's head,
	// NOT os.Args[1] (which is the flag). Getting this wrong is how a paste
	// prompt reached an unattended lane (c_rg4nl2 pty smoke).
	cases := []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"goal", "run", "c"}, "goal"},
		{[]string{"run", "c"}, "run"},
		{[]string{"acp"}, "acp"},
	}
	for _, c := range cases {
		if got := firstPositional(c.args); got != c.want {
			t.Errorf("firstPositional(%v) = %q, want %q", c.args, got, c.want)
		}
	}
}
