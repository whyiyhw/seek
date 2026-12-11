// Package paths is seek's single source of truth for user-data
// directories. Everything user-scoped (sessions, MCP config, user-level
// skills) lives under one root so users have exactly one place to back
// up, sync, or symlink.
//
// Resolution order for the root:
//
//  1. $SEEK_HOME — explicit override for users who want to move the
//     directory (network drive, dotfiles repo, multi-config setups).
//  2. ~/.seek/  — the default. Cross-platform: on Unix it's
//     /home/<user>/.seek/, on macOS /Users/<user>/.seek/, on
//     Windows C:\Users\<user>\.seek\.
package paths

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
)

// envHome is the environment variable users set to override the
// default ~/.seek/ root. Exported as a name (not the value) so
// docs and error messages can reference it consistently.
const envHome = "SEEK_HOME"

// Home returns the seek user-data root directory. Empty string and a
// non-nil error mean "couldn't determine a home directory" — the
// caller's behaviour at that point should be the same as if the
// directory didn't exist (no sessions, no user skills, no mcp config).
func Home() (string, error) {
	if v := os.Getenv(envHome); v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("paths: home dir: %w", err)
	}
	return filepath.Join(home, ".seek"), nil
}

// Sessions returns the directory holding persisted conversation files
// (one JSONL per session). The caller is responsible for creating the
// directory if it doesn't yet exist; this function only returns the
// resolved path.
func Sessions() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "sessions"), nil
}

// MCPConfig returns the path to the MCP server configuration file
// (mcp.json). May not exist — having no MCP servers configured is a
// normal state and the caller should treat ENOENT as "no servers".
func MCPConfig() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "mcp.json"), nil
}

// Cache returns the user-level cache directory (~/.seek/cache/) for
// regenerable artifacts — e.g. the clipboard temp PNGs (M-imgpaste).
// Safe to delete; contents are recreated as needed. The caller creates
// the directory if needed.
func Cache() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "cache"), nil
}

// UserSkills returns the user-level skills directory (~/.seek/skills/).
// Project-level skills live at <project>/.seek/skills/ which is NOT
// computed here — it's relative to whatever working directory the
// caller has resolved.
func UserSkills() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "skills"), nil
}

// UserSkillStats returns the path to the global call-statistics
// JSONL file (~/.seek/skills/.stats.jsonl). Per PRD v2 §4.3 the
// stats file lives inside UserSkills so it ships alongside the
// skills it describes. Filename starts with `.` so the skill
// loader skips it during directory scans (single source of truth
// for that filter rule).
func UserSkillStats() (string, error) {
	dir, err := UserSkills()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ".stats.jsonl"), nil
}

// UserAgents returns the user-level typed-agent definitions directory
// (~/.seek/agents/), the agent-type counterpart of UserSkills
// (feature-orchestration.md D10). Project-level definitions live at
// <project>/.seek/agents/ and are NOT computed here. Read-only at
// runtime — the loader (internal/agenttypes) scans it; writes belong
// to internal/agentsmgr.
func UserAgents() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "agents"), nil
}

// Projects returns the parent directory holding per-project state
// (~/.seek/projects/). Each project has its own subdirectory keyed by a
// 16-char SHA-256 prefix of its absolute path — see ProjectID.
func Projects() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "projects"), nil
}

// ProjectID returns the 16-char hex prefix of sha256(absPath) — the
// canonical on-disk identifier used to namespace project state under
// ~/.seek/projects/. 16 hex chars = 64 bits of namespace; collision
// probability is negligible at personal-scale project counts.
//
// Stable across machines for the same absolute path. Independent of
// git remote / branch state — moving the project on disk (e.g. via
// rename) produces a different ID. That's a deliberate trade-off:
// content-based identity would couple to file contents and break on
// every edit; path-based identity is stable for as long as the path
// is.
//
// CONTRACT: absPath is hashed byte-for-byte — no symlink, case, or
// Unicode normalisation happens here. Two spellings of the same
// physical directory are two IDs: on macOS /tmp is a symlink to
// /private/tmp AND os.Getwd honours the shell's logical $PWD, so the
// same cwd can surface as either spelling. Callers must pass a
// canonical physical path — resolve once with filepath.EvalSymlinks
// at the point where cwd is first made absolute, then reuse that
// string everywhere in the process. Why not normalise in here:
// EvalSymlinks is a filesystem call that errors on not-yet-created
// paths (worktrees anchor before their dirs exist), so the silent
// fallback would make identity depend on filesystem state and break
// the cross-machine promise above. The memory lane dedupes aliases
// independently via the <project>/.seek/project-id pointer
// (internal/memory resolveProjectID), which every spelling of the
// path can read; pointer-less consumers (checkpoints, subagents
// index, plans, assets) fork on alias spellings — accepted, since
// real lanes (Zed, paseo --cwd) pass canonical paths. Decision
// c_4c6dar; see docs/pitfalls.md "ProjectID hashes the path string,
// not the directory".
func ProjectID(absPath string) string {
	sum := sha256.Sum256([]byte(absPath))
	return hex.EncodeToString(sum[:])[:16]
}

// ProjectDir returns ~/.seek/projects/<id>/ for the given absolute
// project path. Does NOT create the directory — callers requiring the
// directory to exist should MkdirAll separately so the failure mode is
// theirs to handle.
func ProjectDir(absPath string) (string, error) {
	root, err := Projects()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, ProjectID(absPath)), nil
}

// ProjectPlans returns ~/.seek/projects/<id>/plans/ for the given
// absolute project path. Used by the plan artifact writer
// (internal/tools/plan/artifact.go) — see PRD docs/prd/archive/feature-plan-mode.md
// §八. Does NOT create the directory.
func ProjectPlans(absPath string) (string, error) {
	dir, err := ProjectDir(absPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "plans"), nil
}

// ProjectAssets returns ~/.seek/projects/<id>/assets/ for the given
// absolute project path — the content-addressed image store for
// natively-attached vision images (feature-vision D5,
// internal/assets). Creation is deferred to first Store; this helper
// only computes the path.
func ProjectAssets(absPath string) (string, error) {
	dir, err := ProjectDir(absPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "assets"), nil
}

// Soul returns the path to the L-layer (long-term / cross-project user
// traits) markdown file at ~/.seek/soul.md. The file may not exist —
// that's the steady state until `seek -dream` produces L candidates.
func Soul() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "soul.md"), nil
}

// ProjectSessionDir returns ~/.seek/projects/<id>/sessions/<sid>/ for the
// given absolute project path and session id. Used by the v3 checkpoint
// subsystem as the per-session scratch space — feature PRD docs/prd/
// feature-checkpoint.md §3.2. Does NOT create the directory.
//
// Note: this is NOT where session JSONL files live (those stay flat
// under ~/.seek/sessions/<id>.jsonl for backward-compat). This is the
// per-project, per-session sidecar dir that holds checkpoint blobs +
// indexes, scoped so cleanup on SessionEnd is a simple RemoveAll.
func ProjectSessionDir(absPath, sid string) (string, error) {
	if sid == "" {
		return "", fmt.Errorf("paths: ProjectSessionDir: empty session id")
	}
	dir, err := ProjectDir(absPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sessions", sid), nil
}

// SessionCheckpointDir returns the per-session checkpoint root:
// ~/.seek/projects/<id>/sessions/<sid>/. The checkpoint subsystem
// (internal/checkpoint) hangs its `checkpoints.jsonl` (git index) and
// `checkpoints/` subdir (file CAS blob store + index) under this root.
// Does NOT create the directory — callers MkdirAll on first use.
//
// Why per-project + per-session rather than per-session-only: the
// project ID is stable across machines for the same path, so a future
// "list all checkpoints for this project" UI has a natural namespace,
// and cleanup is a single RemoveAll without grepping for the session
// across multiple roots.
func SessionCheckpointDir(absPath, sid string) (string, error) {
	return ProjectSessionDir(absPath, sid)
}

// SubagentsIndex returns ~/.seek/projects/<id>/subagents.jsonl — the
// project-wide event-source index of parent → subagent relations
// (one event per spawn / completion / failure / kill / orphan). See
// docs/prd/archive/feature-subagent.md §3.4 for the event schema and folding
// rules. Does NOT create the file or parent directory; callers
// MkdirAll the project dir and append to the file lazily.
//
// Why project-scoped (not session-scoped): a "list all subagents I
// ever spawned in this project" view spans sessions, and the
// orphan-recovery scan on seek startup needs one file per project,
// not N files keyed by historical session IDs.
func SubagentsIndex(absPath string) (string, error) {
	dir, err := ProjectDir(absPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "subagents.jsonl"), nil
}

// SubagentSessionDir returns the per-subagent directory rooted at
// ~/.seek/projects/<id>/sessions/<sid>/subagents/<sub-sid>/. The
// directory holds transcript.jsonl (the subagent's own session
// JSONL, schema_version=2), plus optional plans/ and checkpoints/
// subdirectories that are created lazily when the subagent calls
// propose or triggers a destructive operation. See feature PRD
// docs/prd/archive/feature-subagent.md §3.3 for the full layout.
//
// Does NOT create the directory. Both `sid` (parent session id) and
// `subSid` (subagent's own short id) are required.
func SubagentSessionDir(absPath, sid, subSid string) (string, error) {
	if sid == "" {
		return "", fmt.Errorf("paths: SubagentSessionDir: empty parent session id")
	}
	if subSid == "" {
		return "", fmt.Errorf("paths: SubagentSessionDir: empty subagent id")
	}
	dir, err := ProjectSessionDir(absPath, sid)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "subagents", subSid), nil
}

// CronDir returns ~/.seek/cron/ — the v5 柱 H routines root
// (feature-routines.md §3.1). Houses jobs.jsonl, tick.lock,
// runs/ and triggers/ subdirs. Does NOT create the directory;
// callers MkdirAll at write time. Single-user single-machine —
// no per-project subdivision (a cron job IS project-scoped via
// its project_root field but the registry is host-global).
func CronDir() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "cron"), nil
}

// CronJobs returns ~/.seek/cron/jobs.jsonl. The registered cron
// job list, rewritten atomically by internal/routines.Store on
// every mutation (write-tmp-rename dance).
func CronJobs() (string, error) {
	dir, err := CronDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "jobs.jsonl"), nil
}

// CronTickLock returns ~/.seek/cron/tick.lock — the host-wide
// advisory flock file. tick acquires LOCK_NB (skip-on-conflict
// because OS scheduler will fire again in ~1 min); Store
// mutations acquire LOCK_EX (block, usually < 1ms). See
// feature-routines.md §3.6 for the locking matrix.
func CronTickLock() (string, error) {
	dir, err := CronDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tick.lock"), nil
}

// CronRuns returns ~/.seek/cron/runs/ — per-run JSONL records
// (one file per fire) plus per-job advisory locks
// (<name>.lock). Does NOT create the directory.
func CronRuns() (string, error) {
	dir, err := CronDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "runs"), nil
}

// CronEnv returns ~/.seek/cron/env — optional dotenv-style overlay
// applied on top of the OS scheduler's inherited environment when
// `seek cron tick` spawns each due job's subprocess
// (feature-routines.md §3.9 "G3: subprocess env"). Solves the
// launchd/systemd/cron problem where the scheduler hands seek a
// minimal env (no DEEPSEEK_API_KEY, no PATH beyond /usr/bin:/bin)
// without forcing users to embed secrets in their plist/unit file.
//
// Format: one KEY=VALUE per line; lines starting with `#` and blank
// lines are ignored; no shell expansion. Returned path may not exist
// (the common case — opt-in feature); callers MUST tolerate
// os.IsNotExist on read.
func CronEnv() (string, error) {
	dir, err := CronDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "env"), nil
}

// CronTriggers returns ~/.seek/cron/triggers/ — the file-bridge
// inbox for external systems (CI webhooks, IDE plugins). Each
// .json file in here gets consumed + deleted by tick. M11.3
// dependency; the helper lives here in M11.2 alongside the
// other cron paths for cohesion.
func CronTriggers() (string, error) {
	dir, err := CronDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "triggers"), nil
}

// TasksDir returns ~/.seek/tasks/ — the registry for lifetime-detached
// task processes (v8 柱 V1, docs/prd/archive/feature-task-lifetime.md). One
// `<id>.jsonl` fact log + one `<id>.log` output file per task. Does NOT
// create the directory; the task store MkdirAlls on first append.
//
// Why user-level and not per-project: `seek ps` is a host-wide question
// ("what did I leave running on this machine"), and a task id must stay
// resolvable from a shell cd'd anywhere. Project attribution is a field
// inside each record, not a directory dimension.
func TasksDir() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "tasks"), nil
}

// ServeDir returns ~/.seek/serve/ — the root for the remote control
// plane's persistent state (feature-remote-control-plane.md M1):
// bindings.json (ConvID ↔ project ↔ session) and env (frontend
// credentials). Does NOT create the directory; callers MkdirAll at
// write time. The serve process is the only writer — seek core
// never touches this directory.
func ServeDir() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "serve"), nil
}

// AutopilotDir returns ~/.seek/autopilot/ — the unattended-run ledger
// root (v8 §9.5③3 wiring: R2 verdict persistence). Houses
// reports.jsonl, one JSON line per completed autopilot run. Does NOT
// create the directory; the append path MkdirAlls on first write.
//
// User-level, not per-project, for the same reason TasksDir is: the
// ledger answers "what did unattended runs conclude on this machine"
// across projects — §9.1-style doubt-rate recomputation reads it
// host-wide, and project attribution lives inside each row's fields.
func AutopilotDir() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "autopilot"), nil
}

// AutopilotReports returns ~/.seek/autopilot/reports.jsonl — the
// append-only verdict ledger (v8 §9.5③3). One line per completed
// `seek autopilot run`: ts/goal/verdict/pass/doubt/fail/model/tokens/
// cost/git Δ/judge_errors. Written O_APPEND single-Write by
// internal/autopilot.AppendReportLine; may not exist yet (no run
// completed on this machine — callers treat ENOENT as empty).
func AutopilotReports() (string, error) {
	dir, err := AutopilotDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "reports.jsonl"), nil
}

// UserKeybindings returns the user-level keybindings file
// (~/.seek/keybindings.toml). May not exist — that's the common case
// for users who never customise; callers (internal/keymap.Load)
// silently fall back to defaults. See PRD docs/prd/archive/feature-tui-ergonomics.md §4.1.
//
// Keybindings are user-level only by design: rebinding is personal
// muscle memory that shouldn't be forced on teammates via a checked-in
// project file.
func UserKeybindings() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "keybindings.toml"), nil
}

// UserHooksToml returns the user-level shell hooks file
// (~/.seek/hooks.toml). May not exist — having no user hooks
// configured is a normal state; callers treat ENOENT as "no
// user hooks". See PRD docs/prd/archive/feature-shell-hooks.md §3.1.
func UserHooksToml() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "hooks.toml"), nil
}

// ProjectHooksToml returns the project-level shell hooks file
// (<project>/.seek/hooks.toml) for the given absolute project path.
// Unlike Project*-under-Home helpers above, project hooks live INSIDE
// the project directory so they can be committed to git and shared by
// the team. May not exist; callers treat ENOENT as "no project
// hooks". The trust-on-first-visit flow in internal/hooksconfig is
// what protects users against malicious project hooks.
func ProjectHooksToml(absProjectPath string) string {
	return filepath.Join(absProjectPath, ".seek", "hooks.toml")
}

// TrustedProjectsJSON returns the path to the trust registry
// (~/.seek/trusted-projects.json) that records which project-level
// hooks.toml files the user has approved (keyed by abs path, value
// = sha256 of the file at approval time). See PRD §3.5.
func TrustedProjectsJSON() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "trusted-projects.json"), nil
}

// HooksAuditLog returns the path to the append-only hooks audit
// JSONL (~/.seek/hooks-audit.jsonl). One line per hook execution.
// See PRD §3.6 for the entry shape.
func HooksAuditLog() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "hooks-audit.jsonl"), nil
}

// UITraceLog returns the path to the append-only user-interaction
// trace JSONL (~/.seek/ui-trace.jsonl). One line per interaction fact
// in the TUI: a boundary injection, a queued message, a steer, an
// Esc, a compact, a goal verdict. See internal/uitrace for why this
// data cannot be folded from the transcript and why the file is
// global rather than per-session.
//
// Local-only by design: seek never uploads it. The file exists so a
// tuning pass can answer "how often does the user intervene, and by
// which mechanism?" with jq, offline.
func UITraceLog() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "ui-trace.jsonl"), nil
}
