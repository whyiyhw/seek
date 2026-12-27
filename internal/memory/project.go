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

// Project is the M-layer handle for one project. Safe for concurrent reads;
// write methods must be externally serialised. The RWMutex guards entries and
// order against the async memory_observe goroutine.
type Project struct {
	mu sync.RWMutex

	ID       string
	Dir      string
	AbsPath  string
	Manifest Manifest

	entries map[string]Entry
	order   []string // insertion order for deterministic iteration

	// On a readOnly handle mutating methods refuse and bookkeeping writes are
	// no-ops, so `--memory=ro` never writes to disk.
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

// .seek/project-id, when present, wins over the path hash: that is how a moved
// project recovers its M. A read-only cwd is tolerated.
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

// Creates nothing; returns (nil, nil), not an error, when the project has no
// memory yet.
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

// Like LoadReadOnly but marks the handle immutable. Kept separate because
// `seek memory archive` writes through a LoadReadOnly handle.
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

// An unparseable manifest must neither fail the load (which silently disables
// memory) nor be discarded: it is quarantined, salvaged if possible, and
// rewritten.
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

// Content-addressed so repeated starts keep one copy and racing processes
// never overwrite a different original.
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

// Not json.Decoder: its state across line boundaries makes single-line
// recovery ambiguous. raw is the file's bytes so the caller can keep a copy
// when lines were dropped.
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

// Returns ErrNotFound for missing names, unlike the idempotent Add/Remove.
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

// Missing names are skipped, not errors: losing a race with Remove must not
// drop the freshness signal for the rest. A no-op batch does not rewrite the
// file.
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

// Tags are copied so callers cannot mutate internal state through slice
// aliasing.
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

// Has no side effects, so `seek -dream` can scan without disturbing state.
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

// archived.jsonl is never read back into the active set.
const archiveFileName = "archived.jsonl"

// Appended rather than atomically rewritten: a partial write only risks a
// duplicate line, and archived.jsonl is not authoritative.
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

// Read-only: a corrupt manifest is salvaged in memory only, with no quarantine
// write. A missing manifest returns os.ErrNotExist.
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
