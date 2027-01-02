package tui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/whyiyhw/seek/internal/cache"
	"github.com/whyiyhw/seek/internal/checkpoint"
	"github.com/whyiyhw/seek/internal/childenv"
	"github.com/whyiyhw/seek/internal/config"
	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/hookscli"
	"github.com/whyiyhw/seek/internal/i18n"
	"github.com/whyiyhw/seek/internal/keymap"
	"github.com/whyiyhw/seek/internal/memorycli"
	"github.com/whyiyhw/seek/internal/paths"
	"github.com/whyiyhw/seek/internal/pricing"
	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/internal/skill"
	"github.com/whyiyhw/seek/internal/skillcli"
	"github.com/whyiyhw/seek/internal/skilldistill"
	"github.com/whyiyhw/seek/internal/skillstats"
	"github.com/whyiyhw/seek/internal/subagent"
	"github.com/whyiyhw/seek/internal/uitrace"
	"github.com/whyiyhw/seek/internal/upgrade"
)

// Returning a struct rather than mutating m.history directly lets the command
// logic stay pure and trivially testable in inline mode where there is no
// in-process history buffer.
type cmdResult struct {
	text  string
	quit  bool
	clear bool
	extra tea.Cmd
}

type command struct {
	names       []string // first entry is canonical, rest are aliases
	usage       string
	description string
	// subcommands, when non-empty, drives generic "/<cmd> <verb>" Tab
	// completion (a second-level verb picker) — see updateCommandMenu's
	// generic branch. Leave nil for commands that take freeform args or own a
	// bespoke picker (/model, /effort, /skill).
	subcommands []modelChoice
	handler     func(m *Model, args string) cmdResult
}

func allCommands() []command {
	return []command{
		{names: []string{"/help", "/?"}, usage: "/help", description: "Show this help.", handler: cmdHelp},
		{names: []string{"/keys"}, usage: "/keys", description: "Show the active keymap (including any ~/.seek/keybindings.toml overrides).", handler: cmdKeys},
		{names: []string{"/clear", "/new"}, usage: "/clear", description: "Start a fresh conversation (saves the current session, opens a new one, clears the screen). Ctrl+L if you only want to blank the visible terminal without resetting state.", handler: cmdNew},
		{names: []string{"/model"}, usage: "/model [id|refresh]", description: "Switch the active model. No args opens a picker; pass an id to skip it (e.g. /model deepseek-flash); `refresh` re-fetches the OpenCode Go catalogue.", handler: cmdModel},
		{names: []string{"/exit", "/quit", "/q"}, usage: "/exit", description: "Save the current session and quit seek.", handler: cmdQuit},
		{names: []string{"/effort"}, usage: "/effort [off|high|max]", description: "Set DeepSeek reasoning_effort for this session. No args opens a picker. off clears the override; high/max force Thinking on and tune the depth. Under the default --max-tokens, max also raises the per-call completion cap to 64k (reasoning draws from the same budget) — clamped to the model's own output ceiling on lanes that cap lower.", handler: cmdEffort},
		{names: []string{"/yolo"}, usage: "/yolo", description: "Toggle --yolo for the rest of this session.", handler: cmdYolo},
		{names: []string{"/plan"}, usage: "/plan", description: "Toggle plan mode (read-only exploration) for the rest of this session.", handler: cmdPlan},
		{names: []string{"/goal"}, usage: "/goal [<condition> | clear]", description: "Work autonomously until a condition is met: each turn a cheap model judges whether <condition> holds; if not, seek continues. No args shows status; `clear` stops. Esc also stops.", handler: cmdGoal},
		{names: []string{"/review"}, usage: "/review [branch]", description: "Code review working-tree changes (shorthand for /code-review quick). No args opens a picker; pass a branch name to diff against it instead.", handler: cmdReview},
		{names: []string{"/code-review"}, usage: "/code-review [quick|thorough] [--fix] [--comment] [branch]", description: "Code-review the diff at a chosen effort level (quick: terse, high-confidence blocking bugs; thorough: exhaustive incl. long-tail design findings). --fix applies findings via plan-mode propose; --comment posts inline PR comments (needs gh).", handler: cmdCodeReview},
		{names: []string{"/branch"}, usage: "/branch", description: "Fork this session: new ID, parent link, copy of history. Parent left intact on disk.", handler: cmdBranch},
		{names: []string{"/compact"}, usage: "/compact", description: "Summarise prior history into one message to free up context.", handler: cmdCompact},
		{names: []string{"/distill"}, usage: "/distill [--dry-run]", description: "Thinking-mode-extract project-level decisions from this session into M memory (per-candidate y/n/e review). --dry-run previews the skill-draft funnel only: layer verdicts + draft previews, nothing written.", handler: cmdDistill},
		{names: []string{"/skill"}, usage: "/skill <verb> [args]", description: "Use or manage skills. `use <name>` arms next message (or fire with inline task); install/list/status/stats/uninstall/update/help mirror the CLI; `drafts` is the review inbox (list/show/approve/reject).", handler: cmdSkillCLI},
		{names: []string{"/skills"}, usage: "/skills [--used]", description: "List loaded skills, or --used to see which were called in this session.", handler: cmdSkills},
		{names: []string{"/memory"}, usage: "/memory <verb> [args]", description: "Inspect project memory (mirrors the `seek memory` CLI: list, show, search, archive).", subcommands: []modelChoice{
			{"list", "list — every memory entry with scope and age"},
			{"show", "show <name> — full text of one entry"},
			{"search", "search <query> — substring search across entries"},
			{"archive", "archive <name> — retire an entry (kept on disk)"},
		}, handler: cmdMemoryCLI},
		{names: []string{"/hooks"}, usage: "/hooks [verb]", description: "Inspect shell hooks (mirrors `seek hooks` CLI: list, check, trust, audit). Default verb = list.", subcommands: []modelChoice{
			{"list", "list — configured shell hooks and their events"},
			{"check", "check — dry-run validate hook scripts (bash -n)"},
			{"trust", "trust <id> — mark a hook trusted to run"},
			{"audit", "audit — recent hook trust/exec decisions"},
		}, handler: cmdHooksCLI},
		{names: []string{"/steer", "/s"}, usage: "/steer [text]", description: "Interrupt the assistant and send new instructions. Text arg submits immediately; bare command promotes the queued message to an interrupt.", handler: cmdSteer},
		{names: []string{"/setup"}, usage: "/setup", description: "Re-run the API-key wizard. Saves to ~/.seek/config.json.", handler: cmdSetup},
		// View-layer language switch (docs/prd/feature-i18n.md). Only
		// prose the human reads follows it; LLM-visible strings and the
		// status bar stay English by design.
		{names: []string{"/lang"}, usage: "/lang [en|zh]", description: "Show or switch the interface language (view text only — model-facing text and the status bar stay English). Persists to ~/.seek/config.json; SEEK_LANG overrides per-launch.", handler: cmdLang},
		{names: []string{"/diagnose"}, usage: "/diagnose", description: "Print a diagnostic report with version, OS, provider, config and session metadata — paste into bug reports.", handler: cmdDiagnose},
		{names: []string{"/upgrade"}, usage: "/upgrade [--force] [--dry-run]", description: "Download the latest release and replace this binary in place.", handler: cmdUpgrade},
		// v3 柱 A checkpoint surface (PRD docs/prd/archive/feature-checkpoint.md §4.2).
		{names: []string{"/checkpoints"}, usage: "/checkpoints", description: "List git checkpoints for this session (the per-turn working-tree snapshots seek wrote before destructive actions).", handler: cmdCheckpoints},
		// v5 柱 G subagent surface (PRD docs/prd/archive/feature-subagent.md §4.2).
		// M11.0 ships a read-only text table; interactive picker
		// (Enter for detail / `k` to kill) lands in a v0.6.x dot.
		{names: []string{"/agents"}, usage: "/agents [--all|types]", description: "List subagents in this project: spawn time, type, mode, status, tokens, description. `types` lists defined agent types (built-in + .seek/agents). Read-only in M11.0; killing active subagents from here lands with the picker upgrade.", handler: cmdAgents},
		// v5 柱 G M11.1 worktree surface (feature-subagent.md §3.8 + §4.2).
		// Read-only listing; create/cleanup go through the
		// enter/exit_worktree tools or `seek worktree gc` CLI.
		{names: []string{"/worktrees"}, usage: "/worktrees", description: "List seek-managed git worktrees: ID, branch, path. Includes worktrees from prior sessions (reads `git worktree list --porcelain` and filters to ~/.seek/projects/<pid>/worktrees/).", handler: cmdWorktrees},
		{names: []string{"/restore"}, usage: "/restore [last|<turn>]", description: "Restore the working tree to a git checkpoint. No args = last; pass a turn number for a specific one. HEAD is NOT moved; --force needed if working tree is dirty.", handler: cmdRestore},
		{names: []string{"/undo"}, usage: "/undo [<path>]", description: "Undo the most recent write/edit (file checkpoint). With a path: undo the most recent change to that file. Refuses if the file was modified externally; pass --force to override.", handler: cmdUndo},
		{names: []string{"/redo"}, usage: "/redo [<path>]", description: "Redo the most recently undone write/edit. Truncated by a fresh write/edit (classic editor semantics).", handler: cmdRedo},
	}
}

// dispatchCommand parses a /-prefixed input and runs the matching
// command. Returns true if input was a command (handled), false if the
// caller should treat input as a normal prompt to send to the agent.
func dispatchCommand(m *Model, input string) (handled bool, cmd tea.Cmd) {
	if !strings.HasPrefix(input, "/") {
		return false, nil
	}

	parts := strings.SplitN(input, " ", 2)
	name := strings.TrimSpace(parts[0])
	var args string
	if len(parts) > 1 {
		args = strings.TrimSpace(parts[1])
	}

	for _, c := range allCommands() {
		for _, n := range c.names {
			if n == name {
				res := c.handler(m, args)
				var printCmd tea.Cmd
				if res.text != "" {
					printCmd = m.appendHistory(res.text)
				}
				baseCmd := resultToCmd(res)
				if printCmd == nil {
					return true, baseCmd
				}
				if baseCmd == nil {
					return true, printCmd
				}
				return true, tea.Sequence(printCmd, baseCmd)
			}
		}
	}

	text := styleMuted.Render(i18n.T("cmd.unknown", name))
	return true, m.appendHistory(text)
}

func resultToCmd(r cmdResult) tea.Cmd {
	// r.text is committed to history by dispatchCommand BEFORE this is called
	// — bubbletea tea.Println is no longer used for committed content under
	// alt-screen mode (where it would land in the unseen main screen and only
	// flush on exit).
	var cmds []tea.Cmd
	if r.clear {
		cmds = append(cmds, tea.ClearScreen)
	}
	if r.quit {
		cmds = append(cmds, tea.Quit)
	}
	if r.extra != nil {
		cmds = append(cmds, r.extra)
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

// helpTopicChoices is the curated picker shown when /help is invoked
// without arguments. Mirrors the /model /effort picker pattern.
func helpTopicChoices() []modelChoice {
	return []modelChoice{
		{"all", "Show all help (commands + keys + about)"},
		{"commands", "List all slash commands"},
		{"keys", "Show key bindings"},
		{"about", "About seek — version, license, links"},
	}
}

func cmdHelp(m *Model, args string) cmdResult {
	if args != "" {
		// Args path: show the specified help topic directly.
		m.helpOverlayOpen = true
		m.helpContent = buildHelpTopic(m.keymap(), args)
		return cmdResult{}
	}

	// No args: open the topic picker — mirrors /model (no arg → picker).
	m.modelPickerFiltered = helpTopicChoices()
	m.modelPickerSelected = 0
	m.modelPickerOpen = true
	m.pickerPurpose = "help-topic"
	return cmdResult{}
}

func cmdKeys(m *Model, _ string) cmdResult {
	m.helpOverlayOpen = true
	m.helpContent = buildHelpTopic(m.keymap(), "keys")
	return cmdResult{}
}

func buildHelpTopic(km *keymap.KeyMap, topic string) string {
	var sb strings.Builder
	switch topic {
	case "all":
		sb.WriteString(styleHeader.Render("seek — help"))
		sb.WriteString("\n\n")
		sb.WriteString(buildHelpCommandsSection())
		sb.WriteString("\n")
		sb.WriteString(buildHelpKeysSection(km))
	case "commands":
		sb.WriteString(buildHelpCommandsSection())
	case "keys":
		sb.WriteString(buildHelpKeysSection(km))
	case "about":
		sb.WriteString(buildHelpAboutSection())
	default:
		sb.WriteString(styleHeader.Render("seek — help"))
		sb.WriteString("\n\n")
		sb.WriteString(buildHelpCommandsSection())
		sb.WriteString("\n")
		sb.WriteString(buildHelpKeysSection(km))
	}
	return sb.String()
}

func buildHelpCommandsSection() string {
	var sb strings.Builder
	sb.WriteString(styleStatusOffPeak.Render(" Commands "))
	sb.WriteString("\n")
	cmds := allCommands()
	sort.Slice(cmds, func(i, j int) bool { return cmds[i].usage < cmds[j].usage })
	for _, c := range cmds {
		names := strings.Join(c.names, ", ")
		sb.WriteString(fmt.Sprintf("  %-22s  %s\n", names, c.description))
	}
	return sb.String()
}

func buildHelpKeysSection(km *keymap.KeyMap) string {
	var sb strings.Builder
	sb.WriteString(styleStatusOffPeak.Render(" Keys "))
	sb.WriteString("\n")
	// Non-rebindable keys (textarea native + bracketed paste) — list
	// first so users know what NOT to try rebinding via keybindings.toml.
	sb.WriteString(fmt.Sprintf("  %-22s  %s\n", "Ctrl+J", "Insert newline in input (every terminal)"))
	sb.WriteString(fmt.Sprintf("  %-22s  %s\n", "Shift+Enter", "Insert newline (terminals reporting modifiers; else sends)"))
	sb.WriteString(fmt.Sprintf("  %-22s  %s\n", "Tab", "Picker accept / completion (reserved)"))
	// Rebindable actions: render from snapshot so user overrides surface.
	for _, b := range km.Snapshot() {
		label := b.Key
		if b.Source == "user" {
			label += " *"
		}
		sb.WriteString(fmt.Sprintf("  %-22s  %s\n", label, b.Description))
	}
	sb.WriteString("\n")
	sb.WriteString(styleMuted.Render("  * = customised in ~/.seek/keybindings.toml"))
	sb.WriteString("\n")
	sb.WriteString(styleMuted.Render("  See `seek keys actions` for the full rebindable list."))
	sb.WriteString("\n")
	return sb.String()
}

func buildHelpAboutSection() string {
	var sb strings.Builder
	sb.WriteString(styleHeader.Render("seek"))
	sb.WriteString("\n\n")
	sb.WriteString(styleMuted.Render("  Terminal AI coding agent"))
	sb.WriteString("\n\n")
	sb.WriteString(fmt.Sprintf("  Version: %s\n", VersionString()))
	sb.WriteString("  License: MIT\n")
	sb.WriteString("  \n")
	sb.WriteString("  https://github.com/whyiyhw/seek\n")
	return sb.String()
}

// cmdNew is also bound to /clear — both names invoke the same reset-then-blank
// behavior. This matches the dominant AI-CLI convention (Claude Code, etc.)
// where /clear means "start over", not the shell's "wipe visible terminal".
func cmdNew(m *Model, _ string) cmdResult {
	if m.streaming {
		return cmdResult{text: styleMuted.Render("/new: wait for the current turn to finish")}
	}
	if m.opts.RebuildAgent == nil {
		return cmdResult{text: styleMuted.Render("/new unsupported (rebuild hook not wired)")}
	}
	// Save the current session before starting fresh.
	m.persistSession()

	// Try to build the new agent FIRST — if RebuildAgent fails
	// (transient config / network error), abort without touching
	// the in-memory session or tracker state so the user can
	// retry from a clean state.
	newAgent, err := m.opts.RebuildAgent()
	if err != nil {
		return cmdResult{text: styleErr.Render("/new failed: " + err.Error())}
	}

	// Create a brand-new session (clean slate, no parent link).
	// Guard against --no-save mode where session persistence is off:
	// don't silently convert an ephemeral run to a persisted one.
	if m.opts.Session != nil && m.opts.Store != nil {
		sess := session.New(m.opts.Model, m.opts.CWD, "", m.opts.Yolo, m.opts.Plan)
		m.opts.Session = sess
		// The Save below is best-effort; the session will also be saved
		// on the next auto-save cycle.
		_ = m.opts.Store.Save(sess)
	}

	// Reset the usage tracker so the new session starts clean.
	m.opts.Tracker = cache.New()
	m.opts.Agent = newAgent

	// RebuildAgent already reloads skills for the system prompt, but
	// opts.Skills is a separate reference that cmdSkills reads from.
	// SkillsDisabled (seek --isolated) skips the reload — see that field's
	// doc; the host already keeps RebuildAgent from reloading.
	if m.opts.CWD != "" && !m.opts.SkillsDisabled {
		if reloaded, _, lerr := skill.Load(skill.LoadOptions{ProjectDir: m.opts.CWD}); lerr == nil && reloaded != nil {
			m.opts.Skills = reloaded
		}
	}

	m.resetSessionCounters()
	m.opts.PlanSubstate = ""
	// A brand-new session + a fresh tracker mean the exit summary's
	// totals no longer include prior runs — drop the resume marker.
	m.resumed = false
	// Two reasons: (1) the welcome banner's gate in View() is `turns==0 &&
	// len(promptHistory)==0`, so leaving prior prompts here would hide the
	// fresh-conversation banner; (2) up-arrow recall belongs to the
	// conversation that produced it — "fresh conversation" is the documented
	// contract of /clear.
	m.promptHistory = nil
	m.historyIdx = -1
	m.savedDraft = ""
	return cmdResult{clear: true, text: styleMuted.Render("new conversation — previous session saved")}
}

type modelChoice struct {
	id          string
	description string
}

// Empty list means "no curated list for this provider" — callers should fall
// back to the freeform `/model <id>` form (used for --provider=compatible
// where the model id is whatever the endpoint declares).
func knownModelsForProvider(providerName string) []modelChoice {
	switch strings.ToLower(providerName) {
	case "", "deepseek":
		// Rows for routed ids would mislead exactly the way the old reasoner
		// row did, so the picker surfaces only the real target.
		// deepseek-v4-pro is NOT in that routed set since 2026-11: it is its
		// own model again (DeepSeek-V4-Pro-0813) with its own pricing card in
		// internal/pricing (see ModelV4Pro); freeform `/model deepseek-v4-pro`
		// works and bills at its own rates.
		//
		// Description kept short deliberately: the picker row must fit a
		// ~100-col terminal even with the " (current)" suffix — an overlong
		// row soft-wraps and desyncs bubbletea's frame count (same failure
		// class as the status-bar wrap; see foldStatusBar's safety margin
		// note).
		return []modelChoice{
			{"deepseek-flash", "DeepSeek V4.1-Flash — chat+tools+vision (default)"},
		}
	case "anthropic":
		return []modelChoice{
			{"claude-sonnet-4-20250514", "Claude Sonnet 4 — flagship"},
			{"claude-3-5-sonnet-20241022", "Claude 3.5 Sonnet — previous gen"},
		}
	case "openai":
		return []modelChoice{
			{"gpt-4o", "GPT-4o — flagship"},
			{"gpt-4o-mini", "GPT-4o mini — fast / cheap"},
		}
	case "gemini":
		return []modelChoice{
			{"gemini-2.0-flash", "Gemini 2.0 Flash — fast"},
			{"gemini-1.5-pro", "Gemini 1.5 Pro — large context (2M)"},
		}
	case "opencode":
		// When cmd/seek wired a live catalogue (Options.OpenCodeModels),
		// modelChoices uses that instead — this branch is the
		// offline/no-wiring fallback, rendered from the same
		// pricing.OpenCodeGoModels slice ACP's dropdown uses, so a model can't
		// be selectable in one surface and absent from the other.
		models := make([]modelChoice, 0, len(pricing.OpenCodeGoModels))
		for _, m := range pricing.OpenCodeGoModels {
			models = append(models, modelChoice{m.ID, m.Label})
		}
		return models
	case "opendesign":
		models := make([]modelChoice, 0, len(pricing.OpenDesignModels))
		for _, m := range pricing.OpenDesignModels {
			models = append(models, modelChoice{m.ID, m.Label})
		}
		return models
	default:
		return nil
	}
}

func (m *Model) modelChoices() []modelChoice {
	if m.opts.OpenCodeModels != nil && strings.EqualFold(m.opts.ProviderName, "opencode") {
		if rows := m.opts.OpenCodeModels(); len(rows) > 0 {
			out := make([]modelChoice, 0, len(rows))
			for _, r := range rows {
				out = append(out, modelChoice{r.ID, r.Label})
			}
			return out
		}
	}
	return knownModelsForProvider(m.opts.ProviderName)
}

// catalogRefreshedMsg is the async result of `/model refresh`.
type catalogRefreshedMsg struct {
	rows int
	err  error
}

func cmdModel(m *Model, args string) cmdResult {
	// `refresh` re-fetches the OpenCode catalogue. It's a subcommand, not
	// an id — no curated model is named "refresh".
	if strings.EqualFold(strings.TrimSpace(args), "refresh") {
		if m.opts.RefreshOpenCodeModels == nil {
			return cmdResult{text: styleMuted.Render("model refresh: no live model catalogue wired into this session (needs an OpenCode credential on this machine — key or `seek auth opencode`)")}
		}
		return cmdResult{
			text:  styleMuted.Render("model refresh: fetching the OpenCode catalogue…"),
			extra: startCatalogRefreshCmd(m),
		}
	}
	// Args path: keep the original "type the id directly" flow for
	// power users and for providers we don't curate (compatible).
	if args != "" {
		prev := m.opts.Model
		m.opts.Model = args
		if m.opts.SetModel != nil {
			m.opts.SetModel(args)
		}
		if m.opts.Agent != nil {
			m.opts.Agent.SetModel(args)
		}
		return cmdResult{text: styleMuted.Render(fmt.Sprintf("model: %s → %s (effective on next prompt)", prev, args))}
	}

	// No args: open the picker if we have a curated list for this
	// provider; otherwise fall back to the old "print current + usage"
	// message (compatible endpoints have freeform model ids).
	models := m.modelChoices()
	if len(models) == 0 {
		return cmdResult{text: styleMuted.Render(fmt.Sprintf(
			"current model: %s\nusage: /model <id>  (no curated list for provider %q)",
			m.opts.Model, m.opts.ProviderName))}
	}
	m.modelPickerFiltered = models
	m.modelPickerSelected = 0
	// Preselect the row matching the current model so Enter without
	// any arrow-key motion is a safe no-op.
	for i, mc := range models {
		if mc.id == m.opts.Model {
			m.modelPickerSelected = i
			break
		}
	}
	m.modelPickerOpen = true
	m.pickerPurpose = "model"
	return cmdResult{}
}

// applyModelChoice consumes the picker selection. Called from
// handleKey's modelPicker branch on Tab / Enter accept; branches on
// m.pickerPurpose because two flows share the same picker UI.
func (m *Model) applyModelChoice(idx int) {
	if idx < 0 || idx >= len(m.modelPickerFiltered) {
		return
	}
	choice := m.modelPickerFiltered[idx]
	purpose := m.pickerPurpose

	// Always close the picker before branching — both flows finish with
	// the dropdown gone.
	m.modelPickerOpen = false
	m.modelPickerFiltered = nil
	m.modelPickerSelected = 0
	m.pickerPurpose = ""

	if name, ok := strings.CutPrefix(purpose, subcmdPurposePrefix); ok {
		m.input.SetValue(name + " " + choice.id + " ")
		m.updateCommandMenu()
		return
	}

	switch purpose {
	case "setup-provider":
		// Selected a provider for /setup — move into key-entry mode.
		// The textarea now collects the API key; Enter saves, Esc
		// cancels (handled in handleKey).
		m.setupProvider = choice.id
		m.setupKeyEntry = true
		m.input.Reset()

	case "effort":
		// Map the displayed "off" label back to the wire-empty value;
		// "high" / "max" pass through verbatim.
		value := choice.id
		if value == "off" {
			value = ""
		}
		m.applyEffortChoice(value)
		m.input.Reset()

	case "model", "":
		// Switch the active model. Status bar's "model:" segment
		// updates on the next View() frame; an explicit Println would
		// require a tea.Cmd return — left for follow-up.
		m.opts.Model = choice.id
		if m.opts.SetModel != nil {
			m.opts.SetModel(choice.id)
		}
		if m.opts.Agent != nil {
			m.opts.Agent.SetModel(choice.id)
		}
		m.input.Reset()

	case "skill-verb":
		// The trailing space matters — for verb `use` it re-triggers
		// updateCommandMenu which immediately opens the skill-name picker,
		// giving the user a seamless two-step completion without any extra
		// keystrokes.
		m.input.SetValue("/skill " + choice.id + " ")
		m.updateCommandMenu()

	case "skill-name":
		m.input.SetValue("/skill use " + choice.id + " ")

	case "help-topic":
		m.helpOverlayOpen = true
		m.helpContent = buildHelpTopic(m.keymap(), choice.id)
		m.input.Reset()
	}
}

func skillVerbChoices() []modelChoice {
	return []modelChoice{
		{"use", "use <name> [task] — arm next message, or fire immediately with a task"},
		{"list", "list — show loaded skills with sources and descriptions"},
		{"status", "status <name> — diagnostic detail for one skill"},
		{"stats", "stats — historical call counts across all sessions"},
		{"install", "install <source> — local path / git URL / https tarball"},
		{"update", "update <name>|--all — refetch installed skills"},
		{"uninstall", "uninstall <name> — remove a skill from ~/.seek/skills/"},
		{"help", "help — full skill CLI help"},
	}
}

// The description is collapsed to one line and clipped: the picker row is
// single-line per established convention, and a multi-line skill description
// would push the rest of the picker off-screen.
func skillNameChoices(set *skill.Set) []modelChoice {
	if set == nil || set.Len() == 0 {
		return nil
	}
	out := make([]modelChoice, 0, set.Len())
	for _, sk := range set.List() {
		desc := strings.ReplaceAll(sk.Description, "\n", " ")
		if len(desc) > 64 {
			desc = desc[:61] + "..."
		}
		out = append(out, modelChoice{id: sk.Name, description: sk.Name + " — " + desc})
	}
	return out
}

func filterChoicesByPrefix(choices []modelChoice, prefix string) []modelChoice {
	if prefix == "" {
		return choices
	}
	p := strings.ToLower(prefix)
	var out []modelChoice
	for _, c := range choices {
		if strings.HasPrefix(strings.ToLower(c.id), p) {
			out = append(out, c)
		}
	}
	return out
}

// Order matters: the picker preselects the row matching the current setting,
// so listing "off" first means a fresh session lands on the safe default
// rather than on an expensive level. We deliberately omit "low" / "medium" —
// they are not part of DeepSeek's documented V4 levels and the user settled on
// the three-rung surface in design discussion.
func effortChoices() []modelChoice {
	return []modelChoice{
		{"off", "off — no override; uses the model's default thinking behaviour"},
		{"high", "high — force Thinking on; reasoning_effort=high"},
		{"max", "max — force Thinking on; reasoning_effort=max (slowest / most expensive)"},
	}
}

func (m *Model) applyEffortChoice(value string) {
	prev := m.opts.Effort
	m.opts.Effort = value
	if m.opts.SetEffort != nil {
		m.opts.SetEffort(value)
	}
	if m.opts.Agent != nil {
		m.opts.Agent.SetEffort(value)
	}
	if m.opts.Session != nil {
		// Persist to the in-memory session immediately. The on-disk header is
		// rewritten by the next persistSession (auto-save after the next
		// TurnEnd, or /branch / /new).
		m.opts.Session.Effort = value
	}
	m.refreshPlaceholder()
	_ = prev // reserved for a future "/effort: high → max" Println
}

func cmdEffort(m *Model, args string) cmdResult {
	if m.opts.SetEffort == nil {
		return cmdResult{text: styleMuted.Render("/effort unavailable in this build (SetEffort hook not wired)")}
	}

	// "off" is normalised to "" on the wire so the JSONL header drops the
	// field via omitempty when no override is active — keeps resumed sessions
	// byte-clean.
	if args != "" {
		var value string
		switch strings.ToLower(args) {
		case "off", "none", "":
			value = ""
		case "high":
			value = "high"
		case "max":
			value = "max"
		default:
			return cmdResult{text: styleMuted.Render(fmt.Sprintf(
				"/effort: unknown level %q — try off|high|max", args))}
		}
		prev := displayEffort(m.opts.Effort)
		m.applyEffortChoice(value)
		return cmdResult{text: styleMuted.Render(fmt.Sprintf(
			"effort: %s → %s (effective on next prompt)", prev, displayEffort(value)))}
	}

	// No args: open the picker. Preselect the row matching the current
	// setting so Enter without motion is a no-op.
	choices := effortChoices()
	m.modelPickerFiltered = choices
	m.modelPickerSelected = 0
	current := m.opts.Effort
	if current == "" {
		current = "off"
	}
	for i, c := range choices {
		if c.id == current {
			m.modelPickerSelected = i
			break
		}
	}
	m.modelPickerOpen = true
	m.pickerPurpose = "effort"
	return cmdResult{}
}

// displayEffort formats the wire value ("" | "high" | "max") for
// human-facing strings. "" is shown as "off" so messages stay readable.
func displayEffort(v string) string {
	if v == "" {
		return "off"
	}
	return v
}

// We pull it from cmd/seek's wizard table indirectly — but tui can't import
// cmd/seek, so this list lives here and stays in sync via code review. The
// four provider names match config.KeyFor's canonical IDs.
func setupProviderChoices() []modelChoice {
	return []modelChoice{
		{"deepseek", "DeepSeek — full feature set (recommended)"},
		{"anthropic", "Anthropic Claude"},
		{"openai", "OpenAI GPT"},
		{"gemini", "Google Gemini"},
	}
}

func cmdSetup(m *Model, _ string) cmdResult {
	// Without this guard the picker opens during a live turn and the user
	// lands in setupKeyEntry while agent events keep firing in the background;
	// combined with the handleStreamEnd hijack class (see streamend_test.go)
	// this is how a chat prompt ends up saved as an API key in config.json.
	if m.streaming {
		return cmdResult{text: styleMuted.Render("/setup: wait for the current turn to finish")}
	}
	// Open the picker pre-loaded with provider choices and tagged
	// with the setup purpose so applyModelChoice routes correctly.
	m.modelPickerFiltered = setupProviderChoices()
	m.modelPickerSelected = 0
	// Preselect the currently-active provider when we can identify
	// it. m.opts.ProviderName is non-empty only for second-tier
	// providers; empty string means DeepSeek.
	want := strings.ToLower(m.opts.ProviderName)
	if want == "" {
		want = "deepseek"
	}
	for i, p := range m.modelPickerFiltered {
		if p.id == want {
			m.modelPickerSelected = i
			break
		}
	}
	m.modelPickerOpen = true
	m.pickerPurpose = "setup-provider"
	return cmdResult{text: styleMuted.Render("setup: choose a provider (Tab/Enter to accept · Esc to cancel)")}
}

// Persisting is best-effort — a read-only HOME downgrades to an
// in-session-only switch with a warning rather than failing the command.
// LLM-visible text and the status bar are deliberately out of scope
// (docs/prd/feature-i18n.md §1.2).
func cmdLang(m *Model, args string) cmdResult {
	if args == "" {
		return cmdResult{text: styleMuted.Render(i18n.T("lang.status", i18n.Lang()))}
	}
	lang := i18n.Normalize(args)
	if lang == "" {
		return cmdResult{text: styleMuted.Render(i18n.T("lang.unsupported", args))}
	}
	i18n.SetDefault(i18n.New(lang))
	cfg, err := config.Load()
	if err == nil {
		cfg.Language = lang
		err = config.Save(cfg)
	}
	if err != nil {
		return cmdResult{text: styleMuted.Render(i18n.T("lang.persist_failed", err))}
	}
	return cmdResult{text: styleMuted.Render(i18n.T("lang.switched", lang))}
}

// finishSetup is called by handleKey when the user presses Enter on
// the key-entry textarea. Saves the key to ~/.seek/config.json (perms
// 0600) and clears setup state. Returns a Println for the scrollback.
func (m *Model) finishSetup(key string) tea.Cmd {
	provider := m.setupProvider
	m.setupKeyEntry = false
	m.setupProvider = ""

	if key == "" {
		return m.appendHistory(styleMuted.Render("  setup: empty key — cancelled."))
	}

	cfg, err := config.Load()
	if err != nil {
		return m.appendHistory(styleErr.Render("  setup: load config: " + err.Error()))
	}
	config.SetKey(&cfg, provider, key)
	if cfg.DefaultProvider == "" {
		cfg.DefaultProvider = provider
	}
	if err := config.Save(cfg); err != nil {
		return m.appendHistory(styleErr.Render("  setup: save: " + err.Error()))
	}
	path, _ := config.Path()
	return m.appendHistory(styleMuted.Render(fmt.Sprintf(
		"  setup: saved %s key to %s — restart seek or /new to apply",
		provider, path)))
}

// cancelSetup clears in-flight setup state without saving. Called
// by handleKey when Esc is pressed in key-entry mode.
func (m *Model) cancelSetup() tea.Cmd {
	m.setupKeyEntry = false
	m.setupProvider = ""
	m.input.Reset()
	return m.appendHistory(styleMuted.Render("  setup: cancelled (no changes)"))
}

// cmdDiagnose collects version, OS, provider, config and session metadata
// into a Markdown block the user can paste into a GitHub bug report.
func cmdDiagnose(m *Model, _ string) cmdResult {
	var b strings.Builder
	b.WriteString("```\n")

	// 1. Version
	fmt.Fprintf(&b, "seek:     %s\n", VersionString())

	// 2. OS / Arch
	fmt.Fprintf(&b, "os:       %s/%s\n", runtime.GOOS, runtime.GOARCH)

	// 3. Provider + model
	provider := m.opts.ProviderName
	if provider == "" {
		provider = "deepseek"
	}
	fmt.Fprintf(&b, "provider: %s\n", provider)
	fmt.Fprintf(&b, "model:    %s\n", m.opts.Model)

	// 4. Mode
	mode := "normal"
	if m.opts.Yolo {
		mode = "yolo"
	} else if m.opts.Plan {
		mode = "plan"
		if m.opts.PlanSubstate != "" {
			mode += " (" + m.opts.PlanSubstate + ")"
		}
	}
	fmt.Fprintf(&b, "mode:     %s\n", mode)

	// 5. Theme
	fmt.Fprintf(&b, "theme:    %s\n", m.opts.Theme)

	// 6. Config — provider names only, no keys
	cfg, _ := config.Load()
	if cfg.DefaultProvider != "" {
		fmt.Fprintf(&b, "default_provider: %s\n", cfg.DefaultProvider)
	}
	var providerNames []string
	for name := range cfg.Providers {
		providerNames = append(providerNames, name)
	}
	sort.Strings(providerNames)
	if len(providerNames) > 0 {
		fmt.Fprintf(&b, "configured_providers: %s\n", strings.Join(providerNames, ", "))
	}

	// 7. Session
	if sess := m.opts.Session; sess != nil {
		fmt.Fprintf(&b, "session:  %s\n", sess.ID)
		fmt.Fprintf(&b, "turns:    %d\n", sess.Turns)
		fmt.Fprintf(&b, "tool_calls: %d\n", sess.ToolCalls)
		if !sess.CreatedAt.IsZero() {
			fmt.Fprintf(&b, "created:  %s\n", sess.CreatedAt.Format(time.RFC3339))
		}
	} else {
		b.WriteString("session:  (none — ephemeral)\n")
	}

	// 8. Working directory
	fmt.Fprintf(&b, "cwd:      %s\n", m.opts.CWD)

	b.WriteString("```\n")
	b.WriteString("_Generated by /diagnose — redact any sensitive paths before pasting into a bug report._")
	return cmdResult{text: styleMuted.Render(b.String())}
}

func cmdYolo(m *Model, _ string) cmdResult {
	wasPlan := m.opts.Plan
	m.opts.Yolo = !m.opts.Yolo
	// Yolo and Plan are mutually exclusive — toggle off Plan when entering
	// yolo so the permission policy and status bar badge are consistent.
	if m.opts.Yolo {
		m.opts.Plan = false
		if wasPlan && m.opts.SetPlan != nil {
			m.opts.SetPlan(false)
		}
	}
	if m.opts.SetYolo != nil {
		m.opts.SetYolo(m.opts.Yolo)
	}
	// Yolo state directly affects placeholder priority — refresh so
	// the warning appears/disappears immediately.
	m.refreshPlaceholder()
	state := "off"
	if m.opts.Yolo {
		state = "on"
	}
	return cmdResult{text: styleMuted.Render("yolo " + state)}
}

func cmdPlan(m *Model, _ string) cmdResult {
	wasYolo := m.opts.Yolo
	m.opts.Plan = !m.opts.Plan
	// Plan and Yolo are mutually exclusive — toggle off Yolo when entering
	// plan so the permission policy and status bar badge are consistent.
	if m.opts.Plan {
		m.opts.Yolo = false
		// Entering /plan always starts in the analyze substate; the
		// propose tool flips it to "execute" on approval. Mirrors
		// PRD §2.1 state machine.
		m.opts.PlanSubstate = "analyze"
		if wasYolo && m.opts.SetYolo != nil {
			m.opts.SetYolo(false)
		}
	} else {
		m.opts.PlanSubstate = ""
		m.opts.PlanSteps = nil
		m.opts.PlanCurrentIdx = -1
		if m.opts.RevokePlanPreApproval != nil {
			m.opts.RevokePlanPreApproval()
		}
	}
	if m.opts.SetPlan != nil {
		m.opts.SetPlan(m.opts.Plan)
	}
	m.refreshPlaceholder()
	state := "off"
	if m.opts.Plan {
		state = "on"
	}
	return cmdResult{text: styleMuted.Render("plan " + state)}
}

// Its entire arg is treated as a branch name so a branch literally called
// "quick"/"thorough"/etc. still diffs correctly (only /code-review parses the
// leading token as an effort level).
func cmdReview(m *Model, args string) cmdResult {
	return m.startCodeReview("quick", false, false, strings.TrimSpace(args))
}

// Parse errors are surfaced as tool-result text so the user can correct the
// invocation — we never silently default a misspelled effort or swallow an
// unknown flag.
func cmdCodeReview(m *Model, args string) cmdResult {
	effort, fix, comment, branch, err := parseCodeReviewArgs(args)
	if err != nil {
		return cmdResult{text: styleErr.Render("code-review: " + err.Error())}
	}
	return m.startCodeReview(effort, fix, comment, branch)
}

// The legacy 4-level vocabulary (low/medium/high/max) is accepted as an alias:
// a 2026-05 eval (eval/cases/code-review-effort-*) found DeepSeek doesn't
// reliably separate four prompt-framing levels — within-run variance swamped
// the signal — so the feature collapsed to two.
func normalizeEffort(tok string) string {
	switch tok {
	case "quick", "low", "medium":
		return "quick"
	case "thorough", "high", "max":
		return "thorough"
	}
	return ""
}

// The first standalone effort token (quick|thorough, or a legacy
// low|medium|high|max alias) sets the level; --fix / --comment are the flags;
// the first remaining token is the branch. A second effort token, a second
// branch token, or an unknown --flag is an error.
func parseCodeReviewArgs(args string) (effort string, fix, comment bool, branch string, err error) {
	effort = "quick"
	effortSet := false
	for tok := range strings.FieldsSeq(args) {
		switch {
		case tok == "--fix":
			fix = true
		case tok == "--comment":
			comment = true
		case strings.HasPrefix(tok, "--"):
			return "", false, false, "", fmt.Errorf("unknown flag %q (valid flags: --fix, --comment)", tok)
		case normalizeEffort(tok) != "":
			if effortSet {
				return "", false, false, "", fmt.Errorf("effort already set to %q; unexpected %q", effort, tok)
			}
			effort, effortSet = normalizeEffort(tok), true
		default:
			if branch != "" {
				return "", false, false, "", fmt.Errorf("unexpected argument %q (already diffing against %q)", tok, branch)
			}
			branch = tok
		}
	}
	return effort, fix, comment, branch, nil
}

// We do NOT force plan mode — the prompt instructs read-only review unless
// --fix is set, in which case the model proposes fixes through the existing
// plan-mode gate (still per-call y/N).
func (m *Model) startCodeReview(effort string, fix, comment bool, branch string) cmdResult {
	m.reviewEffort, m.reviewFix, m.reviewComment = effort, fix, comment

	if branch == "" {
		// No branch: open a picker so the user can choose between
		// working-tree review or diffing against a specific branch.
		choices := reviewChoices(m.opts.CWD)
		if len(choices) == 0 {
			// Not a git repo or no branches at all — fall back to a
			// generic working-directory review.
			return submitOrSteer(m, codeReviewPrompt(effort, fix, comment,
				"Review the code in the current working directory.", ""))
		}
		m.modelPickerFiltered = choices
		m.modelPickerSelected = 0
		m.modelPickerOpen = true
		m.pickerPurpose = "review"
		return cmdResult{}
	}

	// branch named: diff against it. If it matches the current branch,
	// fall back to working-tree review (diff against yourself is a no-op).
	// Use a 5-second timeout so a hung git doesn't freeze the TUI.
	gitCtx, gitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer gitCancel()
	current := currentGitBranch(gitCtx, m.opts.CWD)
	if current != "" && branch == current {
		if changes, ok := gatherChangedFiles(m.opts.CWD); ok {
			return submitOrSteer(m, codeReviewPrompt(effort, fix, comment,
				"Review the current git working-tree changes.", "Changed files:\n"+changes))
		}
		return submitOrSteer(m, codeReviewPrompt(effort, fix, comment,
			"Review the code in the current working directory.", ""))
	}
	if diffContent, ok := gatherBranchDiff(m.opts.CWD, branch); ok {
		return submitOrSteer(m, codeReviewPrompt(effort, fix, comment,
			"Review the git diff between the current branch and "+branch+".", diffContent))
	}
	return cmdResult{text: styleErr.Render("no diff found between current branch and " + branch)}
}

// reviewGitTimeout bounds each individual git invocation in reviewChoices.
// 5 s absorbs cold git.exe starts on loaded Windows runners while still
// bounding a hung git on the UI goroutine (rev-parse runs first and aborts).
const reviewGitTimeout = 5 * time.Second

// Each git invocation gets its own timeout so an earlier slow command doesn't
// eat into the budget of later ones. Only a failed or timed-out rev-parse (not
// a git repo, or git itself hung) returns nil and the caller falls back
// gracefully; later failures just omit their option. Called from
// updateCommandMenu on the UI goroutine.
func reviewChoices(cwd string) []modelChoice {
	return reviewChoicesWithTimeout(cwd, reviewGitTimeout)
}

func reviewChoicesWithTimeout(cwd string, gitTimeout time.Duration) []modelChoice {
	if cwd == "" {
		return nil
	}

	// Check if this is a git repo at all.
	revCtx, revCancel := context.WithTimeout(context.Background(), gitTimeout)
	defer revCancel()
	gitCmd := childenv.Git(revCtx, cwd, "rev-parse", "--git-dir")
	if err := gitCmd.Run(); err != nil {
		return nil
	}

	var choices []modelChoice

	// Option 1: working tree changes (if any).
	statusCtx, statusCancel := context.WithTimeout(context.Background(), gitTimeout)
	statusOut, statusErr := childenv.Git(statusCtx, cwd, "status", "--porcelain").Output()
	statusCancel()
	if statusErr == nil && len(strings.TrimSpace(string(statusOut))) > 0 {
		choices = append(choices, modelChoice{
			id:          "working-tree",
			description: "Review uncommitted changes in the working tree",
		})
	}

	// Option 2..N: local branches.
	branchCtx, branchCancel := context.WithTimeout(context.Background(), gitTimeout)
	branchOut, branchErr := childenv.Git(branchCtx, cwd, "branch", "--format=%(refname:short)").Output()
	branchCancel()
	if branchErr == nil {
		var branches []string
		for b := range strings.SplitSeq(strings.TrimSpace(string(branchOut)), "\n") {
			if b != "" {
				branches = append(branches, b)
			}
		}
		sort.Strings(branches)
		curCtx, curCancel := context.WithTimeout(context.Background(), gitTimeout)
		current := currentGitBranch(curCtx, cwd)
		curCancel()
		for _, b := range branches {
			if b == current {
				continue // diff against yourself is a no-op
			}
			choices = append(choices, modelChoice{
				id:          "branch:" + b,
				description: "Diff against " + b,
			})
		}
	}

	// Last option: manual entry.
	choices = append(choices, modelChoice{
		id:          "type-branch",
		description: "Type a branch name…",
	})

	return choices
}

// The "use the code-review skill" instruction lives inline here: programmatic
// submissions must bake the trigger into the prompt text because they bypass
// the user-typed submit path.
func codeReviewPrompt(effort string, fix, comment bool, scope, context string) string {
	var b strings.Builder
	b.WriteString(`Please use the "code-review" skill for this task.` + "\n\n")
	b.WriteString(scope + " ")
	b.WriteString("Examine the changes for bugs, security vulnerabilities, " +
		"style violations, and design problems. Categorise findings by severity. ")

	b.WriteString("Effort level: " + effort + " — ")
	switch effort {
	case "thorough":
		b.WriteString("exhaustive recall: cast a wide net across correctness, security, performance, " +
			"design, edge cases, concurrency, error paths, and test gaps. You may include uncertain " +
			"findings — label each with a confidence — and surface long-tail design/maintainability " +
			"issues, not just the blocking bugs.")
	default: // quick
		b.WriteString("precision-first: report only the blocking bugs you are highly confident are real. " +
			"Stay terse; skip speculative or style-level nits. An empty result is a valid answer.")
	}

	if fix {
		b.WriteString(" --fix is set: after the read-only review, propose the mechanically-fixable " +
			"findings via the propose tool and apply them on approval (per-call y/N still applies).")
	} else {
		b.WriteString(" Do NOT write or edit files — this is a read-only review.")
	}
	if comment {
		b.WriteString(" --comment is set: post findings as inline PR comments via the gh CLI; " +
			"pre-check that gh is installed and authenticated first, and if it is not, print the " +
			"findings in chat instead.")
	}

	if context != "" {
		b.WriteString("\n\n" + context)
	}
	return b.String()
}

// Returns a compact summary string, or false when git isn't available / cwd is
// empty / the directory isn't a git repo — callers should fall back to a
// generic prompt.
//
// NOTE: git status and diff are separate invocations, so there is a TOCTOU
// race — the working tree could change between calls.
func gatherChangedFiles(cwd string) (string, bool) {
	if cwd == "" {
		return "", false
	}

	gitCmd := func(args ...string) (string, bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := childenv.Git(ctx, cwd, args...)
		out, err := cmd.Output()
		if err != nil {
			return "", false
		}
		s := strings.TrimSpace(string(out))
		return s, s != ""
	}

	summary, ok := gitCmd("status", "--porcelain")
	if !ok {
		return "", false
	}

	// Diff stat: git diff HEAD --stat gives the combined diff from
	// HEAD (includes both staged and unstaged).
	stat, statOk := gitCmd("diff", "HEAD", "--stat")
	if !statOk {
		stat, _ = gitCmd("diff", "--cached", "--stat")
	}

	var sb strings.Builder
	sb.WriteString(summary)
	if stat != "" {
		sb.WriteString("\n\n")
		sb.WriteString(stat)
	}
	return sb.String(), true
}

// currentGitBranch returns the current branch name, or "" on error.
// Callers are responsible for providing a timeout context (5 s is typical).
func currentGitBranch(ctx context.Context, cwd string) string {
	if cwd == "" {
		return ""
	}
	cmd := childenv.Git(ctx, cwd, "rev-parse", "--abbrev-ref", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// maxDiffBytes is the maximum inline diff size for branch-review prompts.
// Diffs larger than this are summarised as a stat only, and the model is told
// to fetch individual file diffs via bash.
const maxDiffBytes = 15000

// The bool is false on error or empty diff.
//
// target must not start with "-" to prevent flag injection.
func gatherBranchDiff(cwd, target string) (string, bool) {
	if cwd == "" || target == "" {
		return "", false
	}
	// Reject flag-like branch names (e.g. "--all") to prevent git
	// from interpreting them as options rather than revisions.
	if strings.HasPrefix(target, "-") {
		return "", false
	}

	// Full diff (may be large). Each git invocation uses its own timeout
	// so an earlier slow command doesn't eat into the budget of later ones.
	diffCtx, diffCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer diffCancel()
	diffCmd := childenv.Git(diffCtx, cwd, "diff", target+"...HEAD")
	out, err := diffCmd.Output()
	if err != nil {
		return "", false
	}
	diff := strings.TrimSpace(string(out))
	if diff == "" {
		return "", false
	}

	// Accurate stat from the CLI (handles binary files, renames, etc.).
	statCtx, statCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer statCancel()
	statCmd := childenv.Git(statCtx, cwd, "diff", "--stat", target+"...HEAD")
	statOut, err := statCmd.Output()
	if err != nil {
		return "", false
	}
	stat := strings.TrimSpace(string(statOut))

	var sb strings.Builder
	sb.WriteString("Diff against " + target + ":\n")
	sb.WriteString(stat)
	if len(diff) <= maxDiffBytes {
		sb.WriteString("\n\n")
		sb.WriteString(diff)
	} else {
		sb.WriteString("\n\n(diff is too large to include inline — " +
			"use bash with git diff/git show to inspect individual files)")
	}
	return sb.String(), true
}

// Sets userCanceled=false so the cancellation is treated as a steer, not a
// user-initiated stop.
func steerStream(m *Model, text string) {
	m.pendingSteerText = text
	m.traceEvent(uitrace.EventSteer, "", len(text))
	if m.cancelStream != nil {
		m.userCanceled = false
		m.cancelStream()
	}
}

// Returns true when the agent took it — the text will land after the current
// tool batch, inside the SAME round, with no cancellation and no extra user
// turn.
//
// Returns false for every "can't" case, all of which are the caller's
// cue to fall back to the pre-injection behaviour:
//   - the agent doesn't implement midTurnInjector (fakes in tests, and
//     any lane that hasn't opted in) — the optional-sibling pattern;
//   - no Prompt is actually in flight (QueueUserMessage reports false);
//   - a cap would be exceeded (message too big, or too many already
//     queued for this turn).
//
// On success the pending text is recorded in injectedPreview so the queue hint
// can show it until agent.InjectedMessage confirms the commit. The text is NOT
// put in queuedText: it is already accepted, and leaving it there would
// re-send it at stream end.
func (m *Model) tryMidTurnInject(text string) bool {
	inj, ok := m.opts.Agent.(midTurnInjector)
	if !ok || !inj.QueueUserMessage(text) {
		return false
	}
	m.injectedPreview = text
	m.traceEvent(uitrace.EventInject, "", len(text))
	return true
}

// Streaming + an injectable agent delivers at the next boundary instead of
// cancelling the round (see tryMidTurnInject); the steer path stays the
// fallback so the command still works everywhere.
func submitOrSteer(m *Model, prompt string) cmdResult {
	if m.streaming {
		if m.tryMidTurnInject(prompt) {
			return cmdResult{extra: m.appendHistory(styleMuted.Render(
				"  " + i18n.T("view.queue.injected") + truncateOneLine(prompt, 60)))}
		}
		steerStream(m, prompt)
		return cmdResult{}
	}
	newM, cmd := m.submit(prompt)
	*m = newM.(Model)
	return cmdResult{extra: cmd}
}

// cmdSteer handles /steer [text]. With a text arg it submits immediately
// (or steers the current stream). Without an arg it promotes the queued
// message (if any) to an interrupt.
func cmdSteer(m *Model, args string) cmdResult {
	if args != "" {
		return submitOrSteer(m, args)
	}
	// Bare /steer: promote queue to steer, or info if already steering.
	switch {
	case m.pendingSteerText != "":
		return cmdResult{text: styleMuted.Render("  ↪ already steering — waiting for the current turn to drain")}
	case m.queuedText != "":
		text := m.queuedText
		m.queuedText = ""
		steerStream(m, text)
		return cmdResult{text: styleMuted.Render("  ↰ promoted queue to interrupt")}
	default:
		return cmdResult{text: styleErr.Render("steer: nothing to steer (type /steer <message> or queue a message first with Enter)")}
	}
}

func (m Model) handleReviewPick() (Model, tea.Cmd) {
	idx := m.modelPickerSelected
	if idx < 0 || idx >= len(m.modelPickerFiltered) {
		// Invalid state — close picker and return.
		m.modelPickerOpen = false
		m.modelPickerFiltered = nil
		m.modelPickerSelected = 0
		m.pickerPurpose = ""
		return m, nil
	}

	choice := m.modelPickerFiltered[idx].id
	m.modelPickerOpen = false
	m.modelPickerFiltered = nil
	m.modelPickerSelected = 0
	m.pickerPurpose = ""
	m.input.Reset()

	switch {
	case choice == "working-tree":
		changes, ok := gatherChangedFiles(m.opts.CWD)
		if !ok {
			return m, m.appendHistory(styleErr.Render("review: no changes to review"))
		}
		res := submitOrSteer(&m, codeReviewPrompt(m.reviewEffort, m.reviewFix, m.reviewComment,
			"Review the current git working-tree changes.", "Changed files:\n"+changes))
		return m, res.extra

	case strings.HasPrefix(choice, "branch:"):
		branch := strings.TrimPrefix(choice, "branch:")
		diffContent, ok := gatherBranchDiff(m.opts.CWD, branch)
		if !ok {
			return m, m.appendHistory(styleErr.Render("review: no diff found between current branch and " + branch))
		}
		res := submitOrSteer(&m, codeReviewPrompt(m.reviewEffort, m.reviewFix, m.reviewComment,
			"Review the git diff between the current branch and "+branch+".", diffContent))
		return m, res.extra

	case choice == "type-branch":
		// Enter key-entry mode: user types a branch name and hits Enter.
		m.reviewBranchEntry = true
		m.input.Reset()
		return m, nil
	}

	return m, nil
}

func cmdQuit(m *Model, _ string) cmdResult {
	m.persistSession()
	return cmdResult{quit: true}
}

// Limitation (documented): args are whitespace-split.
//
// Long operations (git clone, HTTPS download) block the TUI for the duration
// of the call.
func cmdSkillCLI(m *Model, args string) cmdResult {
	tokens := strings.Fields(args)
	// Intercept before delegating to skillcli.Run so the user gets the
	// arm/fire behaviour from /skill use instead of an unknown-verb error.
	if len(tokens) >= 1 && tokens[0] == "use" {
		return cmdSkillUse(m, tokens[1:])
	}
	var stdout, stderr bytes.Buffer
	err := skillcli.Run(tokens, &stdout, &stderr)
	var b strings.Builder
	if s := strings.TrimRight(stdout.String(), "\n"); s != "" {
		b.WriteString(s)
	}
	if s := strings.TrimRight(stderr.String(), "\n"); s != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(styleMuted.Render(s))
	}
	if err != nil {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(styleMuted.Render(err.Error()))
	}
	return cmdResult{text: b.String()}
}

func cmdSkillUse(m *Model, tokens []string) cmdResult {
	if len(tokens) == 0 {
		return cmdResult{text: styleErr.Render("/skill use: missing skill name (try /skill list)")}
	}
	if m.opts.Skills == nil || m.opts.Skills.Len() == 0 {
		return cmdResult{text: styleErr.Render("/skill use: no skills loaded")}
	}
	name := tokens[0]
	if m.opts.Skills.Get(name) == nil {
		var names []string
		for _, sk := range m.opts.Skills.List() {
			names = append(names, sk.Name)
		}
		return cmdResult{text: styleErr.Render(fmt.Sprintf("/skill use: %q not found. Available: %s", name, strings.Join(names, ", ")))}
	}

	// Inline task present → immediate fire with user-supplied task.
	// skill.UsePrompt is shared with the ACP lane's skill commands, so a
	// skill fired from Paseo reaches the model as the same bytes.
	if len(tokens) > 1 {
		return submitOrSteer(m, skill.UsePrompt(name, strings.Join(tokens[1:], " ")))
	}

	// Bare name → immediate fire with no extra task.
	// The model sees "Please use the X skill", calls the Skill tool to fetch
	// the body, and follows its instructions — no user task needed.
	return submitOrSteer(m, skill.UsePrompt(name, ""))
}

// cmdHooksCLI mirrors `seek hooks ...`; no args means `list`. Args are split
// on whitespace, so values containing spaces break.
func cmdHooksCLI(_ *Model, args string) cmdResult {
	tokens := strings.Fields(args)
	if len(tokens) == 0 {
		tokens = []string{"list"}
	}
	var stdout, stderr bytes.Buffer
	err := hookscli.Run(tokens, &stdout, &stderr)
	var b strings.Builder
	if s := strings.TrimRight(stdout.String(), "\n"); s != "" {
		b.WriteString(s)
	}
	if s := strings.TrimRight(stderr.String(), "\n"); s != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(styleMuted.Render(s))
	}
	if err != nil {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(styleMuted.Render(err.Error()))
	}
	return cmdResult{text: b.String()}
}

func cmdMemoryCLI(_ *Model, args string) cmdResult {
	tokens := strings.Fields(args)
	var stdout, stderr bytes.Buffer
	err := memorycli.Run(tokens, &stdout, &stderr)
	var b strings.Builder
	if s := strings.TrimRight(stdout.String(), "\n"); s != "" {
		b.WriteString(s)
	}
	if s := strings.TrimRight(stderr.String(), "\n"); s != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(styleMuted.Render(s))
	}
	if err != nil {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(styleMuted.Render(err.Error()))
	}
	return cmdResult{text: b.String()}
}

// Kept alongside /skill (mirror of CLI list) because /skills is the pre-v2
// muscle memory; deleting it would break existing user habits.
func cmdSkills(m *Model, args string) cmdResult {
	if strings.TrimSpace(args) == "--used" {
		return cmdSkillsUsed(m)
	}
	if m.opts.Skills == nil || m.opts.Skills.Len() == 0 {
		return cmdResult{text: styleMuted.Render("no skills loaded")}
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("loaded %d skill(s):\n", m.opts.Skills.Len()))
	for _, sk := range m.opts.Skills.List() {
		fmt.Fprintf(&b, "  %-24s  %s\n", sk.Name, sk.Source)
		fmt.Fprintf(&b, "    %s\n", sk.Description)
	}
	return cmdResult{text: strings.TrimRight(b.String(), "\n")}
}

// Returns a muted "no skills called yet" line when this session hasn't invoked
// any skill, so the user can tell "session id mismatch" apart from "stats file
// missing" by reading the message.
func cmdSkillsUsed(m *Model) cmdResult {
	if m.opts.Session == nil {
		return cmdResult{text: styleMuted.Render("/skills --used: needs a session (running with --no-save?)")}
	}
	path, err := paths.UserSkillStats()
	if err != nil {
		return cmdResult{text: styleErr.Render("/skills --used: " + err.Error())}
	}
	entries, err := skillstats.Read(path)
	if err != nil {
		return cmdResult{text: styleErr.Render("/skills --used: " + err.Error())}
	}

	sid := m.opts.Session.ID
	counts := map[string]int{}
	lastTS := map[string]string{}
	for _, e := range entries {
		if e.SessionID != sid {
			continue
		}
		counts[e.Name]++
		if e.TS > lastTS[e.Name] {
			lastTS[e.Name] = e.TS
		}
	}
	if len(counts) == 0 {
		return cmdResult{text: styleMuted.Render("no skills called in this session yet")}
	}

	// Sort by count desc, then name asc for ties — same ordering rule
	// as `seek skill stats` so habits transfer.
	type row struct {
		name  string
		count int
		last  string
	}
	rows := make([]row, 0, len(counts))
	for n, c := range counts {
		rows = append(rows, row{name: n, count: c, last: lastTS[n]})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].count != rows[j].count {
			return rows[i].count > rows[j].count
		}
		return rows[i].name < rows[j].name
	})

	var b strings.Builder
	b.WriteString(fmt.Sprintf("skills called this session (%d):\n", len(rows)))
	for _, r := range rows {
		fmt.Fprintf(&b, "  %-24s  %d call(s)   last %s\n", r.name, r.count, r.last)
	}
	return cmdResult{text: strings.TrimRight(b.String(), "\n")}
}

// The parent file is flushed first so it captures everything up to the fork
// point.
//
// Pure metadata operation — the agent's in-memory history is unchanged (it
// already holds the messages we want on the fork).
func cmdBranch(m *Model, _ string) cmdResult {
	if m.opts.Session == nil || m.opts.Store == nil {
		return cmdResult{text: styleMuted.Render("/branch unavailable — session persistence is off (--no-save)")}
	}
	if m.streaming {
		return cmdResult{text: styleMuted.Render("/branch: wait for the current turn to finish")}
	}

	parent := m.opts.Session
	// Snapshot the parent so the on-disk version reflects the exact
	// state we're forking from. persistSession sources Messages straight
	// from the agent, which is what we want.
	m.persistSession()
	if m.lastErr != nil {
		err := m.lastErr
		m.lastErr = nil
		return cmdResult{text: styleErr.Render("/branch: save parent failed: " + err.Error())}
	}

	child := parent.Fork()
	if err := m.opts.Store.Save(child); err != nil {
		return cmdResult{text: styleErr.Render("/branch: save child failed: " + err.Error())}
	}
	m.opts.Session = child
	// The fork has done zero turns of its own work yet — the inherited
	// messages are history, not credit toward the child's counters.
	m.resetSessionCounters()

	return cmdResult{text: styleMuted.Render(fmt.Sprintf(
		"branched: %s → %s (continuing on new branch; parent intact at %s)",
		parent.ID, child.ID, m.opts.Store.Dir()))}
}

// The actual LLM call runs in the returned tea.Cmd so the UI stays responsive;
// when it finishes it posts a compactDoneMsg that Update() handles by swapping
// the agent's history in via Reset().
func cmdCompact(m *Model, _ string) cmdResult {
	if m.streaming {
		return cmdResult{text: styleMuted.Render("/compact: wait for the current turn to finish")}
	}
	// A summariser is already in flight (manual or auto). Starting a
	// second one would summarise the same history twice and race the two
	// Reset calls.
	if m.compacting {
		return cmdResult{text: styleMuted.Render("/compact: already compacting")}
	}
	msgs := m.opts.Agent.Messages()
	// Anything ≤ 2 is just [system, possibly one user msg] — nothing
	// useful to compress, and would produce a meaningless summary.
	if len(msgs) <= 2 {
		return cmdResult{text: styleMuted.Render("/compact: history is already short — nothing to summarise")}
	}

	m.compacting = true
	return cmdResult{
		text:  styleMuted.Render(fmt.Sprintf("compacting %d messages — calling %s …", len(msgs)-1, m.opts.Model)),
		extra: startCompactCmd(m, "manual"),
	}
}

// cmdUpgrade triggers the same self-replace flow as `seek -upgrade` from
// inside the TUI.
func cmdUpgrade(m *Model, args string) cmdResult {
	if m.streaming {
		return cmdResult{text: styleMuted.Render("/upgrade: wait for the current turn to finish")}
	}
	var force, dryRun bool
	for tok := range strings.FieldsSeq(args) {
		switch tok {
		case "--force", "-force":
			force = true
		case "--dry-run", "-dry-run":
			dryRun = true
		default:
			return cmdResult{text: styleMuted.Render(
				fmt.Sprintf("/upgrade: unknown flag %q — usage: /upgrade [--force] [--dry-run]", tok))}
		}
	}
	prefix := "/upgrade: checking GitHub for the latest release…"
	if dryRun {
		prefix = "/upgrade: dry run — will verify checksum but skip replace"
	}
	return cmdResult{
		text:  styleMuted.Render(prefix),
		extra: startUpgradeCmd(force, dryRun),
	}
}

// We use context.Background() rather than m.opts.Ctx because cancelling here
// on Ctrl+C is awkward — most of the work is a single HTTP body read and an
// atomic rename, neither of which benefits from cancellation.
func startUpgradeCmd(force, dryRun bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		// Stderr is suppressed — Run's pretty progress lines would
		// fight with bubbletea's render. We surface only the final
		// success/failure message via upgradeDoneMsg.
		res, err := upgrade.Run(ctx, upgrade.Options{
			Owner:    "whyiyhw",
			Repo:     "seek",
			Current:  VersionString(),
			AllowDev: force,
			DryRun:   dryRun,
			Stderr:   io.Discard,
			Stdout:   io.Discard,
		})
		out := upgradeDoneMsg{}
		switch {
		case err == upgrade.ErrAlreadyLatest:
			out.AlreadyLatest = true
			if res != nil {
				out.NewTag = res.To
			}
		case err != nil:
			out.Err = err
		default:
			out.DryRun = res.DryRun
			out.NewTag = res.To
		}
		return out
	}
}

// On a successful install we add a "restart seek to run v…" nudge — the
// running process still has the OLD binary mapped, only the next launch picks
// up the new one.
func (m *Model) handleUpgradeDone(msg upgradeDoneMsg) []tea.Cmd {
	var line string
	switch {
	case msg.Err != nil:
		line = lipgloss.NewStyle().Foreground(colourToolErr).Render(
			fmt.Sprintf("/upgrade failed: %v", msg.Err))
	case msg.AlreadyLatest:
		line = styleMuted.Render(fmt.Sprintf("/upgrade: already on the latest release (%s)", msg.NewTag))
		// We're on the latest — clear any stale "new tag" status hint.
		m.upgradeAvailable = ""
	case msg.DryRun:
		line = styleMuted.Render(fmt.Sprintf("/upgrade dry-run OK: checksum verified for %s (binary not replaced)", msg.NewTag))
	default:
		line = lipgloss.NewStyle().Foreground(colourOk).Render(
			fmt.Sprintf("/upgrade: installed %s — restart seek to run the new binary", msg.NewTag))
		// We just wrote the new binary; clear the nudge so the bar
		// doesn't keep advertising the upgrade after it's done.
		m.upgradeAvailable = ""
	}
	return []tea.Cmd{m.appendHistory(line)}
}

// startCatalogRefreshCmd runs the OpenCode catalogue fetch off the render
// loop. It borrows the session context so Ctrl+C-quit cancels an
// in-flight request instead of leaving a goroutine behind.
func startCatalogRefreshCmd(m *Model) tea.Cmd {
	refresh := m.opts.RefreshOpenCodeModels
	parentCtx := m.opts.Ctx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parentCtx, 20*time.Second)
		defer cancel()
		n, err := refresh(ctx)
		return catalogRefreshedMsg{rows: n, err: err}
	}
}

// handleCatalogRefreshed renders the `/model refresh` outcome. A failure
// is informational, not fatal: the previously installed catalogue (or the
// compiled baseline) stays in force.
func (m *Model) handleCatalogRefreshed(msg catalogRefreshedMsg) []tea.Cmd {
	var line string
	switch {
	case msg.err != nil:
		line = lipgloss.NewStyle().Foreground(colourToolErr).Render(
			fmt.Sprintf("/model refresh failed: %v (keeping the current list)", msg.err))
	default:
		line = lipgloss.NewStyle().Foreground(colourOk).Render(
			fmt.Sprintf("/model refresh: %d models — /model to pick", msg.rows))
	}
	return []tea.Cmd{m.appendHistory(line)}
}

// startCompactCmd returns the tea.Cmd that actually runs Summarise. We
// capture the agent + ctx by value here so the closure is independent
// of any later state changes on m.
func startCompactCmd(m *Model, trigger string) tea.Cmd {
	ag := m.opts.Agent
	hreg := m.opts.Hooks
	parentCtx := m.opts.Ctx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	clockNow := m.clockNow
	return func() tea.Msg {
		// The span starts here (not when the caller built the Cmd): what
		// the user waits for is hook + summariser, and the trace row's
		// dur_ms is the only place that number is recorded.
		start := clockNow()
		// 60s ceiling on the summariser. Ctrl+C at the TUI level
		// applies via parent ctx cancellation if the user hits Ctrl+C.
		ctx, cancel := context.WithTimeout(parentCtx, 60*time.Second)
		defer cancel()
		// PreCompact observer (feature-orchestration D15) — fired HERE,
		// inside the tea.Cmd and immediately before the summariser call,
		// not on the Update goroutine: a shell hook may block for its
		// timeout and freezing the UI mid-/compact is a real regression.
		// Firing here also guarantees the event precedes the LLM call,
		// which is the point of the point. trigger labels who asked:
		// "manual" (/compact) or "auto" (maybeAutoCompact).
		hreg.NotifyPreCompact(ctx, hooks.PreCompactEvent{Trigger: trigger})
		summary, usage, err := ag.Summarise(ctx)
		return compactDoneMsg{
			summary: summary,
			usage:   usage,
			trigger: trigger,
			err:     err,
			elapsed: clockNow().Sub(start),
		}
	}
}

// Refuses to run mid-stream — the reasoner needs the full settled history, not
// a half-streamed turn.
//
// --dry-run previews only the skill segment: the full funnel runs, the report
// shows every layer's verdict plus truncated draft previews, and nothing is
// written anywhere.
func cmdDistill(m *Model, args string) cmdResult {
	dryRun := false
	for _, a := range strings.Fields(args) {
		switch a {
		case "--dry-run":
			dryRun = true
		default:
			return cmdResult{text: styleMuted.Render(fmt.Sprintf(
				"/distill: unknown argument %q (usage: /distill [--dry-run])", a))}
		}
	}
	if m.streaming {
		return cmdResult{text: styleMuted.Render("/distill: wait for the current turn to finish")}
	}
	if m.opts.Distiller == nil || m.opts.MemoryProject == nil {
		return cmdResult{text: styleMuted.Render(
			"/distill: project memory is unavailable in this session (--no-save or load failure)")}
	}
	msgs := m.opts.Agent.Messages()
	// A bare [system, one user message] history has nothing to
	// distill — the model would just produce noise. Cut early.
	if len(msgs) <= 2 {
		return cmdResult{text: styleMuted.Render(
			"/distill: session is too short to extract decisions yet — keep going and try again later")}
	}

	if dryRun {
		return cmdDistillDryRun(m)
	}

	// A session that fails the gate silently skips the skill pass — the M pass
	// runs exactly as before; a muted note explains what was skipped and why,
	// because "nothing happened" is indistinguishable from "broken" without
	// it.
	skillPass := tea.Cmd(nil)
	if m.opts.SkillDistiller != nil && m.opts.Skills != nil {
		gate := skilldistill.MechanicalGate(msgs)
		if gate.Pass {
			m.skillDistilling = true
			m.skillDistillGate = gate.Detail
			skillPass = startSkillDistillCmd(m, false)
		} else {
			m.distilling = true
			m.distillSince = time.Now()
			m.distillMsgCount = len(msgs) - 1
			return cmdResult{
				text:  styleMuted.Render(fmt.Sprintf("/distill: skill drafts skipped — session has %s", gate.Detail)),
				extra: startDistillCmd(m),
			}
		}
	}

	m.distilling = true
	m.distillSince = time.Now()
	m.distillMsgCount = len(msgs) - 1
	mPass := startDistillCmd(m)
	if skillPass == nil {
		return cmdResult{extra: mPass}
	}
	return cmdResult{extra: tea.Batch(mPass, skillPass)}
}

// cmdDistillDryRun is the /distill --dry-run path: run the full skill funnel —
// L0 gate, L1 extraction (with its prompt dedup), evidence verification, L2 —
// and report what it WOULD produce, without opening any review modal and
// without touching .drafts/ (or anything else).
func cmdDistillDryRun(m *Model) cmdResult {
	if m.opts.SkillDistiller == nil || m.opts.Skills == nil {
		return cmdResult{text: styleMuted.Render(
			"/distill --dry-run: skill segment unavailable in this session (no DeepSeek client or no skills loaded)")}
	}
	msgs := m.opts.Agent.Messages()
	gate := skilldistill.MechanicalGate(msgs)
	if !gate.Pass {
		// Byte-identical to the real run's skip line — a failing gate
		// should read the same whichever mode asked.
		return cmdResult{text: styleMuted.Render(fmt.Sprintf(
			"/distill: skill drafts skipped — session has %s", gate.Detail))}
	}
	m.skillDistilling = true
	m.skillDistillGate = gate.Detail
	return cmdResult{
		text:  styleMuted.Render("/distill dry-run: running the skill funnel — nothing will be written"),
		extra: startSkillDistillCmd(m, true),
	}
}

// Parent ctx cancellation (SIGINT) propagates so Ctrl+C still kills the call.
func startDistillCmd(m *Model) tea.Cmd {
	distiller := m.opts.Distiller
	history := m.opts.Agent.Messages()
	parentCtx := m.opts.Ctx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parentCtx, 90*time.Second)
		defer cancel()
		candidates, err := distiller.Distill(ctx, history)
		return distillDoneMsg{candidates: candidates, err: err}
	}
}

// We deliberately bypass internal/checkpointcli here: it sits behind a
// flag.FlagSet that would intercept "--session" and fight TUI conventions.

func cmdCheckpoints(m *Model, _ string) cmdResult {
	if m.opts.Checkpoint == nil {
		return cmdResult{text: styleMuted.Render("/checkpoints: unavailable (--no-save or session not initialised)")}
	}
	list, err := m.opts.Checkpoint.ListGitCheckpoints()
	if err != nil {
		return cmdResult{text: styleErr.Render("/checkpoints: " + err.Error())}
	}
	if len(list) == 0 {
		return cmdResult{text: styleMuted.Render("no git checkpoints yet — they're written before the first destructive action of each turn")}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", styleMuted.Render(fmt.Sprintf("session %s", m.opts.Checkpoint.SessionID())))
	fmt.Fprintf(&b, "%-5s %-19s %-10s %s\n", "TURN", "TIMESTAMP", "BRANCH", "LABEL")
	for _, c := range list {
		branch := c.Branch
		if branch == "" {
			branch = "-"
		}
		fmt.Fprintf(&b, "%-5d %-19s %-10s %s\n",
			c.Turn,
			c.TS.Local().Format("2006-01-02 15:04:05"),
			truncateForCheckpoint(branch, 10),
			truncateForCheckpoint(c.Label, 64))
	}
	return cmdResult{text: b.String()}
}

func cmdRestore(m *Model, args string) cmdResult {
	if m.opts.Checkpoint == nil {
		return cmdResult{text: styleMuted.Render("/restore: unavailable (--no-save or session not initialised)")}
	}
	tokens := strings.Fields(args)
	turn := 0 // 0 → last
	force := false
	for _, tk := range tokens {
		switch tk {
		case "--force", "-f":
			force = true
		case "last", "latest":
			turn = 0
		default:
			n, err := strconv.Atoi(tk)
			if err != nil || n <= 0 {
				return cmdResult{text: styleErr.Render(fmt.Sprintf("/restore: invalid turn %q (try a positive integer or `last`)", tk))}
			}
			turn = n
		}
	}
	ctx, cancel := context.WithTimeout(m.opts.Ctx, 30*time.Second)
	defer cancel()
	res, err := m.opts.Checkpoint.RestoreGit(ctx, checkpoint.RestoreOptions{Turn: turn, Force: force})
	if err != nil {
		return cmdResult{text: styleErr.Render("/restore: " + err.Error())}
	}
	return cmdResult{text: fmt.Sprintf("restored turn %d (%d file(s) reset); HEAD unchanged at %s",
		res.Checkpoint.Turn, len(res.AffectedFiles), res.Checkpoint.HeadBefore)}
}

func cmdUndo(m *Model, args string) cmdResult {
	if m.opts.Checkpoint == nil {
		return cmdResult{text: styleMuted.Render("/undo: unavailable (--no-save or session not initialised)")}
	}
	tokens := strings.Fields(args)
	path := ""
	force := false
	for _, tk := range tokens {
		switch tk {
		case "--force", "-f":
			force = true
		default:
			if !strings.HasPrefix(tk, "-") {
				path = tk
			}
		}
	}
	results, err := m.opts.Checkpoint.Undo(checkpoint.UndoOptions{Path: path, Force: force})
	if err != nil {
		if len(results) == 0 {
			return cmdResult{text: styleErr.Render("/undo: " + err.Error())}
		}
		// Partial success.
		return cmdResult{text: fmt.Sprintf("/undo: %d step(s) ok; stopped at: %s", len(results), err.Error())}
	}
	if len(results) == 0 {
		return cmdResult{text: styleMuted.Render("/undo: nothing to undo")}
	}
	var b strings.Builder
	for _, r := range results {
		fmt.Fprintf(&b, "undone: %s\n", r.Restored)
	}
	return cmdResult{text: strings.TrimRight(b.String(), "\n")}
}

func cmdRedo(m *Model, args string) cmdResult {
	if m.opts.Checkpoint == nil {
		return cmdResult{text: styleMuted.Render("/redo: unavailable (--no-save or session not initialised)")}
	}
	tokens := strings.Fields(args)
	path := ""
	force := false
	for _, tk := range tokens {
		switch tk {
		case "--force", "-f":
			force = true
		default:
			if !strings.HasPrefix(tk, "-") {
				path = tk
			}
		}
	}
	results, err := m.opts.Checkpoint.Redo(checkpoint.RedoOptions{Path: path, Force: force})
	if err != nil {
		if len(results) == 0 {
			return cmdResult{text: styleErr.Render("/redo: " + err.Error())}
		}
		return cmdResult{text: fmt.Sprintf("/redo: %d step(s) ok; stopped at: %s", len(results), err.Error())}
	}
	if len(results) == 0 {
		return cmdResult{text: styleMuted.Render("/redo: nothing to redo")}
	}
	var b strings.Builder
	for _, r := range results {
		fmt.Fprintf(&b, "redone: %s\n", r.Restored)
	}
	return cmdResult{text: strings.TrimRight(b.String(), "\n")}
}

// truncateForCheckpoint trims a string to n runes with a horizontal-
// ellipsis suffix. Local helper so the checkpoint commands don't pull
// in a heavyweight unicode helper.
func truncateForCheckpoint(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}

func cmdAgents(m *Model, args string) cmdResult {
	// --all (or -a) widens the filter to the whole project; default scope is
	// the current session only (PRD §4.2 "当前 session 已 spawn 的子").
	// subagents.jsonl is project-scoped on disk and accumulates across
	// sessions, so an unfiltered dump grows unbounded over a project's
	// lifetime. Dispatch happens BEFORE the Subagents nil-gate: the registry
	// is loaded independently of the spawn Manager (it exists even in
	// --no-save sessions).
	showAll := false
	for tok := range strings.FieldsSeq(args) {
		switch tok {
		case "--all", "-a":
			showAll = true
		case "types":
			return cmdAgentTypes(m)
		default:
			return cmdResult{text: styleErr.Render("/agents: unknown arg " + tok + " (only --all / -a / types)")}
		}
	}

	if m.opts.Subagents == nil {
		return cmdResult{text: styleMuted.Render("/agents: unavailable (--no-save or session not initialised)")}
	}

	// If Session is nil (defensive — Subagents wiring in cmd/seek already
	// requires activeSession), fall back to --all behaviour so the user still
	// sees something rather than a confusing "no subagents" message.
	currentSid := ""
	if m.opts.Session != nil {
		currentSid = m.opts.Session.ID
	}
	filter := subagent.ListFilter{}
	if !showAll && currentSid != "" {
		filter.ParentSid = currentSid
	}
	subs, err := m.opts.Subagents.List(filter)
	if err != nil {
		return cmdResult{text: styleErr.Render("/agents: " + err.Error())}
	}
	if len(subs) == 0 {
		if showAll || currentSid == "" {
			return cmdResult{text: agentTypesHint(m, styleMuted.Render("no subagents in this project yet — the model spawns them via the `agent` tool"))}
		}
		// Empty in current session — check if there's project-wide
		// history so the hint can point at --all rather than just
		// saying "spawn one".
		all, _ := m.opts.Subagents.List(subagent.ListFilter{})
		if len(all) > 0 {
			return cmdResult{text: agentTypesHint(m, styleMuted.Render(fmt.Sprintf("no subagents in this session yet — pass `--all` to see %d from prior sessions in this project", len(all))))}
		}
		return cmdResult{text: agentTypesHint(m, styleMuted.Render("no subagents in this project yet — the model spawns them via the `agent` tool"))}
	}

	// TURNS column intentionally dropped: the event index (subagents.jsonl)
	// carries Tokens on the completed event but not a turn count — the turn
	// number lives in the wire-format footer the tool result already echoes.
	var b strings.Builder

	// Scope banner — tells the user whether they're looking at
	// just this session or the whole project, and how to switch.
	// Muted so it doesn't compete with the data rows.
	if showAll || currentSid == "" {
		fmt.Fprintf(&b, "%s\n", styleMuted.Render(fmt.Sprintf("scope: all project sessions (%d subagents)", len(subs))))
	} else {
		fmt.Fprintf(&b, "%s\n", styleMuted.Render(fmt.Sprintf("scope: current session %s (%d subagents) — pass `--all` for project-wide", shortSubSid(currentSid), len(subs))))
	}
	fmt.Fprintf(&b, "%-8s %-11s %-4s %-10s %-50s %8s\n",
		"SUB-SID", "TYPE", "MODE", "STATUS", "DESCRIPTION", "TOKENS")
	for _, s := range subs {
		tokens := s.Tokens.Prompt + s.Tokens.Completion
		fmt.Fprintf(&b, "%-8s %-11s %-4s %-10s %-50s %8d\n",
			truncateForCheckpoint(shortSubSid(s.SubSid), 8),
			truncateForCheckpoint(string(s.Type), 11),
			subagentModeLabel(s),
			truncateForCheckpoint(string(s.Status), 10),
			truncateForCheckpoint(s.Description, 50),
			tokens)
	}
	return cmdResult{text: agentTypesHint(m, strings.TrimRight(b.String(), "\n"))}
}

// The ✓ is fine in scrollback (tool-result lines already use it); the
// status-bar-only width-oracle rule doesn't apply to panel text.
func subagentModeLabel(s subagent.Subagent) string {
	switch {
	case s.Background && s.Notified:
		return "bg✓"
	case s.Background:
		return "bg"
	default:
		return "-"
	}
}

// With no agents directories the default view is byte-identical to the
// pre-P2-a output (feature-orchestration P2-a acceptance #3).
func agentTypesHint(m *Model, base string) string {
	if m.opts.AgentTypes == nil || m.opts.AgentTypes.CustomCount() == 0 {
		return base
	}
	return base + "\n" + styleMuted.Render(fmt.Sprintf(
		"%d custom agent type(s) defined — /agents types to list them",
		m.opts.AgentTypes.CustomCount()))
}

func cmdAgentTypes(m *Model) cmdResult {
	if m.opts.AgentTypes == nil {
		return cmdResult{text: styleMuted.Render("/agents types: unavailable (--no-save or session not initialised)")}
	}
	defs := m.opts.AgentTypes.List()
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", styleMuted.Render(fmt.Sprintf("%d agent type(s) defined (project > user > config > builtin on name collision)", len(defs))))
	fmt.Fprintf(&b, "%-18s %-8s %-22s %s\n", "TYPE", "ORIGIN", "LANE", "DESCRIPTION")
	for _, d := range defs {
		lane := "inherit"
		switch {
		case d.Provider != "" && d.Model != "":
			lane = d.Provider + "/" + d.Model
		case d.Provider != "":
			lane = d.Provider
		case d.Model != "":
			lane = d.Model
		}
		if d.Effort != "" {
			lane += " effort=" + d.Effort
		}
		fmt.Fprintf(&b, "%-18s %-8s %-22s %s\n",
			truncateForCheckpoint(d.Name, 18),
			truncateForCheckpoint(d.Origin.String(), 8),
			truncateForCheckpoint(lane, 22),
			truncateForCheckpoint(d.Description, 60))
	}
	// Overridden names get a provenance footer so a shadowed
	// definition (project explore.md over the built-in explore) is
	// visible rather than a mystery.
	for _, d := range defs {
		if sh := m.opts.AgentTypes.Shadowed(d.Name); len(sh) > 0 {
			fmt.Fprintf(&b, "%s\n", styleMuted.Render(fmt.Sprintf(
				"%s overrides: %s", d.Name, strings.Join(sh, ", "))))
		}
	}
	return cmdResult{text: strings.TrimRight(b.String(), "\n")}
}

// shortSubSid mirrors internal/subagent.shortSid — the random suffix after the
// last hyphen — but is duplicated here so the TUI doesn't import a private
// helper.
func shortSubSid(subSid string) string {
	if i := strings.LastIndex(subSid, "-"); i >= 0 && i < len(subSid)-1 {
		return subSid[i+1:]
	}
	return subSid
}

// Reads from disk (Manager.ListFromDisk) so worktrees from prior seek sessions
// show up too. The `git worktree list --porcelain` roundtrip is bounded (one
// shell-out per /worktrees invocation, no per-row Status to keep the latency
// low) — change-count is LEFT OUT here for the same reason: running git status
// N times would block the TUI on large projects.

func cmdWorktrees(m *Model, _ string) cmdResult {
	if m.opts.Worktrees == nil {
		return cmdResult{text: styleMuted.Render("/worktrees: unavailable (not a git repository, or Manager not wired)")}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wts, err := m.opts.Worktrees.ListFromDisk(ctx)
	if err != nil {
		return cmdResult{text: styleErr.Render("/worktrees: " + err.Error())}
	}
	if len(wts) == 0 {
		return cmdResult{text: styleMuted.Render("no seek-managed worktrees — created by `agent` tool with isolation=\"worktree\" or direct `enter_worktree` calls")}
	}
	// Sort newest-first by ID (which embeds a timestamp) — same
	// convention as /agents.
	sort.Slice(wts, func(i, j int) bool { return wts[i].ID > wts[j].ID })

	var b strings.Builder
	fmt.Fprintf(&b, "%-22s %-30s %s\n", "WT-ID", "BRANCH", "PATH")
	for _, w := range wts {
		fmt.Fprintf(&b, "%-22s %-30s %s\n",
			truncateForCheckpoint(w.ID, 22),
			truncateForCheckpoint(w.Branch, 30),
			w.Path)
	}
	b.WriteString(styleMuted.Render("tip: `git -C <path> status` for per-tree change counts; `seek worktree gc` to prune rescue stashes"))
	return cmdResult{text: strings.TrimRight(b.String(), "\n")}
}
