package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// runSetupWizard is the first-run bootstrap when no API key is configured. Not
// a Bubble Tea program, so it works on piped or dumb terminals. Cancel returns
// an error without half-writing a config.
func runSetupWizard(ctx context.Context, in io.Reader, out io.Writer) (provider string, err error) {
	scanner := bufio.NewScanner(in)

	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "  seek — first-run setup")
	fmt.Fprintln(out, "  ──────────────────────")
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "  No API key found in env vars or ~/.seek/config.json.")
	fmt.Fprintln(out, "  This wizard saves one to ~/.seek/config.json (perms 0600).")
	fmt.Fprintln(out, "  Press Ctrl+C at any prompt to abort without writing anything.")
	fmt.Fprintln(out, "")

	// ── Step 1: provider ──
	provider, err = promptProvider(out, scanner)
	if err != nil {
		return "", err
	}

	// ── Step 2: api key ──
	key, err := promptAPIKey(out, scanner, provider)
	if err != nil {
		return "", err
	}

	// ── Step 3+4: verify (DeepSeek only) and persist ──
	if err := verifyAndSaveKey(ctx, provider, key, scanner, out, true); err != nil {
		return "", err
	}
	return provider, nil
}

// setDefault: only the first-run wizard may set default_provider; refilling a
// key must not silently move the default lane.
func verifyAndSaveKey(ctx context.Context, provider, key string, scanner *bufio.Scanner, out io.Writer, setDefault bool) error {
	if provider == "deepseek" {
		fmt.Fprint(out, "  Verifying with a 1-token ping... ")
		vctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := pingDeepSeek(vctx, key)
		cancel()
		if err != nil {
			fmt.Fprintln(out, "failed.")
			fmt.Fprintf(out, "  %v\n", err)
			fmt.Fprintln(out, "  The key will still be saved — fix it later by re-running the wizard or")
			fmt.Fprintln(out, "  editing ~/.seek/config.json. Press Enter to continue, Ctrl+C to abort.")
			if !scanner.Scan() {
				return fmt.Errorf("setup: aborted at verification")
			}
		} else {
			fmt.Fprintln(out, "ok.")
		}
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("setup: load existing config: %w", err)
	}
	config.SetKey(&cfg, provider, key)
	if setDefault && cfg.DefaultProvider == "" {
		cfg.DefaultProvider = provider
	}
	if err := config.Save(cfg); err != nil {
		return fmt.Errorf("setup: save config: %w", err)
	}

	path, _ := config.Path()
	fmt.Fprintln(out, "")
	fmt.Fprintf(out, "  Saved to %s.\n", path)
	fmt.Fprintln(out, "  Tip: set the matching env var to override on a single run, e.g.")
	fmt.Fprintf(out, "       %s=... seek\n", envVarFor(provider))
	if provider == "glm" {
		// Zhipu splits billing by URL, not key shape: a coding-plan key on the
		// default path silently charges the recharge balance or fails with
		// error 1113.
		fmt.Fprintln(out, "")
		fmt.Fprintln(out, "  Using a GLM Coding Plan subscription? Point the lane at the plan endpoint —")
		fmt.Fprintln(out, "  a coding-plan key bills against the plan ONLY on /api/coding/paas/v4:")
		fmt.Fprintf(out, "       GLM_BASE_URL=%s seek\n", glmCodingPlanBaseURL)
		fmt.Fprintln(out, "  or add \"base_url\" under providers.glm in ~/.seek/config.json.")
	}
	if provider == "opendesign" {
		// The one fact a new user can't discover from the key alone: this
		// key bills a shared allowance, not a wallet. Say it here, and
		// name the default model so the first turn isn't a guess.
		fmt.Fprintln(out, "")
		fmt.Fprintln(out, "  OpenDesign Cloud keys draw on the SAME monthly allowance as the desktop app")
		fmt.Fprintln(out, "  (Go: $120/mo, capped at $30/7d and $10/5h). Default model is")
		fmt.Fprintln(out, "  deepseek-v4.1-flash, which spends 0.5× its list price in allowance;")
		fmt.Fprintln(out, "  switch with /model (deepseek-v4.1-flash-eco is 0.27×, for batch work).")
	}
	fmt.Fprintln(out, "")
	return nil
}

// providerOption is one row in the wizard's provider menu.
type providerOption struct {
	id      string // matches --provider flag values + config keys
	label   string
	keyHint string // example key prefix shown next to the prompt
	docsURL string // where to get a key
}

var providerOptions = []providerOption{
	{"deepseek", "DeepSeek (recommended — full feature set)", "sk-", "https://platform.deepseek.com/api_keys"},
	{"anthropic", "Anthropic Claude", "sk-ant-", "https://console.anthropic.com/account/keys"},
	{"openai", "OpenAI GPT", "sk-", "https://platform.openai.com/api-keys"},
	{"gemini", "Google Gemini", "AIza", "https://aistudio.google.com/app/apikey"},
	{"opencode", "OpenCode Go (subscription — open-weight models)", "", "https://console.opencode.ai"},
	{"glm", "Zhipu GLM", "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx.", "https://open.bigmodel.cn/usercenter/apikeys"},
	{"opendesign", "OpenDesign Cloud (subscription — $120/mo allowance)", "sk-amr-", "https://open-design.ai/cloud/api-keys"},
}

func promptProvider(out io.Writer, scanner *bufio.Scanner) (string, error) {
	fmt.Fprintln(out, "  Step 1/2 — choose a provider:")
	for i, p := range providerOptions {
		fmt.Fprintf(out, "    %d) %s\n", i+1, p.label)
	}
	for {
		fmt.Fprint(out, "  > ")
		if !scanner.Scan() {
			return "", fmt.Errorf("setup: aborted at provider selection")
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			fmt.Fprintf(out, "  (enter a number 1–%d, or Ctrl+C to abort)\n", len(providerOptions))
			continue
		}
		// Accept both digit and provider name — power users will
		// type "deepseek" rather than hunt for the number.
		for i, p := range providerOptions {
			if line == fmt.Sprintf("%d", i+1) || strings.EqualFold(line, p.id) {
				fmt.Fprintln(out, "")
				return p.id, nil
			}
		}
		fmt.Fprintf(out, "  unrecognised choice %q — enter 1–%d or a provider name\n", line, len(providerOptions))
	}
}

func promptAPIKey(out io.Writer, scanner *bufio.Scanner, provider string) (string, error) {
	var opt providerOption
	for _, p := range providerOptions {
		if p.id == provider {
			opt = p
			break
		}
	}
	fmt.Fprintf(out, "  Step 2/2 — paste your %s API key:\n", opt.label)
	fmt.Fprintf(out, "    Get one from %s\n", opt.docsURL)
	if opt.id == "opencode" {
		// The lane has a better path than copy-paste: a browser device
		// login. Say so here — the wizard is exactly where a user who
		// doesn't know about `seek auth` will land first.
		fmt.Fprintln(out, "    No key handy? `seek auth opencode` logs in through the browser instead (recommended).")
	}
	if opt.keyHint != "" {
		fmt.Fprintf(out, "    Format usually starts with %q\n", opt.keyHint)
	}
	for {
		fmt.Fprint(out, "  > ")
		if !scanner.Scan() {
			return "", fmt.Errorf("setup: aborted at key entry")
		}
		key := strings.TrimSpace(scanner.Text())
		if key == "" {
			fmt.Fprintln(out, "  (empty — Ctrl+C to abort, or paste a key)")
			continue
		}
		return key, nil
	}
}

// pingDeepSeek sends a one-token chat completion to verify the key
// works. Treats any 2xx as success; non-2xx and network errors
// surface as the returned error.
func pingDeepSeek(ctx context.Context, apiKey string) error {
	c := deepseek.New(deepseek.WithAPIKey(apiKey))
	_, err := c.Chat(ctx, &deepseek.ChatRequest{
		Model: deepseek.ModelV41Flash,
		Messages: []deepseek.Message{
			{Role: deepseek.RoleUser, Content: "ping"},
		},
		MaxTokens: 1,
	})
	return err
}

func envVarFor(provider string) string {
	switch provider {
	case "deepseek":
		return "DEEPSEEK_API_KEY"
	case "anthropic":
		return "ANTHROPIC_API_KEY"
	case "openai":
		return "OPENAI_API_KEY"
	case "gemini":
		return "GEMINI_API_KEY"
	case "glm":
		return "GLM_API_KEY"
	case "opencode":
		return "OPENCODE_API_KEY"
	case "opendesign":
		return "OPENDESIGN_API_KEY"
	}
	return ""
}

// False when stdin is not a TTY: a script must get an error, not hang on an
// interactive prompt.
func shouldTriggerWizard() bool {
	if !stdinIsTTY(os.Stdin) {
		return false
	}
	for _, p := range providerOptions {
		if os.Getenv(envVarFor(p.id)) != "" {
			return false
		}
	}
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	for _, p := range providerOptions {
		if config.KeyFor(cfg, p.id) != "" {
			return false
		}
	}
	return true
}

// Not a character-device check: /dev/null and NUL are character devices too
// and would hang an unattended run on a paste prompt.
func stdinIsTTY(f *os.File) bool {
	return isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd())
}
