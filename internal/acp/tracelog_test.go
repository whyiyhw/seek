package acp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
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
	// are not frame-aligned — c_jisow4: the cut rejoins, one line per frame).
	_, _ = in.Write([]byte(`{"id":1}` + "\n" + `{"id":2}` + "\n"))
	_, _ = in.Write([]byte(`{"id":3,`))
	_, _ = in.Write([]byte(`"x":1}` + "\n"))
	_, _ = in.Write(nil) // empty write: a blank line still marks liveness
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
	if !strings.HasSuffix(lines[1], `<< {"id":1}`) {
		t.Errorf("first frame line wrong: %q", lines[1])
	}
	if !strings.HasSuffix(lines[3], `<< {"id":3,"x":1}`) {
		t.Errorf("the cut frame must be ONE line, not two: %q", lines)
	}
	if !traceLineRe.MatchString(lines[4]) || !strings.HasSuffix(lines[4], "<< ") {
		t.Errorf("the empty write must leave a bare prefixed line: %q", lines[4])
	}
	if !strings.HasSuffix(lines[5], `>> {"result":{}}`) {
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

// c_jisow4 ①: one frame cut in half by two write(2) calls must land as
// ONE line that parses as JSON — never two fragments. The card's
// measured failure was an `initialize` cut at 64 B ("...{"protoco"
// followed by a continuation line).
func TestTraceLog_SplitFrameIsOneParsableLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "acp.log")
	tl, err := OpenTraceLog(p, TraceLogMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	frame := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1}}`)
	const cut = 64 // the observed cut point
	if cut >= len(frame) {
		t.Fatalf("frame too short to cut: %d bytes", len(frame))
	}
	in := tl.Writer("<< ")
	_, _ = in.Write(frame[:cut])
	if got := readLines(t, p); len(got) != 0 {
		t.Fatalf("an unterminated frame must not be flushed early: %q", got)
	}
	_, _ = in.Write(frame[cut:])
	_, _ = in.Write([]byte("\n"))
	if err := tl.Close(); err != nil {
		t.Fatal(err)
	}
	got := readLines(t, p)
	if len(got) != 1 {
		t.Fatalf("want 1 line for 1 frame, got %d: %q", len(got), got)
	}
	body := got[0][len(got[0])-len(frame):]
	if body != string(frame) || !json.Valid([]byte(body)) {
		t.Fatalf("line body = %q, want the whole JSON frame", body)
	}
}

// The two tee writers are independent streams: one's unterminated tail
// must never be spliced into the other's line.
func TestTraceLog_TagsBufferIndependently(t *testing.T) {
	p := filepath.Join(t.TempDir(), "acp.log")
	tl, err := OpenTraceLog(p, TraceLogMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	in, out := tl.Writer("<< "), tl.Writer(">> ")
	_, _ = in.Write([]byte(`{"in":`))
	_, _ = out.Write([]byte(`{"out":1}` + "\n"))
	_, _ = in.Write([]byte(`1}` + "\n"))
	if err := tl.Close(); err != nil {
		t.Fatal(err)
	}
	got := readLines(t, p)
	if len(got) != 2 {
		t.Fatalf("want 2 lines, got %d: %q", len(got), got)
	}
	if !strings.HasSuffix(got[0], `>> {"out":1}`) || !strings.HasSuffix(got[1], `<< {"in":1}`) {
		t.Fatalf("streams spliced: %q", got)
	}
}

// Close flushes a frame still mid-write, so an exit that makes Serve
// return (stdin EOF → runACP's deferred Close) does not lose the last
// frame; SIGTERM alone with stdin still open does not get there.
func TestTraceLog_CloseFlushesOpenFrame(t *testing.T) {
	p := filepath.Join(t.TempDir(), "acp.log")
	tl, err := OpenTraceLog(p, TraceLogMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = tl.Writer(">> ").Write([]byte(`{"tail":true}`))
	if err := tl.Close(); err != nil {
		t.Fatal(err)
	}
	got := readLines(t, p)
	if len(got) != 1 || !strings.HasSuffix(got[0], `>> {"tail":true}`) {
		t.Fatalf("Close dropped the open frame: %q", got)
	}
}

// A held tail outlives the Write call, while p belongs to the caller and
// gets reused by the next read — retaining it by reference corrupts it.
func TestTraceLog_RetainedTailDoesNotAliasCallerBuffer(t *testing.T) {
	p := filepath.Join(t.TempDir(), "acp.log")
	tl, err := OpenTraceLog(p, TraceLogMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 32)
	w := tl.Writer("<< ")
	_, _ = w.Write(append(buf[:0], `{"a":`...)) // caller's reusable buffer
	for i := range buf {
		buf[i] = 'X' // the next read overwrites it
	}
	_, _ = w.Write([]byte("\n"))
	if err := tl.Close(); err != nil {
		t.Fatal(err)
	}
	got := readLines(t, p)
	if len(got) != 1 || !strings.HasSuffix(got[0], `<< {"a":`) {
		t.Fatalf("the held tail aliased the caller's buffer: %q", got)
	}
}

// A stream that never delivers '\n' must not grow the buffer without
// bound: past tracePendingMax the accumulated bytes become a line.
func TestTraceLog_OversizePendingIsEmitted(t *testing.T) {
	p := filepath.Join(t.TempDir(), "acp.log")
	tl, err := OpenTraceLog(p, TraceLogMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte("a"), 1<<20)
	w := tl.Writer("<< ")
	for n := 0; n <= tracePendingMax+len(chunk); n += len(chunk) {
		_, _ = w.Write(chunk)
	}
	tl.mu.Lock()
	held := len(tl.pending["<< "])
	tl.mu.Unlock()
	if held >= tracePendingMax+len(chunk) {
		t.Fatalf("unterminated stream grew unbounded: %d bytes held", held)
	}
	if err := tl.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(got) < 1 || !traceLineRe.MatchString(got[0]) {
		t.Fatalf("the stalled stream left no prefixed line: %d bytes", len(raw))
	}
	for _, l := range got[1:] {
		if !traceLineRe.MatchString(l) {
			t.Fatalf("unprefixed line: %.80q", l)
		}
	}
}

// c_jisow4 ③: several `seek acp` processes append to ONE SEEK_ACP_LOG.
// Each line must keep its own pid prefix and parse on its own — no line
// spliced from another process's frames, even when every frame is
// written in two halves (the shape that broke the log in the first place).
func TestTraceLog_MultiProcessAppendNoSplice(t *testing.T) {
	if os.Getenv("SEEK_TRACELOG_CHILD") == "1" {
		tracelogChild() // never returns
	}
	p := filepath.Join(t.TempDir(), "acp.log")
	var procs []*exec.Cmd
	for id := 0; id < 6; id++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestTraceLog_MultiProcessAppendNoSplice$", "-test.timeout=60s")
		cmd.Env = append(os.Environ(),
			"SEEK_TRACELOG_CHILD=1",
			"SEEK_TRACELOG_PATH="+p,
			"SEEK_TRACELOG_ID="+strconv.Itoa(id),
		)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatalf("start child %d: %v", id, err)
		}
		procs = append(procs, cmd)
	}
	for _, cmd := range procs {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("child failed: %v", err)
		}
	}
	got := readLines(t, p)
	if len(got) != 6*20 {
		t.Fatalf("want %d lines, got %d", 6*20, len(got))
	}
	seen := map[string]int{} // pid prefix → line count
	for _, l := range got {
		if !traceLineRe.MatchString(l) {
			t.Fatalf("spliced / unprefixed line: %.120q", l)
		}
		pid, body := traceParts(l)
		if pid == "" {
			t.Fatalf("line carries no pid: %.120q", l)
		}
		seen[pid]++
		var f struct {
			ID int `json:"id"`
			N  int `json:"n"`
		}
		if err := json.Unmarshal([]byte(body), &f); err != nil {
			t.Fatalf("line does not parse (%v): %.120q", err, l)
		}
	}
	if len(seen) != 6 {
		t.Fatalf("want 6 distinct pids, got %d: %v", len(seen), seen)
	}
	for pid, n := range seen {
		if n != 20 {
			t.Fatalf("pid=%s: %d lines, want 20 (bytes crossed processes): %v", pid, n, seen)
		}
	}
}

// tracelogChild is the multi-process helper: two-half frames, then exit.
func tracelogChild() {
	tl, err := OpenTraceLog(os.Getenv("SEEK_TRACELOG_PATH"), 0)
	if err != nil {
		os.Exit(2)
	}
	id := os.Getenv("SEEK_TRACELOG_ID")
	w := tl.Writer("<< ")
	for n := 0; n < 20; n++ {
		frame := `{"id":` + id + `,"n":` + strconv.Itoa(n) + `,"pad":"` + strings.Repeat("p", 64) + `"}`
		half := len(frame) / 2
		_, _ = w.Write([]byte(frame[:half]))
		_, _ = w.Write([]byte(frame[half:]))
		_, _ = w.Write([]byte("\n"))
	}
	_ = tl.Close()
	os.Exit(0)
}

// traceParts splits a trace line into its pid and the payload that
// follows the direction tag.
func traceParts(l string) (pid, body string) {
	i := strings.Index(l, "pid=")
	if i < 0 {
		return "", ""
	}
	j := strings.Index(l[i:], " ")
	if j < 0 {
		return "", ""
	}
	pid = l[i+4 : i+j]
	k := strings.Index(l, " << ")
	if m := strings.Index(l, " >> "); m >= 0 && (k < 0 || m < k) {
		k = m
	}
	if k < 0 {
		return pid, ""
	}
	return pid, l[k+4:]
}
