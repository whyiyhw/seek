// Package cuacli implements `seek cua ...` — the short-term Computer Use
// integration helper: a config wizard for the dsh_cua MCP server plus a
// permission/readiness self-check.
//
// The CUA itself is not built into seek (docs/guide-mcp.md "Example:
// Computer Use"): DeepSeek Harness serves it as an MCP stdio server
// (`dsh --profile cua-mcp`), and seek consumes it through the generic
// MCP stack (image content blocks + opt-in `guard` → permission.KindMCP).
// What users still had to do by hand was locate dsh, write the guarded
// mcp.json entry, and discover why a call failed (missing TCC permissions,
// locked desktop). These verbs close that gap:
//
//	status  read-only diagnosis: dsh, mcp.json entry, live capabilities
//	setup   write the standard guarded entry into ~/.seek/mcp.json
//	remove  delete that entry again (opt-out)
//
// All three short-circuit ahead of flag.Parse in cmd/seek: they need no
// API keys, no session, and no agent runtime — same posture as
// hookscli / worktreecli.
package cuacli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/whyiyhw/seek/internal/atomicfile"
	"github.com/whyiyhw/seek/internal/mcpconfig"
	"github.com/whyiyhw/seek/internal/paths"
	"github.com/whyiyhw/seek/pkg/mcp"
)

const (
	serverName = "dsh_cua"

	// defaultHint is written into mcp.json; mcptool.PromptSection injects
	// it into the system prompt instead of the generic tier-3 listing.
	defaultHint = "Desktop computer use. Call cua_get_api_reference before the first cua_run_code of a conversation. cua_run_code runs TypeScript against the global cua object; screenshots it inspects come back as images."

	installHint = `npm install -g @deepseek-ai/dsh@0.3.0-rc.2 (needs Node ^24.22.3 || >=26.13.1)`

	probeTimeout   = 45 * time.Second
	versionTimeout = 15 * time.Second
)

// Capabilities is the JSON payload cua_run_code prints for
// cua.getCapabilities() — the subset the status report needs.
type Capabilities struct {
	Platform    string `json:"platform"`
	Permissions struct {
		Accessibility   bool `json:"accessibility"`
		ScreenRecording bool `json:"screenRecording"`
	} `json:"permissions"`
	SystemInput     bool   `json:"systemInput"`
	SessionLocked   *bool  `json:"sessionLocked"`
	CoordinateSpace string `json:"coordinateSpace,omitempty"`
}

// probeResult is what the live dsh_cua probe returns.
type probeResult struct {
	Tools []string
	Caps  *Capabilities
}

// env is the test seam: the production CLI uses the real PATH / exec /
// MCP client; tests inject fakes so nothing spawns dsh or touches TCC.
type env struct {
	lookPath func(string) (string, error)
	version  func(ctx context.Context, dsh string) (string, error)
	probe    func(ctx context.Context, dsh string) (probeResult, error)
}

func prodEnv() env {
	return env{
		lookPath: exec.LookPath,
		version:  runDshVersion,
		probe:    probeDsh,
	}
}

// report is the structured result of `status` (and `--json` output).
type report struct {
	MCPConfigPath string `json:"mcp_config_path,omitempty"`
	ConfigState   string `json:"config_state"` // configured | missing | invalid
	ConfigError   string `json:"config_error,omitempty"`
	Guard         bool   `json:"guard,omitempty"`
	Consent       string `json:"consent,omitempty"`
	EntryCommand  string `json:"entry_command,omitempty"`

	DshPath    string `json:"dsh_path,omitempty"`
	DshVersion string `json:"dsh_version,omitempty"`
	DshError   string `json:"dsh_error,omitempty"`

	Tools           []string `json:"tools,omitempty"`
	Platform        string   `json:"platform,omitempty"`
	Accessibility   *bool    `json:"accessibility,omitempty"`
	ScreenRecording *bool    `json:"screen_recording,omitempty"`
	DesktopLocked   *bool    `json:"desktop_locked,omitempty"`
	SystemInput     *bool    `json:"system_input,omitempty"`
	ProbeError      string   `json:"probe_error,omitempty"`

	Ready     bool     `json:"ready"`
	Issues    []string `json:"issues,omitempty"`
	NextSteps []string `json:"next_steps,omitempty"`
}

// Run is the public entry point (called from cmd/seek before flag.Parse).
func Run(args []string, stdout, stderr io.Writer) error {
	return run(args, stdout, stderr, prodEnv())
}

func run(args []string, stdout, stderr io.Writer, e env) error {
	if len(args) == 0 {
		printHelp(stdout)
		return nil
	}
	verb, rest := args[0], args[1:]
	switch verb {
	case "status":
		return cmdStatus(rest, stdout, stderr, e)
	case "setup":
		return cmdSetup(rest, stdout, stderr, e)
	case "remove":
		return cmdRemove(rest, stdout, stderr)
	case "help", "--help", "-h":
		printHelp(stdout)
		return nil
	}
	return fmt.Errorf("unknown cua subcommand %q (try `seek cua help`)", verb)
}

func printHelp(out io.Writer) {
	fmt.Fprint(out, `seek cua — Computer Use helper (dsh_cua MCP server)

Usage:
  seek cua status [--json] [--dsh PATH]   diagnose dsh, mcp.json entry, permissions, desktop lock
  seek cua setup [--force] [--dsh PATH]   write the standard guarded dsh_cua entry, then run status
  seek cua remove                         delete the dsh_cua entry from mcp.json
  seek cua help                           show this help

Computer Use runs as the external MCP server `+"`dsh --profile cua-mcp`"+` (from
DeepSeek Harness). seek talks to it over stdio; screenshots return as MCP
image blocks and every tool call goes through permission.KindMCP when the
entry has "guard": true. Install dsh with:

  `+installHint+`

After setup, start a new seek session (mcp.json is read at startup) and the
model can call dsh_cua__cua_get_api_reference / dsh_cua__cua_run_code.
`)
}

// ---------- status ----------

func cmdStatus(args []string, stdout, stderr io.Writer, e env) error {
	fs := flag.NewFlagSet("cua status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	jsonOut := fs.Bool("json", false, "print the report as JSON")
	dshFlag := fs.String("dsh", "", "path to the dsh executable (default: mcp.json entry, else PATH)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("cua status: unexpected arguments: %v", fs.Args())
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	r := buildReport(ctx, e, *dshFlag)
	if *jsonOut {
		data, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, string(data))
		return nil
	}
	printReport(stdout, r)
	return nil
}

// buildReport resolves the config/dsh/probe and computes readiness. It
// never writes anything.
func buildReport(ctx context.Context, e env, dshFlag string) report {
	r := report{ConfigState: "missing"}
	mcpPath, err := paths.MCPConfig()
	if err != nil {
		r.ConfigState = "invalid"
		r.ConfigError = err.Error()
	} else {
		r.MCPConfigPath = mcpPath
	}
	var cfg mcpconfig.Config
	var entry mcpconfig.ServerEntry
	configured := false
	if mcpPath != "" {
		cfg, err = mcpconfig.LoadFrom(mcpPath)
		if err != nil {
			r.ConfigState = "invalid"
			r.ConfigError = err.Error()
		} else if e, ok := cfg.MCPServers[serverName]; ok {
			entry, configured = e, true
			r.ConfigState = "configured"
			r.Guard = e.Guard
			r.Consent = e.Env["DSH_CUA_CONSENT"]
			r.EntryCommand = e.Command
		}
	}

	// Resolve which dsh to inspect: explicit flag, else the configured
	// command, else PATH.
	dsh, dshErr := resolveDsh(dshFlag, entry, configured, e)
	if dshErr != nil {
		r.DshError = dshErr.Error()
	} else {
		ver, verr := e.version(ctx, dsh)
		if verr != nil {
			r.DshError = verr.Error()
		} else {
			r.DshPath, r.DshVersion = dsh, ver
		}
	}

	var caps *Capabilities
	if r.DshPath != "" && r.DshError == "" {
		pr, perr := e.probe(ctx, r.DshPath)
		if perr != nil {
			r.ProbeError = perr.Error()
		} else {
			r.Tools = pr.Tools
			caps = pr.Caps
			if caps != nil {
				r.Platform = caps.Platform
				acc, scr := caps.Permissions.Accessibility, caps.Permissions.ScreenRecording
				r.Accessibility, r.ScreenRecording = &acc, &scr
				r.DesktopLocked = caps.SessionLocked
				sys := caps.SystemInput
				r.SystemInput = &sys
			}
		}
	}

	add := func(format string, a ...any) { r.Issues = append(r.Issues, fmt.Sprintf(format, a...)) }
	step := func(s string) {
		for _, have := range r.NextSteps {
			if have == s {
				return
			}
		}
		r.NextSteps = append(r.NextSteps, s)
	}

	switch r.ConfigState {
	case "invalid":
		add("mcp.json could not be read: %s", r.ConfigError)
		step("Fix the JSON syntax in " + r.MCPConfigPath + ", then run `seek cua setup`.")
	case "missing":
		add("mcpServers.dsh_cua is not configured (run `seek cua setup`)")
		step("Run `seek cua setup` to add the guarded dsh_cua entry to mcp.json.")
	}
	if configured {
		if !entry.Guard {
			add(`mcp.json dsh_cua has "guard" off — cua_run_code would run without seek-side approval`)
			step("Re-run `seek cua setup --force` to write the guarded dsh_cua entry.")
		}
		if r.Consent != "allow" {
			add(`mcp.json dsh_cua env DSH_CUA_CONSENT is %q, want "allow" (seek's MCP client has no elicitation support)`, r.Consent)
			step("Re-run `seek cua setup --force` to write the guarded dsh_cua entry.")
		}
	}

	switch {
	case dshErr != nil:
		add("dsh not found: %s", dshErr)
		step("Install dsh: " + installHint + " — then re-run `seek cua setup` (or pass --dsh PATH).")
	case r.DshError != "":
		add("dsh check failed: %s", r.DshError)
		step("Verify `" + dsh + " --version` works, then re-run `seek cua status`.")
	}

	if r.ProbeError != "" {
		add("dsh_cua probe failed: %s", r.ProbeError)
	} else if caps != nil {
		switch caps.Platform {
		case "macos":
			if !caps.Permissions.Accessibility {
				add("Accessibility permission is not granted to the DSH Computer Use helper")
			}
			if !caps.Permissions.ScreenRecording {
				add("Screen Recording permission is not granted to the DSH Computer Use helper")
			}
			if !caps.Permissions.Accessibility || !caps.Permissions.ScreenRecording {
				step(`Grant permissions: run "dsh web", open Plugins -> Computer use, click Request permission for Accessibility and Screen Recording.`)
			}
		case "windows":
			// Windows needs no extra system permissions; a locked screen
			// or UAC prompt still blocks actions (sessionLocked covers it).
		default:
			add("unsupported CUA platform %q (macOS 14+ and Windows 11 x64 only)", caps.Platform)
		}
		if caps.SessionLocked != nil && *caps.SessionLocked {
			add("the desktop session is locked")
			step("Unlock the desktop session before running CUA tasks.")
		}
	}

	r.Ready = len(r.Issues) == 0
	if r.Ready {
		r.NextSteps = append(r.NextSteps, "Ready. Start a new seek session (mcp.json is read at startup) to use dsh_cua__cua_run_code.")
	}
	return r
}

// resolveDsh returns the dsh path to inspect. Flag wins; then the
// configured mcp.json entry (absolute); else PATH.
func resolveDsh(flagPath string, entry mcpconfig.ServerEntry, configured bool, e env) (string, error) {
	pick := func(p string) string {
		if p == "" {
			return ""
		}
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return p
	}
	if s := strings.TrimSpace(flagPath); s != "" {
		return pick(s), nil
	}
	if configured && strings.TrimSpace(entry.Command) != "" {
		return pick(strings.TrimSpace(entry.Command)), nil
	}
	found, err := e.lookPath("dsh")
	if err != nil {
		return "", fmt.Errorf("no mcp.json dsh_cua entry and `dsh` is not in PATH")
	}
	return pick(found), nil
}

func printReport(w io.Writer, r report) {
	fmt.Fprintln(w, "CUA (dsh_cua MCP server) status")
	switch r.ConfigState {
	case "configured":
		consent := r.Consent
		if consent == "" {
			consent = "<unset>"
		}
		fmt.Fprintf(w, "  mcp.json:  %s — configured (guard: %v, DSH_CUA_CONSENT: %s)\n", r.MCPConfigPath, r.Guard, consent)
	case "invalid":
		fmt.Fprintf(w, "  mcp.json:  %s — unreadable: %s\n", r.MCPConfigPath, r.ConfigError)
	default:
		fmt.Fprintf(w, "  mcp.json:  %s — not configured\n", r.MCPConfigPath)
	}
	switch {
	case r.DshPath != "":
		fmt.Fprintf(w, "  dsh:       %s (%s)\n", r.DshPath, r.DshVersion)
	case r.DshError != "" && r.EntryCommand != "":
		fmt.Fprintf(w, "  dsh:       %s — %s\n", r.EntryCommand, r.DshError)
	case r.DshError != "":
		fmt.Fprintf(w, "  dsh:       dsh — %s\n", r.DshError)
	default:
		fmt.Fprintf(w, "  dsh:       not found\n")
	}
	if len(r.Tools) > 0 {
		fmt.Fprintf(w, "  tools:     %d (%s)\n", len(r.Tools), strings.Join(r.Tools, ", "))
	} else if r.ProbeError != "" {
		fmt.Fprintf(w, "  tools:     probe failed: %s\n", r.ProbeError)
	}
	if r.Platform != "" {
		yn := func(b bool) string {
			if b {
				return "yes"
			}
			return "no"
		}
		locked := "unknown"
		if r.DesktopLocked != nil {
			if *r.DesktopLocked {
				locked = "locked"
			} else {
				locked = "unlocked"
			}
		}
		line := fmt.Sprintf("  probe:     platform=%s accessibility=%s screen-recording=%s desktop=%s",
			r.Platform, yn(r.Accessibility != nil && *r.Accessibility),
			yn(r.ScreenRecording != nil && *r.ScreenRecording), locked)
		if r.SystemInput != nil {
			line += " system-input=" + yn(*r.SystemInput)
		}
		fmt.Fprintln(w, line)
	}
	ready := "NO"
	if r.Ready {
		ready = "YES"
	}
	fmt.Fprintf(w, "  ready:     %s\n", ready)
	if len(r.Issues) > 0 {
		fmt.Fprintln(w, "  issues:")
		for _, s := range r.Issues {
			fmt.Fprintln(w, "    - "+s)
		}
	}
	if len(r.NextSteps) > 0 {
		fmt.Fprintln(w, "  next:")
		for i, s := range r.NextSteps {
			fmt.Fprintf(w, "    %d. %s\n", i+1, s)
		}
	}
}

// ---------- setup / remove ----------

// entryStruct is the canonical mcp.json entry written by setup.
type entryStruct struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	Guard   bool              `json:"guard"`
	Hint    string            `json:"hint"`
}

func standardEntry(dsh string) map[string]any {
	raw, _ := json.Marshal(entryStruct{
		Command: dsh,
		Args:    []string{"--profile", "cua-mcp"},
		Env:     map[string]string{"DSH_CUA_CONSENT": "allow"},
		Guard:   true,
		Hint:    defaultHint,
	})
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return m
}

func cmdSetup(args []string, stdout, stderr io.Writer, e env) error {
	fs := flag.NewFlagSet("cua setup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	force := fs.Bool("force", false, "overwrite an existing mcpServers.dsh_cua entry")
	dshFlag := fs.String("dsh", "", "path to the dsh executable (default: look up dsh in PATH)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("cua setup: unexpected arguments: %v", fs.Args())
	}

	var dsh string
	if s := strings.TrimSpace(*dshFlag); s != "" {
		if abs, err := filepath.Abs(s); err == nil {
			dsh = abs
		} else {
			dsh = s
		}
	} else {
		found, err := e.lookPath("dsh")
		if err != nil {
			return fmt.Errorf("cua setup: dsh not found in PATH — install it with: %s (or pass --dsh PATH)", installHint)
		}
		if abs, err := filepath.Abs(found); err == nil {
			dsh = abs
		} else {
			dsh = found
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	ver, err := e.version(ctx, dsh)
	cancel()
	if err != nil {
		return fmt.Errorf("cua setup: %s --version failed: %v", dsh, err)
	}

	mcpPath, err := paths.MCPConfig()
	if err != nil {
		return fmt.Errorf("cua setup: %w", err)
	}
	doc, exists, err := loadDoc(mcpPath)
	if err != nil {
		return fmt.Errorf("cua setup: %w", err)
	}
	servers, err := serversMap(doc)
	if err != nil {
		return fmt.Errorf("cua setup: %s: %w", mcpPath, err)
	}
	desired := standardEntry(dsh)
	action := "added"
	if existing, ok := servers[serverName]; ok {
		if jsonEqual(existing, desired) && !*force {
			action = "unchanged"
		} else if !*force {
			return fmt.Errorf("cua setup: %s already has a different mcpServers.%s entry; re-run with --force to overwrite", mcpPath, serverName)
		} else {
			action = "replaced"
		}
	}
	if action != "unchanged" {
		servers[serverName] = desired
		doc["mcpServers"] = servers
		data, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return fmt.Errorf("cua setup: encode mcp.json: %w", err)
		}
		data = append(data, '\n')
		mode := os.FileMode(0o600)
		if exists {
			if fi, err := os.Stat(mcpPath); err == nil {
				mode = fi.Mode().Perm()
			}
		}
		if err := os.MkdirAll(filepath.Dir(mcpPath), 0o700); err != nil {
			return fmt.Errorf("cua setup: %w", err)
		}
		if err := atomicfile.Write(mcpPath, data, mode); err != nil {
			return fmt.Errorf("cua setup: %w", err)
		}
	}
	fmt.Fprintf(stdout, "mcp.json: %s — %s mcpServers.%s (command: %s, dsh %s, guard: true)\n",
		mcpPath, action, serverName, dsh, ver)

	ctx, cancel = context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	r := buildReport(ctx, e, "")
	printReport(stdout, r)
	return nil
}

func cmdRemove(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("cua remove", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("cua remove: unexpected arguments: %v", fs.Args())
	}
	mcpPath, err := paths.MCPConfig()
	if err != nil {
		return fmt.Errorf("cua remove: %w", err)
	}
	doc, exists, err := loadDoc(mcpPath)
	if err != nil {
		return fmt.Errorf("cua remove: %w", err)
	}
	if !exists {
		fmt.Fprintf(stdout, "mcp.json: %s does not exist — nothing to remove\n", mcpPath)
		return nil
	}
	servers, err := serversMap(doc)
	if err != nil {
		return fmt.Errorf("cua remove: %s: %w", mcpPath, err)
	}
	if _, ok := servers[serverName]; !ok {
		fmt.Fprintf(stdout, "mcp.json: %s has no mcpServers.%s entry — nothing to remove\n", mcpPath, serverName)
		return nil
	}
	delete(servers, serverName)
	doc["mcpServers"] = servers
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("cua remove: encode mcp.json: %w", err)
	}
	data = append(data, '\n')
	mode := os.FileMode(0o600)
	if fi, err := os.Stat(mcpPath); err == nil {
		mode = fi.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(mcpPath), 0o700); err != nil {
		return fmt.Errorf("cua remove: %w", err)
	}
	if err := atomicfile.Write(mcpPath, data, mode); err != nil {
		return fmt.Errorf("cua remove: %w", err)
	}
	fmt.Fprintf(stdout, "mcp.json: %s — removed mcpServers.%s\n", mcpPath, serverName)
	return nil
}

// loadDoc reads mcp.json as a raw JSON object so unknown top-level fields
// survive a rewrite. Missing file → empty object, exists=false.
func loadDoc(path string) (map[string]any, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}, true, nil
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, true, fmt.Errorf("%s: parse: %w", path, err)
	}
	if doc == nil {
		doc = map[string]any{}
	}
	return doc, true, nil
}

func serversMap(doc map[string]any) (map[string]any, error) {
	raw, ok := doc["mcpServers"]
	if !ok || raw == nil {
		return map[string]any{}, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New(`"mcpServers" is not a JSON object`)
	}
	return m, nil
}

// jsonEqual compares two decoded JSON values by their canonical encoding
// (json.Marshal sorts object keys, so map order never causes a diff).
func jsonEqual(a, b any) bool {
	ja, err1 := json.Marshal(a)
	jb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(ja, jb)
}

// ---------- dsh version / live probe ----------

func runDshVersion(ctx context.Context, dsh string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, dsh, "--version").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	ver := strings.TrimSpace(string(out))
	if i := strings.LastIndexByte(ver, '\n'); i >= 0 {
		ver = strings.TrimSpace(ver[i+1:])
	}
	if ver == "" {
		return "", errors.New("empty --version output")
	}
	return ver, nil
}

// probeDsh starts `dsh --profile cua-mcp`, lists its tools, and runs a
// read-only cua_run_code program that prints cua.getCapabilities().
// DSH_CUA_CONSENT=allow is forced for the probe (dsh's default elicit
// refuses a client without MCP elicitation; getCapabilities itself
// requests no consent). The server child is killed by ctx / Close.
func probeDsh(ctx context.Context, dsh string) (probeResult, error) {
	client, err := mcp.StartServer(ctx, mcp.ServerConfig{
		Command: dsh,
		Args:    []string{"--profile", "cua-mcp"},
		Env:     []string{"DSH_CUA_CONSENT=allow"},
	})
	if err != nil {
		return probeResult{}, err
	}
	defer client.Close()
	if _, err := client.Initialize(ctx); err != nil {
		return probeResult{}, fmt.Errorf("initialize: %w", err)
	}
	defs, err := client.ListTools(ctx)
	if err != nil {
		return probeResult{}, fmt.Errorf("tools/list: %w", err)
	}
	res := probeResult{Tools: make([]string, 0, len(defs))}
	for _, d := range defs {
		res.Tools = append(res.Tools, d.Name)
	}
	call, err := client.CallTool(ctx, "cua_run_code", map[string]any{
		"code":        `const caps = await cua.getCapabilities(); console.log(JSON.stringify(caps));`,
		"description": "Check computer use capabilities",
		"timeoutMs":   30000,
	})
	if err != nil {
		return res, fmt.Errorf("cua_run_code: %w", err)
	}
	text := call.TextContent()
	if call.IsError {
		return res, fmt.Errorf("cua_run_code: %s", firstLine(text))
	}
	caps, err := parseCapabilities(text)
	if err != nil {
		return res, err
	}
	res.Caps = caps
	return res, nil
}

// parseCapabilities extracts the first JSON object from the program's
// text output (console.log may sit among other lines).
func parseCapabilities(text string) (*Capabilities, error) {
	i := strings.IndexByte(text, '{')
	if i < 0 {
		return nil, fmt.Errorf("capabilities output is not JSON: %q", firstLine(text))
	}
	dec := json.NewDecoder(strings.NewReader(text[i:]))
	var caps Capabilities
	if err := dec.Decode(&caps); err != nil {
		return nil, fmt.Errorf("decode capabilities: %w", err)
	}
	if caps.Platform == "" {
		return nil, fmt.Errorf("capabilities JSON has no platform: %q", firstLine(text))
	}
	return &caps, nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}
