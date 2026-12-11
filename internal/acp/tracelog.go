// tracelog.go — the SEEK_ACP_LOG protocol trace file.
//
// Paseo runs one `seek acp` per agent and users point every one of them
// at the same SEEK_ACP_LOG path, so the file is a many-process append
// log: it grew to 222 MB unrotated, and lines carried no pid, making
// interleaved processes indistinguishable. Every line is therefore
// prefixed "<UTC ts> pid=<pid> <tag>", each Write lands as ONE write(2)
// on an O_APPEND fd (whole lines from different processes do not
// splice), and the file is rotated by size at open time.
package acp

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"sync"
	"time"
)

// TraceLogMaxBytes is the rotation cap: a SEEK_ACP_LOG file larger than
// this at process start is renamed to "<path>.1" (replacing an older
// .1) and a fresh file is started. Documented in docs/guide-zed.md §6.
const TraceLogMaxBytes int64 = 64 << 20

// TraceLog is an open SEEK_ACP_LOG file shared by the inbound and
// outbound tee writers of one process.
type TraceLog struct {
	mu   sync.Mutex
	f    *os.File
	pid  string
	now  func() time.Time
	buf  bytes.Buffer
	open bool
}

// OpenTraceLog rotates path if it exceeds maxBytes, then opens it for
// append. Rotation is best-effort and concurrency-safe in the only way
// that matters: rename is atomic, so another process still writing the
// old file keeps writing it (now named .1) — nothing is truncated, and
// two processes racing the rotation at worst both start the new file
// (or one rotates the other's just-created file; a lost trace, never a
// crash). A rotation failure is ignored; only the open can fail.
//
// Windows: a rename fails while any handle lacks FILE_SHARE_DELETE, so
// openTraceAppend opens with it (tracelog_windows.go) and rotation works
// while other seek processes hold the log. Still best-effort there:
// replacing an existing .1 that another process holds open can fail
// (no POSIX unlink) — then this start appends to the oversize file and
// a later start rotates it.
func OpenTraceLog(path string, maxBytes int64) (*TraceLog, error) {
	if maxBytes > 0 {
		if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() && fi.Size() > maxBytes {
			_ = os.Rename(path, path+".1")
		}
	}
	f, err := openTraceAppend(path)
	if err != nil {
		return nil, err
	}
	return &TraceLog{f: f, pid: strconv.Itoa(os.Getpid()), now: time.Now, open: true}, nil
}

// Writer returns an io.Writer that logs each write under tag ("<< ",
// ">> "). Best-effort: errors are swallowed and a full write is always
// reported, so io.TeeReader / io.MultiWriter never disturb the live
// protocol stream.
func (l *TraceLog) Writer(tag string) io.Writer { return tagWriter{l: l, tag: tag} }

// Printf logs one free-form line (start banner).
func (l *TraceLog) Printf(format string, args ...any) {
	l.write("", []byte(fmt.Sprintf(format, args...)))
}

// Close closes the file; later writes are dropped.
func (l *TraceLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open = false
	return l.f.Close()
}

type tagWriter struct {
	l   *TraceLog
	tag string
}

func (w tagWriter) Write(p []byte) (int, error) {
	w.l.write(w.tag, p)
	return len(p), nil
}

// write renders p as prefixed lines into one buffer and issues a single
// Write. A chunk that does not end in '\n' (a stdin read cut mid-frame)
// is still terminated, as before — the continuation logs as its own
// prefixed line.
func (l *TraceLog) write(tag string, p []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.open {
		return
	}
	l.buf.Reset()
	prefix := l.now().UTC().Format("2006-01-02T15:04:05.000Z") + " pid=" + l.pid + " " + tag
	for len(p) > 0 {
		line := p
		if i := bytes.IndexByte(p, '\n'); i >= 0 {
			line, p = p[:i], p[i+1:]
		} else {
			p = nil
		}
		l.buf.WriteString(prefix)
		l.buf.Write(line)
		l.buf.WriteByte('\n')
	}
	if l.buf.Len() == 0 { // empty write still marks its place
		l.buf.WriteString(prefix)
		l.buf.WriteByte('\n')
	}
	_, _ = l.f.Write(l.buf.Bytes())
}
