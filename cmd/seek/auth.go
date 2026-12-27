package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/opencodeauth"
)

// isTTY gates the paste prompt only: with a piped stdin the command names the
// env var instead of reading a stream that may never speak — the same "never
// hang an unattended run" rule the startup prompt obeys.
func runAuthCommand(args []string, in io.Reader, isTTY bool, out, errW io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "help", "-h", "--help":
			printAuthUsage(out)
			return nil
		}
	}

	cfg, cfgErr := config.Load()
	if cfgErr != nil {
		// A malformed config is a fatal, user-fixable state (config.Load's
		// own contract). Reporting it here beats prompting for a key that
		// Save would then write over garbage we never managed to parse.
		return cfgErr
	}

	if len(args) == 0 {
		printAuthStatus(cfg, out)
		fmt.Fprintln(out, "")
		fmt.Fprintln(out, "  Choose a lane: seek auth <provider>  (or seek auth opencode for a browser login)")
		return nil
	}

	target := strings.ToLower(strings.TrimSpace(args[0]))
	if target == "opencode" {
		// Browser login, --status and --logout keep their home in
		// opencodeauth; the flag surface there is the lane's contract.
		return opencodeauth.Run(args, out, errW)
	}

	opt, ok := providerOptionFor(target)
	if !ok {
		fmt.Fprintf(errW, "auth: unknown provider %q\n", args[0])
		fmt.Fprintf(errW, "valid: %s (key paste) or opencode (browser login)\n", strings.Join(keyLaneIDs(), ", "))
		return errors.New("auth: usage")
	}

	if !isTTY {
		fmt.Fprintf(errW, "auth: %s needs an interactive terminal to take a pasted key\n", opt.id)
		fmt.Fprintf(errW, "       in a script, export %s=... instead (env always wins over the config file)\n", envVarFor(opt.id))
		return errors.New("auth: not a terminal")
	}

	printAuthStatus(cfg, out)
	fmt.Fprintln(out, "")
	if env := envVarFor(opt.id); os.Getenv(env) != "" {
		// Saving here would look like a no-op: KeyFor reads env first, so
		// the pasted key loses to the exported one on every launch until
		// the export goes away. Say it before the prompt, not after.
		fmt.Fprintf(out, "  Note: %s is exported in this shell and OUTRANKS any saved key —\n", env)
		fmt.Fprintf(out, "        unset it (or export the new value) for the saved key to take effect.\n")
		fmt.Fprintln(out, "")
	}

	// One scanner for the whole exchange: the key prompt and the
	// "ping failed, press Enter" step share stdin. Handing each its own
	// bufio.Scanner would nest two readers over the same stream and lose
	// buffered bytes between them.
	scanner := bufio.NewScanner(in)
	key, err := promptAPIKey(out, scanner, opt.id)
	if err != nil {
		return err
	}
	return verifyAndSaveKey(context.Background(), opt.id, key, scanner, out, false)
}

// printAuthUsage is `seek auth help`. Mirrors the one-liner convention
// every other verb uses (`<command> help` has its detail).
func printAuthUsage(w io.Writer) {
	fmt.Fprint(w, `seek auth — credentials for a provider lane

Usage:
  seek auth [<provider>]           show which lane has a credential, and from where
  seek auth <provider>            paste (or replace) that lane's API key
  seek auth opencode [flags]      browser device login for the OpenCode Go lane

Key lanes: `+strings.Join(keyLaneIDs(), " | ")+`
OpenCode flags: --status | --logout | --org <workspace-id> | --no-browser

Notes:
  - `+"`seek --provider=X`"+` on an interactive launch prompts in place when that
    lane has no key; unattended lanes (-p / --json / --rpc / acp / goal /
    autopilot) keep failing with the plain error instead of hanging.
  - Adding a key never changes default_provider — only the first-run
    wizard does that.
`)
}

// The distinction matters — an env-var key outranks the config file
// (config.KeyFor's documented precedence), so a user who "saved a key" and
// still gets 401s is looking at the wrong source.
func printAuthStatus(cfg config.Config, out io.Writer) {
	fmt.Fprintln(out, "  Authentication status (env var > ~/.seek/config.json):")
	for _, p := range providerOptions {
		state := "not set"
		switch {
		case os.Getenv(envVarFor(p.id)) != "":
			state = "env " + envVarFor(p.id) + " (wins over any saved key)"
		case config.KeyFor(cfg, p.id) != "":
			state = "config file"
		}
		if p.id == "opencode" {
			if cred, ok := opencodeauth.Load(); ok && cred.Valid() {
				state += "; browser login stored"
			}
		}
		fmt.Fprintf(out, "    %-11s %s\n", p.id, state)
	}
}

// providerOptionFor looks a provider row up by id.
func providerOptionFor(id string) (providerOption, bool) {
	for _, p := range providerOptions {
		if p.id == id {
			return p, true
		}
	}
	return providerOption{}, false
}

// keyLaneIDs lists the lanes `seek auth <id>` can store a static key for
// (opencode is excluded: its preferred route is the browser login).
func keyLaneIDs() []string {
	var ids []string
	for _, p := range providerOptions {
		if p.id != "opencode" {
			ids = append(ids, p.id)
		}
	}
	return ids
}

// The leading "no <name> API key" phrase is wire format: tests and users' own
// scripts substring-match it.
func noKeyError(name, lane, envVar string) error {
	return fmt.Errorf("no %s API key — set %s, or run `seek auth %s` once in a terminal to save one", name, envVar, lane)
}

// missingKeyProvider returns the lane whose key the startup should prompt for,
// or "" when no in-place prompt applies.
//
// It fires ONLY for an explicit --provider flag: the auto-detect path is the
// first-run wizard's job (shouldTriggerWizard), and an implicit selection must
// keep its historical behaviour byte-for-byte.
//
// A config file we cannot parse yields "" as well: prompting would promise to
// save into a file we cannot read or preserve.
func missingKeyProvider(provFlag string, cfg config.Config, cfgErr error, interactive bool) string {
	if provFlag == "" || !interactive || cfgErr != nil {
		return ""
	}
	// compatible takes its key from unrelated env vars / a custom name and
	// needs --base-url; it has no wizard row and no canonical env var.
	opt, ok := providerOptionFor(provFlag)
	if !ok {
		return ""
	}
	switch opt.id {
	case "opencode":
		// The lane's recommended route is the browser device login
		// (`seek auth opencode`), which buildProvider's own error already
		// names. Forcing a paste here would be the worse path — and a
		// login is a multi-step OAuth exchange, not a prompt this helper
		// can drive.
		return ""
	}
	if config.KeyFor(cfg, provFlag) != "" {
		return ""
	}
	return provFlag
}

// Whether a launch may stop and prompt for a key. A TTY is not enough: acp,
// goal and autopilot are unattended. verb is flag.Args()[0], not argv[1],
// since a flag may precede the verb.
func startupKeyPromptAllowed(isTTY, tuiLaunch, autopilotLane bool, verb string) bool {
	if !isTTY || !tuiLaunch || autopilotLane {
		return false
	}
	switch verb {
	case "acp", "goal", "autopilot", "serve", "cron", "judge":
		// serve/cron/judge are dispatched before flag.Parse, so they rarely
		// reach here at all — listed so a future reordering cannot quietly
		// reopen the hang.
		return false
	}
	return true
}

// firstPositional is the verb lane's discriminator: the first non-flag
// argument flag.Parse stopped at, or "" when the launch is pure flags/TUI.
func firstPositional(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// promptMissingKey is the in-place guidance behind `seek --provider=X`
// on a TTY: same prompt + same persist path as the wizard, but it never
// touches default_provider (a one-off --provider selection must not
// become the machine default).
func promptMissingKey(ctx context.Context, provider string, in io.Reader, out io.Writer) error {
	fmt.Fprintln(out, "")
	fmt.Fprintf(out, "  %s has no credential on this machine — paste one now.\n", provider)
	fmt.Fprintln(out, "  (Ctrl+C to abort; nothing is written in that case.)")
	scanner := bufio.NewScanner(in)
	key, err := promptAPIKey(out, scanner, provider)
	if err != nil {
		return err
	}
	return verifyAndSaveKey(ctx, provider, key, scanner, out, false)
}
