// Package checkpoint is the safety net for model-driven changes: a git
// stash-commit per turn and per-file blobs for /undo and /redo. Best-effort,
// never blocks the caller, and never touches the prompt bytes.
package checkpoint

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/whyiyhw/seek/internal/paths"
)

// Sink receives non-fatal checkpoint warnings; nil is allowed. Warn is called
// from arbitrary goroutines and must not block.
type Sink interface {
	Warn(msg string)
}

// nopSink is the fallback when caller leaves Sink nil. Centralised
// so every Manager method can use the same shape regardless of
// whether a real Sink was configured.
type nopSink struct{}

func (nopSink) Warn(string) {}

// CheckpointEvent is fired after every successful checkpoint write; Kind is
// "git" (Turn set) or "file" (Path set).
type CheckpointEvent struct {
	Kind  string
	Turn  int
	Path  string
	Seq   int64
	Label string
}

// EventSink is an optional sibling of Sink that receives checkpoint events.
type EventSink interface {
	OnCheckpoint(ev CheckpointEvent)
}

// Manager is the per-session façade over both checkpoint layers; the mutex
// serialises turn-index and file-checkpoint state.
type Manager struct {
	mu sync.Mutex

	sessionID  string
	projectAbs string
	cwd        string

	gitChecked   bool
	gitAvailable bool
	// gitHintLogged ensures the "git checkpoint disabled" hint goes
	// to Sink.Warn exactly once per session (PRD §3.1).
	gitHintLogged bool

	// turnIdx is used in the git ref name; bumped only when a checkpoint is
	// actually written.
	turnIdx int
	// turnArmed flips false after the first MaybeCreateGit in a turn
	// succeeds; reset to true on every PreTurn observation. Encodes
	// "only one git checkpoint per turn".
	turnArmed bool

	// fileState holds the per-path file-checkpoint undo/redo stacks
	// and the redo-truncation flag. Lazily loaded from index.jsonl
	// on first access.
	fileLoaded bool
	fileState  fileIndex

	// keepOnExit suppresses the SessionEnd cleanup pass. Set when
	// the user launched with --keep-checkpoints.
	keepOnExit bool

	// sinkPlain handles plain Warn; sinkEvent is optionally set when
	// Sink also implements EventSink so the manager can fire status-
	// bar events. Both default to no-op.
	sinkPlain Sink
	sinkEvent EventSink

	// runGit is the override hook tests use to short-circuit the
	// real `git` binary. Production code leaves it nil → runGitReal.
	runGit gitRunner
}

// Config is the constructor surface for NewManager.
type Config struct {
	SessionID  string
	ProjectAbs string
	// CWD is the working directory git operations run in. Usually
	// equal to ProjectAbs but kept separate so future "subproject
	// checkpoint" support can scope to a different tree.
	CWD string
	// Sink receives non-fatal warning messages. May be nil.
	Sink Sink
	// KeepOnExit suppresses the SessionEnd cleanup pass when true.
	// Wire to the --keep-checkpoints CLI flag.
	KeepOnExit bool
}

// New constructs a Manager and never fails: bad config yields a disabled one.
// A nil *Manager is valid and does nothing.
func New(cfg Config) *Manager {
	m := &Manager{
		sessionID:  cfg.SessionID,
		projectAbs: cfg.ProjectAbs,
		cwd:        cfg.CWD,
		keepOnExit: cfg.KeepOnExit,
		turnArmed:  true,
	}
	if cfg.Sink == nil {
		m.sinkPlain = nopSink{}
	} else {
		m.sinkPlain = cfg.Sink
		if es, ok := cfg.Sink.(EventSink); ok {
			m.sinkEvent = es
		}
	}
	return m
}

// SessionID returns the session id this manager is scoped to. Useful
// for tests and for the CLI when assembling user-facing paths.
func (m *Manager) SessionID() string {
	if m == nil {
		return ""
	}
	return m.sessionID
}

// ProjectAbs returns the project absolute path.
func (m *Manager) ProjectAbs() string {
	if m == nil {
		return ""
	}
	return m.projectAbs
}

// CheckpointDir resolves the on-disk root for this session's
// checkpoints — <seek_home>/projects/<id>/sessions/<sid>/. Lazy:
// callers can MkdirAll on first write.
func (m *Manager) CheckpointDir() (string, error) {
	if m == nil || m.sessionID == "" || m.projectAbs == "" {
		return "", fmt.Errorf("checkpoint: manager not configured")
	}
	return paths.SessionCheckpointDir(m.projectAbs, m.sessionID)
}

// CheckpointSubDir returns <session-dir>/checkpoints/ (the file
// CAS root). Created on demand by callers.
func (m *Manager) CheckpointSubDir() (string, error) {
	root, err := m.CheckpointDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "checkpoints"), nil
}

// gitIndexPath is the per-session git checkpoint index file path:
// <session-dir>/checkpoints.jsonl. Append-only.
func (m *Manager) gitIndexPath() (string, error) {
	root, err := m.CheckpointDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "checkpoints.jsonl"), nil
}

// fileIndexPath returns <session-dir>/checkpoints/index.jsonl —
// the file checkpoint append-only event log.
func (m *Manager) fileIndexPath() (string, error) {
	sub, err := m.CheckpointSubDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(sub, "index.jsonl"), nil
}

// blobsDir returns <session-dir>/checkpoints/blobs/sha256/ — the
// content-addressed blob root used by file checkpoints.
func (m *Manager) blobsDir() (string, error) {
	sub, err := m.CheckpointSubDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(sub, "blobs", "sha256"), nil
}

// OnPreTurn re-arms the per-turn git checkpoint.
func (m *Manager) OnPreTurn(_ context.Context, _ any) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.turnArmed = true
	m.mu.Unlock()
}

// OnSessionEnd removes the file checkpoint blobs unless --keep-checkpoints;
// git checkpoint refs are left alone.
func (m *Manager) OnSessionEnd(_ context.Context, _ any) {
	if m == nil || m.keepOnExit {
		return
	}
	sub, err := m.CheckpointSubDir()
	if err != nil {
		return
	}
	if err := os.RemoveAll(sub); err != nil && !os.IsNotExist(err) {
		m.sinkPlain.Warn(fmt.Sprintf("checkpoint cleanup: %v", err))
	}
}

// Warn proxies through to the configured Sink. Exported so the
// CLI / TUI helpers can route their own messages through the same
// channel for uniform formatting.
func (m *Manager) Warn(msg string) {
	if m == nil {
		return
	}
	m.sinkPlain.Warn(msg)
}

// emit fires a CheckpointEvent into the optional EventSink. Always
// safe to call (nil-tolerant).
func (m *Manager) emit(ev CheckpointEvent) {
	if m == nil || m.sinkEvent == nil {
		return
	}
	m.sinkEvent.OnCheckpoint(ev)
}
