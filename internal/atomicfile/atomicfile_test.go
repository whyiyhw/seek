package atomicfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// payload is a JSON document whose length varies with n, so two
// writers interleaving in a shared temp would leave trailing bytes
// (the "Extra data" corruption seen in a real manifest.json).
func payload(writer, n int) []byte {
	b, _ := json.Marshal(map[string]any{
		"writer": writer,
		"n":      n,
		"pad":    strings.Repeat("x", (writer*37+n*11)%4096),
	})
	return b
}

func assertParses(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("final file does not parse (%d bytes): %v", len(raw), err)
	}
}

// watch reads path in a loop until stop closes and reports how many
// snapshots failed to parse. Every published version must parse — a
// fixed shared temp fails this within milliseconds (shorter writer
// over longer leaves the longer one's tail behind). On Windows the
// tight read loop also contends with every rename — the retry path.
func watch(path string, stop <-chan struct{}) <-chan int {
	out := make(chan int, 1)
	go func() {
		bad := 0
		for {
			select {
			case <-stop:
				out <- bad
				return
			default:
			}
			raw, err := ReadFile(path) // the reader production uses
			if err != nil {
				continue
			}
			var v map[string]any
			if json.Unmarshal(raw, &v) != nil {
				bad++
			}
		}
	}()
	return out
}

func assertNoTemps(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), TempSuffix) {
			t.Errorf("temp left behind: %s", e.Name())
		}
	}
}

func TestWrite_RoundTripAndPerm(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.json")
	if err := Write(p, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Write(p, []byte(`{"a":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != `{"a":2}` {
		t.Fatalf("got %q", got)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o644 && os.PathSeparator == '/' {
		t.Errorf("perm = %v, want 0644", fi.Mode().Perm())
	}
	assertNoTemps(t, dir)
}

func TestWriteFunc_FillErrorLeavesTargetAndNoTemp(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.json")
	if err := Write(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	err := WriteFunc(p, 0o644, func(w io.Writer) error {
		_, _ = w.Write([]byte("half-writ"))
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if got, _ := os.ReadFile(p); string(got) != "old" {
		t.Fatalf("target changed on failed write: %q", got)
	}
	assertNoTemps(t, dir)
}

func TestWrite_MissingDirErrors(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nope", "a.json")
	if err := Write(p, []byte("x"), 0o644); err == nil {
		t.Fatal("want error for missing parent dir")
	}
}

func TestWrite_RenameFailureCleansTemp(t *testing.T) {
	dir := t.TempDir()
	// A non-empty directory at the target path makes rename fail.
	p := filepath.Join(dir, "target")
	if err := os.MkdirAll(filepath.Join(p, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Write(p, []byte("x"), 0o644); err == nil {
		t.Fatal("want rename error")
	}
	assertNoTemps(t, dir)
}

// Many goroutines hammering one path: every rename publishes one
// complete document, so the final file always parses.
func TestWrite_ConcurrentGoroutines(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "manifest.json")
	if err := Write(p, payload(99, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	bad := watch(p, stop)
	var wg sync.WaitGroup
	for w := 0; w < 16; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for n := 0; n < 40; n++ {
				if err := Write(p, payload(w, n), 0o644); err != nil {
					t.Errorf("writer %d: %v", w, err)
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(stop)
	if n := <-bad; n != 0 {
		t.Errorf("%d torn snapshots observed", n)
	}
	assertParses(t, p)
	assertNoTemps(t, dir)
}

// TestHelperWriter is the subprocess body for
// TestWrite_ConcurrentProcesses; it is a no-op in a normal run.
func TestHelperWriter(t *testing.T) {
	p := os.Getenv("ATOMICFILE_HELPER_PATH")
	if p == "" {
		t.Skip("subprocess helper")
	}
	w, _ := strconv.Atoi(os.Getenv("ATOMICFILE_HELPER_ID"))
	for n := 0; n < 60; n++ {
		if err := Write(p, payload(w, n), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

// Separate OS processes (the real failure: several `seek acp` in one
// project) writing the same file.
func TestWrite_ConcurrentProcesses(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "manifest.json")
	if err := Write(p, payload(99, 0), 0o644); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	bad := watch(p, stop)
	var wg sync.WaitGroup
	for w := 0; w < 6; w++ {
		cmd := exec.Command(exe, "-test.run=^TestHelperWriter$", "-test.count=1")
		cmd.Env = append(os.Environ(),
			"ATOMICFILE_HELPER_PATH="+p,
			"ATOMICFILE_HELPER_ID="+strconv.Itoa(w))
		wg.Add(1)
		go func() {
			defer wg.Done()
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("helper: %v\n%s", err, out)
			}
		}()
	}
	wg.Wait()
	close(stop)
	if n := <-bad; n != 0 {
		t.Errorf("%d torn snapshots observed", n)
	}
	assertParses(t, p)
	assertNoTemps(t, dir)
}

func TestReadFile_RoundTripAndNotExist(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.json")
	if err := Write(p, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadFile(p); err != nil || string(got) != "v1" {
		t.Fatalf("ReadFile = %q, %v", got, err)
	}
	start := time.Now()
	if _, err := ReadFile(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: err = %v, want ErrNotExist", err)
	}
	if d := time.Since(start); d > retryBound/2 {
		t.Errorf("missing file took %v: not-found must not be retried", d)
	}
}
