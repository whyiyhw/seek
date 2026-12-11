package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// captureWarn swaps Warnf for the test. Not parallel-safe — callers
// must not use t.Parallel.
func captureWarn(t *testing.T) func() string {
	t.Helper()
	var mu sync.Mutex
	var b strings.Builder
	prev := Warnf
	Warnf = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(&b, format+"\n", args...)
	}
	t.Cleanup(func() { Warnf = prev })
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return b.String()
	}
}

func corruptCopies(t *testing.T, dir, name string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, name+".corrupt-*"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The shape observed in the wild: a valid manifest followed by an extra
// "}" (json: invalid character '}' after top-level value).
func TestLoadOrCreate_CorruptManifest_TrailingBrace_SalvagedAndKept(t *testing.T) {
	cwd, _ := withMemoryEnv(t)
	warns := captureWarn(t)

	p, err := LoadOrCreate(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Add(Entry{Name: "keep-me", Tagline: "survives"}); err != nil {
		t.Fatal(err)
	}
	firstSeen := p.Manifest.FirstSeen
	mpath := filepath.Join(p.Dir, "manifest.json")
	orig, _ := os.ReadFile(mpath)
	bad := append(append([]byte{}, orig...), []byte("}\n")...)
	if err := os.WriteFile(mpath, bad, 0o644); err != nil {
		t.Fatal(err)
	}

	p2, err := LoadOrCreate(cwd)
	if err != nil {
		t.Fatalf("corrupt manifest must not fail the load: %v", err)
	}
	if !p2.Manifest.FirstSeen.Equal(firstSeen) {
		t.Errorf("FirstSeen not salvaged: got %v want %v", p2.Manifest.FirstSeen, firstSeen)
	}
	if _, ok := p2.Get("keep-me"); !ok {
		t.Error("entries lost after manifest recovery")
	}
	// Rewritten clean.
	var m Manifest
	raw, _ := os.ReadFile(mpath)
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("manifest still corrupt after recovery: %v", err)
	}
	// Original bytes kept beside it.
	kept := corruptCopies(t, p.Dir, "manifest.json")
	if len(kept) != 1 {
		t.Fatalf("want 1 quarantined copy, got %v", kept)
	}
	if got, _ := os.ReadFile(kept[0]); string(got) != string(bad) {
		t.Error("quarantined copy differs from the corrupt original")
	}
	if w := warns(); !strings.Contains(w, "manifest.json unparseable") || !strings.Contains(w, "salvaged") {
		t.Errorf("missing stderr note, got %q", w)
	}
}

func TestLoadOrCreate_CorruptManifest_Garbage_Recreated(t *testing.T) {
	cwd, _ := withMemoryEnv(t)
	warns := captureWarn(t)
	p, err := LoadOrCreate(cwd)
	if err != nil {
		t.Fatal(err)
	}
	mpath := filepath.Join(p.Dir, "manifest.json")
	if err := os.WriteFile(mpath, []byte("\x00\x00not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	p2, err := LoadOrCreate(cwd)
	if err != nil {
		t.Fatalf("garbage manifest must not fail the load: %v", err)
	}
	if p2.Manifest.ProjectID != p.ID || p2.Manifest.SchemaVersion != SchemaVersion {
		t.Errorf("manifest not recreated: %+v", p2.Manifest)
	}
	if len(corruptCopies(t, p.Dir, "manifest.json")) != 1 {
		t.Error("garbage original not kept")
	}
	if !strings.Contains(warns(), "recreated") {
		t.Errorf("want 'recreated' note, got %q", warns())
	}
}

// Many processes start against the same corrupt file: one copy, not one
// per start — and racing loaders never fail or clobber a different copy.
func TestLoadOrCreate_CorruptManifest_ConcurrentLoadersOneCopy(t *testing.T) {
	cwd, _ := withMemoryEnv(t)
	captureWarn(t)
	p, err := LoadOrCreate(cwd)
	if err != nil {
		t.Fatal(err)
	}
	mpath := filepath.Join(p.Dir, "manifest.json")
	orig, _ := os.ReadFile(mpath)
	if err := os.WriteFile(mpath, append(orig, '}'), 0o644); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := LoadOrCreate(cwd); err != nil {
				t.Errorf("concurrent load: %v", err)
			}
		}()
	}
	wg.Wait()
	var m Manifest
	raw, _ := os.ReadFile(mpath)
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("manifest corrupt after concurrent recovery: %v", err)
	}
	if got := corruptCopies(t, p.Dir, "manifest.json"); len(got) != 1 {
		t.Errorf("want exactly 1 quarantined copy, got %v", got)
	}
}

func TestLoadReadOnly_CorruptManifest_NoWrite(t *testing.T) {
	cwd, _ := withMemoryEnv(t)
	warns := captureWarn(t)
	p, err := LoadOrCreate(cwd)
	if err != nil {
		t.Fatal(err)
	}
	mpath := filepath.Join(p.Dir, "manifest.json")
	orig, _ := os.ReadFile(mpath)
	bad := append(orig, '}')
	if err := os.WriteFile(mpath, bad, 0o644); err != nil {
		t.Fatal(err)
	}
	ro, err := OpenReadOnly(cwd)
	if err != nil || ro == nil {
		t.Fatalf("read-only open on corrupt manifest: p=%v err=%v", ro, err)
	}
	if ro.Manifest.ProjectID != p.ID {
		t.Errorf("salvage lost ProjectID: %+v", ro.Manifest)
	}
	if got, _ := os.ReadFile(mpath); string(got) != string(bad) {
		t.Error("read-only open modified manifest.json")
	}
	if len(corruptCopies(t, p.Dir, "manifest.json")) != 0 {
		t.Error("read-only open wrote a quarantine copy")
	}
	if !strings.Contains(warns(), "read without repairing") {
		t.Errorf("missing note, got %q", warns())
	}
}

// Unparseable memory.jsonl lines used to vanish silently at the next
// mutation's rewrite; now the original bytes are kept first.
func TestLoadOrCreate_CorruptJSONL_KeptBeforeRewrite(t *testing.T) {
	cwd, _ := withMemoryEnv(t)
	warns := captureWarn(t)
	p, err := LoadOrCreate(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Add(Entry{Name: "good", Tagline: "ok"}); err != nil {
		t.Fatal(err)
	}
	jpath := filepath.Join(p.Dir, "memory.jsonl")
	orig, _ := os.ReadFile(jpath)
	bad := append(append([]byte{}, orig...), []byte(`{"name":"half-writ`+"\n")...)
	if err := os.WriteFile(jpath, bad, 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ { // repeated starts → still one copy
		p2, err := LoadOrCreate(cwd)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := p2.Get("good"); !ok {
			t.Fatal("good entry lost")
		}
	}
	kept := corruptCopies(t, p.Dir, "memory.jsonl")
	if len(kept) != 1 {
		t.Fatalf("want 1 kept copy, got %v", kept)
	}
	if got, _ := os.ReadFile(kept[0]); string(got) != string(bad) {
		t.Error("kept copy differs from original")
	}
	if !strings.Contains(warns(), "1 unparseable line") {
		t.Errorf("missing note, got %q", warns())
	}
}

// Concurrent Add from separate Project handles (one per `seek acp`
// process in one project) never corrupts memory.jsonl or the manifest;
// last writer wins on the entry set (documented, not locked).
func TestProject_ConcurrentHandlesNeverCorrupt(t *testing.T) {
	cwd, _ := withMemoryEnv(t)
	captureWarn(t)
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for n := 0; n < 10; n++ {
				p, err := LoadOrCreate(cwd)
				if err != nil {
					t.Errorf("load: %v", err)
					return
				}
				if err := p.Add(Entry{Name: fmt.Sprintf("w%d-n%d", w, n), Tagline: strings.Repeat("t", w*n)}); err != nil {
					t.Errorf("add: %v", err)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	p, err := LoadOrCreate(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if got := corruptCopies(t, p.Dir, "manifest.json"); len(got) != 0 {
		t.Errorf("manifest got corrupted under concurrency: %v", got)
	}
	if got := corruptCopies(t, p.Dir, "memory.jsonl"); len(got) != 0 {
		t.Errorf("memory.jsonl got corrupted under concurrency: %v", got)
	}
	if len(p.Entries()) == 0 {
		t.Error("no entries survived")
	}
}
