package acp

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var traceLineRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z pid=\d+ `)

func readLines(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out
}

func TestTraceLog_EveryLineCarriesTimestampAndPid(t *testing.T) {
	p := filepath.Join(t.TempDir(), "acp.log")
	tl, err := OpenTraceLog(p, TraceLogMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	tl.Printf("=== seek acp start cwd=%s ===", "/x")
	in := tl.Writer("<< ")
	// A chunk with two frames, then a frame cut mid-line (stdin reads
	// are not frame-aligned).
	_, _ = in.Write([]byte(`{"id":1}` + "\n" + `{"id":2}` + "\n"))
	_, _ = in.Write([]byte(`{"id":3,`))
	_, _ = in.Write([]byte(`"x":1}` + "\n"))
	_, _ = tl.Writer(">> ").Write([]byte(`{"result":{}}` + "\n"))
	if err := tl.Close(); err != nil {
		t.Fatal(err)
	}
	_, _ = in.Write([]byte("after close\n")) // dropped, no panic

	lines := readLines(t, p)
	if len(lines) != 6 {
		t.Fatalf("want 6 lines, got %d: %q", len(lines), lines)
	}
	pid := "pid=" + strconv.Itoa(os.Getpid()) + " "
	for _, l := range lines {
		if !traceLineRe.MatchString(l) || !strings.Contains(l, pid) {
			t.Errorf("line lacks ts/pid prefix: %q", l)
		}
	}
	if !strings.HasSuffix(lines[1], `<< {"id":1}`) || !strings.HasSuffix(lines[5], `>> {"result":{}}`) {
		t.Errorf("tags/payload wrong: %q", lines)
	}
}

func TestTraceLog_RotatesAboveCapOnly(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "acp.log")
	// Below cap: appended in place, no .1.
	if err := os.WriteFile(p, []byte("small\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tl, err := OpenTraceLog(p, 100)
	if err != nil {
		t.Fatal(err)
	}
	tl.Printf("one")
	tl.Close()
	if _, err := os.Stat(p + ".1"); !os.IsNotExist(err) {
		t.Fatal("rotated below the cap")
	}
	// Above cap: old content moves to .1 (replacing an older .1).
	if err := os.WriteFile(p+".1", []byte("ancient\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("x", 200) + "\n"
	if err := os.WriteFile(p, []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	tl, err = OpenTraceLog(p, 100)
	if err != nil {
		t.Fatal(err)
	}
	tl.Printf("fresh")
	tl.Close()
	if got, _ := os.ReadFile(p + ".1"); string(got) != big {
		t.Fatalf(".1 = %q, want the oversize file", got)
	}
	if lines := readLines(t, p); len(lines) != 1 || !strings.HasSuffix(lines[0], "fresh") {
		t.Fatalf("new file = %q", lines)
	}
}

// Rotation must never truncate a file another process still has open:
// the holder keeps appending to the renamed inode. On Windows this
// holds only because openTraceAppend shares FILE_SHARE_DELETE — with
// Go's plain open the rename fails and the log never rotates.
func TestTraceLog_RotationKeepsOpenWriterIntact(t *testing.T) {
	p := filepath.Join(t.TempDir(), "acp.log")
	old, err := OpenTraceLog(p, 0)
	if err != nil {
		t.Fatal(err)
	}
	old.Printf("%s", strings.Repeat("y", 300))
	tl, err := OpenTraceLog(p, 100) // rotates the file `old` holds
	if err != nil {
		t.Fatal(err)
	}
	old.Printf("still-here")
	old.Close()
	tl.Close()
	lines := readLines(t, p+".1")
	if len(lines) != 2 || !strings.HasSuffix(lines[1], "still-here") {
		t.Fatalf("rotated file lost the open writer's lines: %d lines", len(lines))
	}
}

// Many processes start against one oversize SEEK_ACP_LOG at once: no
// opener errors, and no line is spliced into another.
func TestTraceLog_ConcurrentOpenersAndWriters(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "acp.log")
	if err := os.WriteFile(p, []byte(strings.Repeat("z", 4096)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			tl, err := OpenTraceLog(p, 1024)
			if err != nil {
				t.Errorf("open %d: %v", g, err)
				return
			}
			defer tl.Close()
			in, out := tl.Writer("<< "), tl.Writer(">> ")
			var inner sync.WaitGroup
			for _, w := range []io.Writer{in, out} {
				inner.Add(1)
				go func(w io.Writer) {
					defer inner.Done()
					for n := 0; n < 50; n++ {
						_, _ = w.Write([]byte(`{"g":` + strconv.Itoa(g) + `,"n":` + strconv.Itoa(n) + `}` + "\n"))
					}
				}(w)
			}
			inner.Wait()
		}(g)
	}
	wg.Wait()
	for _, f := range []string{p, p + ".1"} {
		if _, err := os.Stat(f); err != nil {
			continue
		}
		for _, l := range readLines(t, f) {
			if strings.HasPrefix(l, "zzzz") {
				continue // the seeded oversize line
			}
			if !traceLineRe.MatchString(l) || strings.Count(l, "pid=") != 1 {
				t.Fatalf("spliced/unprefixed line in %s: %q", filepath.Base(f), l)
			}
		}
	}
}
