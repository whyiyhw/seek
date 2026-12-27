// Package paths is seek's single source of truth for user-data directories.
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

// An error means no home directory: treat it as if the directory didn't exist.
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

func Cache() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "cache"), nil
}

func UserSkills() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "skills"), nil
}

// The leading `.` makes the skill loader skip it.
func UserSkillStats() (string, error) {
	dir, err := UserSkills()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ".stats.jsonl"), nil
}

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

// CONTRACT: absPath is hashed byte-for-byte, so callers must pass a canonical
// physical path (filepath.EvalSymlinks once); see docs/pitfalls.md "ProjectID
// hashes the path string, not the directory".
func ProjectID(absPath string) string {
	sum := sha256.Sum256([]byte(absPath))
	return hex.EncodeToString(sum[:])[:16]
}

func ProjectDir(absPath string) (string, error) {
	root, err := Projects()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, ProjectID(absPath)), nil
}

func ProjectPlans(absPath string) (string, error) {
	dir, err := ProjectDir(absPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "plans"), nil
}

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

// Not where session JSONL files live: those stay flat under ~/.seek/sessions/.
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

func SessionCheckpointDir(absPath, sid string) (string, error) {
	return ProjectSessionDir(absPath, sid)
}

func SubagentsIndex(absPath string) (string, error) {
	dir, err := ProjectDir(absPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "subagents.jsonl"), nil
}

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

// tick takes LOCK_NB (skip on conflict); Store mutations take LOCK_EX.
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

// Schedulers give a minimal env; format is KEY=VALUE, `#` comments, no shell
// expansion. The file may not exist.
func CronEnv() (string, error) {
	dir, err := CronDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "env"), nil
}

// tick consumes and deletes each .json file here.
func CronTriggers() (string, error) {
	dir, err := CronDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "triggers"), nil
}

// User-level, not per-project: `seek ps` is host-wide and a task id must
// resolve from any cwd.
func TasksDir() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "tasks"), nil
}

// The serve process is the only writer.
func ServeDir() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "serve"), nil
}

func AutopilotDir() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "autopilot"), nil
}

// May not exist; callers treat ENOENT as empty.
func AutopilotReports() (string, error) {
	dir, err := AutopilotDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "reports.jsonl"), nil
}

// User-level only by design; the file may not exist.
func UserKeybindings() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "keybindings.toml"), nil
}

func UserHooksToml() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "hooks.toml"), nil
}

// Lives inside the project so it can be committed; the trust flow in
// internal/hooksconfig guards against malicious ones.
func ProjectHooksToml(absProjectPath string) string {
	return filepath.Join(absProjectPath, ".seek", "hooks.toml")
}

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

// Local-only by design: seek never uploads it.
func UITraceLog() (string, error) {
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "ui-trace.jsonl"), nil
}
