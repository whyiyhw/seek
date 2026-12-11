package memory

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/whyiyhw/seek/internal/atomicfile"
	"github.com/whyiyhw/seek/internal/paths"
)

// Project is the M-layer handle for a single project.
// Safe for concurrent reads; write methods must be externally serialised
// (the agent loop provides this — see note on concurrent access below).
//
// The embedded sync.RWMutex guards entries and order against the async
// memory_observe goroutine (ObserveEnqueue) racing with OnPrePrompt or
// OnSessionStart (RunGC). Read paths (Index, Get, Entries) take RLock;
// write paths (Add, Remove, TouchRecall, TouchInjections, RunGC) take
// Lock.
type Project struct {
	mu sync.RWMutex

	ID       string
	Dir      string
	AbsPath  string
	Manifest Manifest

	entries map[string]Entry
	order   []string // insertion order for deterministic iteration

	// readOnly marks a handle produced by LoadReadOnly (or
	// loadProjectReadOnly). Every mutating method refuses and every
	// bookkeeping write (recall touch, injection touch, GC) becomes a
	// no-op, so `seek --memory=ro` can inject L+M into the prompt
	// without a single byte landing on disk (judge-engine PRD §2.2
	// 缺口②, card c_4rp2py). Default false — LoadOrCreate keeps the
	// historical read-write handle.
	readOnly bool
}

// ErrReadOnly is returned by a mutating method on a Project opened by
// LoadReadOnly. Callers that only want the fail-fast path can check
// ReadOnly() first; the guard here is the backstop for a wiring slip.
var ErrReadOnly = errors.New("memory: project opened read-only")

// ReadOnly reports whether this handle was opened without write
// permission. memory_recall uses it to skip the recall-count touch
// instead of printing a spurious "failed to update" warning.
func (p *Project) ReadOnly() bool { return p.readOnly }

// LoadOrCreate returns the Project for cwd. Resolution order matches
// PRD §4:
//
//  1. If <abs(cwd)>/.seek/project-id exists, read its hash — this is
//     how a moved project recovers its M.
//  2. Otherwise compute sha256(abs(cwd))[:16].
//
// Side effects: creates ~/.seek/projects/<id>/ on first visit, writes
// (or updates) manifest.json with LastSeen = now, and best-effort drops
// <cwd>/.seek/project-id so the project can be found again after a
// directory move. A read-only filesystem at cwd is tolerated — the
// pointer is recovery, not correctness.
func LoadOrCreate(cwd string) (*Project, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return nil, fmt.Errorf("memory: abs(%q): %w", cwd, err)
	}

	id, err := resolveProjectID(abs)
	if err != nil {
		return nil, err
	}

	projectsRoot, err := paths.Projects()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(projectsRoot, id)

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("memory: mkdir %q: %w", dir, err)
	}

	p := &Project{
		ID:      id,
		Dir:     dir,
		AbsPath: abs,
		entries: map[string]Entry{},
	}

	if err := p.loadManifestRecover(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	now := time.Now().UTC()
	if p.Manifest.SchemaVersion == 0 {
		p.Manifest = Manifest{
			SchemaVersion: SchemaVersion,
			ProjectID:     id,
			AbsPath:       abs,
			FirstSeen:     now,
			LastSeen:      now,
		}
	} else {
		p.Manifest.LastSeen = now
		if p.Manifest.AbsPath != abs {
			// Project moved — update so future hash-based probes (when
			// the pointer file is missing too) still resolve here.
			p.Manifest.AbsPath = abs
		}
	}

	raw, dropped, err := p.loadEntries()
	if err != nil {
		return nil, err
	}
	if dropped > 0 {
		// The next mutation rewrites memory.jsonl from the parsed
		// entries, which would silently erase the unparseable lines —
		// keep the original bytes first.
		if kept, qerr := quarantine(filepath.Join(dir, "memory.jsonl"), raw); qerr != nil {
			Warnf("memory: memory.jsonl has %d unparseable line(s) and the backup copy failed: %v", dropped, qerr)
		} else {
			Warnf("memory: memory.jsonl has %d unparseable line(s), skipped; original kept at %s", dropped, kept)
		}
	}

	if err := p.writeManifest(); err != nil {
		return nil, err
	}
	// Pointer is best-effort: a read-only project tree (CI checkout,
	// example dir under a system path) shouldn't fail the session.
	_ = writeProjectPointer(abs, id)

	return p, nil
}

// LoadReadOnly returns the Project for cwd WITHOUT creating or modifying
// anything on disk. It finds the project by resolving the project ID from
// the absolute path of cwd, then checks whether the project directory
// exists under ~/.seek/projects/<id>/. If it doesn't exist (first visit,
// never had memory), returns (nil, nil) — this is NOT an error.
//
// Use this for read-only commands (list, show, search) where accidentally
// creating an empty project directory would be a side effect.
func LoadReadOnly(cwd string) (*Project, error) {
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return nil, fmt.Errorf("memory: abs(%q): %w", cwd, err)
	}

	id, err := resolveProjectID(abs)
	if err != nil {
		return nil, err
	}

	projectsRoot, err := paths.Projects()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(projectsRoot, id)

	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil // no project yet — not an error
		}
		return nil, fmt.Errorf("memory: stat %q: %w", dir, err)
	}

	return loadProjectReadOnly(dir)
}

// OpenReadOnly is the session-lane read-only handle: it loads the
// project exactly like LoadReadOnly (no directory creation, no
// manifest bump, no pointer write) AND marks the handle so every
// mutating method refuses. This is what `--memory=ro` opens — the
// prompt gets L+M, the model gets memory_recall, and nothing on disk
// changes (judge-engine PRD §2.2 缺口②, card c_4rp2py).
//
// Distinct from LoadReadOnly on purpose: the `seek memory` CLI uses
// LoadReadOnly for its read verbs and then writes through the same
// handle for `archive`, so that constructor must stay mutable.
func OpenReadOnly(cwd string) (*Project, error) {
	p, err := LoadReadOnly(cwd)
	if err != nil || p == nil {
		return p, err
	}
	p.readOnly = true
	return p, nil
}

// resolveProjectID picks the project's ID following PRD §4 priority.
func resolveProjectID(abs string) (string, error) {
	pointer := filepath.Join(abs, ".seek", "project-id")
	if data, err := os.ReadFile(pointer); err == nil {
		id := strings.TrimSpace(string(data))
		if isValidProjectID(id) {
			return id, nil
		}
	}
	return projectID(abs), nil
}

func writeProjectPointer(abs, id string) error {
	dir := filepath.Join(abs, ".seek")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "project-id"), []byte(id+"\n"), 0o644)
}

func (p *Project) loadManifest() error {
	data, err := atomicfile.ReadFile(filepath.Join(p.Dir, "manifest.json"))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &p.Manifest)
}

// Warnf reports a recovered corrupt-state condition. stderr by
// default (stdout is the JSON-RPC channel under `seek acp`); tests
// swap it to capture.
var Warnf = func(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
}

// loadManifestRecover is LoadOrCreate's manifest read. An unparseable
// manifest.json (seen in the wild: a concurrent fixed-.tmp write left
// an extra trailing "}") must neither fail the load — that silently
// disables memory for the project on every start — nor be discarded:
// the bytes are kept beside it (quarantine), the leading JSON object is
// salvaged when it decodes, and LoadOrCreate rewrites a clean manifest.
func (p *Project) loadManifestRecover() error {
	path := filepath.Join(p.Dir, "manifest.json")
	data, err := atomicfile.ReadFile(path)
	if err != nil {
		return err
	}
	perr := json.Unmarshal(data, &p.Manifest)
	if perr == nil {
		return nil
	}
	p.Manifest = Manifest{}
	outcome := "recreated"
	var salvaged Manifest
	if json.NewDecoder(bytes.NewReader(data)).Decode(&salvaged) == nil && salvaged.SchemaVersion > 0 {
		p.Manifest = salvaged
		outcome = "salvaged its leading JSON object"
	}
	kept, qerr := quarantine(path, data)
	if qerr != nil {
		// Without a backup, overwriting would destroy the only copy.
		return fmt.Errorf("memory: manifest.json unparseable (%v) and backup failed: %w", perr, qerr)
	}
	Warnf("memory: manifest.json unparseable (%v); original kept at %s, %s", perr, kept, outcome)
	return nil
}

// quarantine copies data beside path as <path>.corrupt-<sha256[:12]>
// and returns that path. Content-addressed on purpose: every process
// that hits the same corrupt file (153 `seek acp` starts in one dir)
// writes the same name with identical bytes, so repeated starts keep
// one copy rather than one per start, and two racing processes never
// overwrite a different original.
func quarantine(path string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	dst := path + ".corrupt-" + hex.EncodeToString(sum[:6])
	if _, err := os.Stat(dst); err == nil {
		return dst, nil
	}
	if err := atomicWrite(dst, data); err != nil {
		return "", err
	}
	return dst, nil
}

func (p *Project) writeManifest() error {
	data, err := json.MarshalIndent(&p.Manifest, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWrite(filepath.Join(p.Dir, "manifest.json"), data)
}

// loadEntries reads memory.jsonl line-by-line with bufio.Scanner so a
// single corrupt line doesn't poison the rest of the file. Empty lines
// are skipped; unparseable lines and entries with no Name are dropped
// and counted — the caller decides whether to keep a copy (raw is the
// file's bytes as read).
//
// We deliberately avoid json.Decoder here: Decoder's internal state
// across line boundaries makes single-line recovery ambiguous, and the
// pitfall log already warns about it.
func (p *Project) loadEntries() (raw []byte, dropped int, err error) {
	raw, err = atomicfile.ReadFile(filepath.Join(p.Dir, "memory.jsonl"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, nil
		}
		return nil, 0, err
	}

	scanner := bufio.NewScanner(bytes.NewReader(raw))
	// Raise the per-line buffer from the 64KB default — a Content field
	// can legitimately hold multi-paragraph rationale, well past 64KB.
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil || e.Name == "" {
			dropped++ // corrupt line — drop, keep going
			continue
		}
		if _, dup := p.entries[e.Name]; !dup {
			p.order = append(p.order, e.Name)
		}
		p.entries[e.Name] = e
	}
	return raw, dropped, scanner.Err()
}

// writeEntries serialises in insertion order using json.Encoder (which
// per the JSONL pitfall already appends \n per record), then atomic-
// renames over memory.jsonl.
func (p *Project) writeEntries() error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, name := range p.order {
		e := p.entries[name]
		if err := enc.Encode(&e); err != nil {
			return err
		}
	}
	return atomicWrite(filepath.Join(p.Dir, "memory.jsonl"), buf.Bytes())
}

// Save persists manifest + memory.jsonl. Add / Remove / TouchRecall /
// Archive / Amend all write on each mutation; Save exists for callers
// that batched changes externally (e.g. a future migration tool).
func (p *Project) Save() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readOnly {
		return ErrReadOnly
	}
	if err := p.writeManifest(); err != nil {
		return err
	}
	return p.writeEntries()
}

// Add inserts (or replaces) an entry by Name. SchemaVersion is forced
// to current; CreatedAt and LastRecalledAt are set if zero; UpdatedAt
// is always bumped to now. The on-disk file is rewritten before Add
// returns — callers don't need to remember to Save.
func (p *Project) Add(e Entry) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readOnly {
		return ErrReadOnly
	}
	if e.Name == "" {
		return errors.New("memory: Entry.Name is required")
	}
	now := time.Now().UTC()
	e.SchemaVersion = SchemaVersion
	if e.CreatedAt.IsZero() {
		e.CreatedAt = now
	}
	e.UpdatedAt = now
	if e.LastRecalledAt.IsZero() {
		e.LastRecalledAt = e.CreatedAt
	}
	if existing, ok := p.entries[e.Name]; ok {
		// M5.11: if the model re-observes an auto_sourced entry,
		// carry forward and increment observe_count. This is the
		// cross-session confidence accumulation path.
		if existing.AutoSourced && e.AutoSourced {
			e.ObserveCount = existing.ObserveCount + 1
		}
		// M5.11: auto-promotion — observe_count ≥ threshold.
		if e.AutoSourced && e.ObserveCount >= autoPromoteObservations {
			e.AutoSourced = false
		}
	}
	if _, exists := p.entries[e.Name]; !exists {
		p.order = append(p.order, e.Name)
	}
	// Defensive copy of Tags: the caller's slice shares backing array
	// with ours if we store it as-is.
	if len(e.Tags) > 0 {
		tags := make([]string, len(e.Tags))
		copy(tags, e.Tags)
		e.Tags = tags
	}
	p.entries[e.Name] = e
	return p.writeEntries()
}

// Get returns the entry by name. Stale entries are still returned —
// stale only affects index injection (PRD §6), not direct memory_recall.
func (p *Project) Get(name string) (Entry, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	e, ok := p.entries[name]
	return e, ok
}

// Remove deletes an entry by name. Idempotent — removing an absent
// entry is not an error. Returns the deleted entry's existence so
// callers can distinguish "removed something" from "no-op".
func (p *Project) Remove(name string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readOnly {
		return false, ErrReadOnly
	}
	if _, ok := p.entries[name]; !ok {
		return false, nil
	}
	delete(p.entries, name)
	for i, n := range p.order {
		if n == name {
			p.order = append(p.order[:i], p.order[i+1:]...)
			break
		}
	}
	return true, p.writeEntries()
}

// Archive moves an entry from the active set to archived.jsonl and
// removes it from the in-memory map. The reason is recorded alongside
// the entry in the archive. Returns ErrNotFound when name doesn't exist.
func (p *Project) Archive(name, reason string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readOnly {
		return ErrReadOnly
	}

	e, ok := p.entries[name]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}

	if err := p.appendArchive(e); err != nil {
		return fmt.Errorf("archive append: %w", err)
	}

	delete(p.entries, name)
	for i, n := range p.order {
		if n == name {
			p.order = append(p.order[:i], p.order[i+1:]...)
			break
		}
	}
	return p.writeEntries()
}

// Amend appends new content to an existing entry's rationale. The
// appended text is separated with a horizontal rule and timestamp.
// UpdatedAt and LastRecalledAt are bumped to now. Returns ErrNotFound
// when name doesn't exist.
func (p *Project) Amend(name, appendContent string, now time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readOnly {
		return ErrReadOnly
	}

	e, ok := p.entries[name]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}

	var sb strings.Builder
	sb.WriteString(e.Content)
	sb.WriteString("\n\n---\n")
	sb.WriteString(now.Format(time.RFC3339))
	sb.WriteString("\n\n")
	sb.WriteString(appendContent)
	e.Content = sb.String()
	e.UpdatedAt = now
	e.LastRecalledAt = now
	p.entries[name] = e
	return p.writeEntries()
}

// TouchRecall increments recall_count and updates last_recalled_at,
// then persists. Returns ErrNotFound for missing names so callers can
// distinguish a typo from a successful no-op (Add/Remove are idempotent
// because there's a single sensible behaviour; TouchRecall isn't).
func (p *Project) TouchRecall(name string, t time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Read-only handle: recall metadata is bookkeeping, and the
	// read-only lane exists precisely so no byte of it lands. Silent
	// no-op — the caller still gets the entry body.
	if p.readOnly {
		return nil
	}
	e, ok := p.entries[name]
	if !ok {
		return fmt.Errorf("%w: %s", ErrNotFound, name)
	}
	e.RecallCount++
	e.LastRecalledAt = t.UTC()
	// M5.11: recall-driven auto-promotion. If the model has recalled
	// this auto_sourced entry ≥3 times, it's actively depending on
	// it — a stronger signal than user confirmation.
	if e.AutoSourced && e.RecallCount >= autoPromoteRecalls {
		e.AutoSourced = false
	}
	p.entries[name] = e
	return p.writeEntries()
}

// TouchInjections refreshes last_injected_at for the named entries in
// one lock + one write (active-memory first slice: the M-index snapshot
// injection counts as effective use, so continuously-injected entries
// don't decay to stale — docs/prd/archive/feature-active-memory.md §1.1).
//
// Missing names are silently skipped rather than erroring: the caller
// passes the name set it computed moments ago from Entries(), and a
// concurrent Remove can only shrink that set — failing the whole batch
// over a lost race would drop the freshness signal for every other
// entry. This differs from TouchRecall's ErrNotFound contract because
// TouchRecall serves a model-issued explicit call (a typo is signal
// there), while TouchInjections is an internal system bookkeeping pass.
//
// A no-op batch (no names resolved) does NOT rewrite memory.jsonl —
// same disk-I/O-proportional-to-change discipline as RunGC.
func (p *Project) TouchInjections(names []string, t time.Time) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.readOnly {
		return nil
	}
	touched := false
	for _, name := range names {
		e, ok := p.entries[name]
		if !ok {
			continue
		}
		e.LastInjectedAt = t.UTC()
		p.entries[name] = e
		touched = true
	}
	if !touched {
		return nil
	}
	return p.writeEntries()
}

// Index returns the active (non-stale) entries sorted by Name. The sort
// is what makes PrePromptHook injection byte-stable across runs — PRD
// §5 acceptance #7 (SHA-256 round-trip equality) depends on this.
func (p *Project) Index() []IndexEntry {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]IndexEntry, 0, len(p.entries))
	for name, e := range p.entries {
		if e.Stale {
			continue
		}
		out = append(out, IndexEntry{Name: name, Tagline: e.Tagline})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Entries returns all entries (stale included) in insertion order.
// Each entry's Tags slice is defensively copied so callers cannot
// mutate the project's internal state via slice aliasing.
// Used by /distill and GC; callers that want the injection-ready list
// should call Index() instead.
func (p *Project) Entries() []Entry {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]Entry, 0, len(p.entries))
	for _, name := range p.order {
		e := p.entries[name]
		if len(e.Tags) > 0 {
			tags := make([]string, len(e.Tags))
			copy(tags, e.Tags)
			e.Tags = tags
		}
		out = append(out, e)
	}
	return out
}

// ListProjects walks ~/.seek/projects/ and returns a read-only handle
// for every subdirectory that contains a valid manifest.json. Unlike
// LoadOrCreate this has NO side effects — no manifest LastSeen bump,
// no .seek/project-id pointer write — so it's safe for `seek -dream`
// to scan without disturbing the M-layer state.
//
// Subdirs without a parseable manifest are silently skipped (could be
// half-written, foreign tool, or an in-progress migration). The
// returned slice is sorted by ProjectID for deterministic iteration.
func ListProjects() ([]*Project, error) {
	root, err := paths.Projects()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("memory: read projects: %w", err)
	}
	var out []*Project
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		id := e.Name()
		if !isValidProjectID(id) {
			continue
		}
		p, err := loadProjectReadOnly(filepath.Join(root, id))
		if err != nil {
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// archiveFileName is the file holding entries that have been deeply
// stale long enough to retire from the active set (PRD §6). The active
// set lives in memory.jsonl; archived.jsonl is grep-only by design —
// no tool path reads it back into Project.
const archiveFileName = "archived.jsonl"

// appendArchive writes one Entry to <Dir>/archived.jsonl as a new
// JSONL record. Append-mode rather than the full atomic-rewrite path
// used by memory.jsonl: archived entries are write-once, and the
// failure modes are different — partial write here means a duplicate
// archive line on the next GC, which is harmless (archived.jsonl is
// not authoritative for anything; memory.jsonl is the source of truth
// for what's "active").
func (p *Project) appendArchive(e Entry) error {
	if err := os.MkdirAll(p.Dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(p.Dir, archiveFileName)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	return enc.Encode(&e)
}

// LoadArchived reads <Dir>/archived.jsonl for inspection / debugging.
// Returns nil when the file doesn't exist (no entries have ever been
// archived in this project). Per PRD §6 the active surface NEVER
// reaches archived entries — this exposes the data for grep-like
// tooling only; production code paths (Index, Get, Entries) keep
// ignoring them.
func (p *Project) LoadArchived() ([]Entry, error) {
	f, err := os.Open(filepath.Join(p.Dir, archiveFileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	var out []Entry
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var e Entry
		if err := json.Unmarshal(line, &e); err != nil {
			continue // tolerant: same recovery semantics as loadEntries
		}
		out = append(out, e)
	}
	return out, scanner.Err()
}

// loadProjectReadOnly reads a project's manifest + entries from disk
// without creating or modifying anything. Used by ListProjects.
// Returns os.ErrNotExist when the manifest is missing — callers
// (currently just ListProjects) skip those. An unparseable manifest is
// salvaged in memory only (read-only means no quarantine write); the
// next LoadOrCreate keeps a copy and rewrites it.
func loadProjectReadOnly(dir string) (*Project, error) {
	p := &Project{Dir: dir, entries: map[string]Entry{}}
	if err := p.loadManifest(); err != nil {
		var syn *json.SyntaxError
		var typ *json.UnmarshalTypeError
		if !errors.As(err, &syn) && !errors.As(err, &typ) {
			return nil, err
		}
		data, _ := atomicfile.ReadFile(filepath.Join(dir, "manifest.json"))
		p.Manifest = Manifest{}
		if json.NewDecoder(bytes.NewReader(data)).Decode(&p.Manifest) != nil || p.Manifest.SchemaVersion == 0 {
			p.Manifest = Manifest{SchemaVersion: SchemaVersion, ProjectID: filepath.Base(dir)}
		}
		Warnf("memory: %s/manifest.json unparseable (%v); read without repairing", dir, err)
	}
	p.ID = p.Manifest.ProjectID
	p.AbsPath = p.Manifest.AbsPath
	if _, _, err := p.loadEntries(); err != nil {
		return nil, err
	}
	return p, nil
}
