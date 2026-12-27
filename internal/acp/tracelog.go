// The SEEK_ACP_LOG trace file is shared by many processes, so each frame is
// one pid-prefixed line written with a single write(2) on O_APPEND. A SIGKILL
// mid-frame loses that unterminated frame.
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

// tracePendingMax bounds one tag's unterminated buffer, so a stream that never
// sends '\n' cannot grow memory without limit.
const tracePendingMax = 4 << 20

// TraceLog is an open SEEK_ACP_LOG file shared by the inbound and
// outbound tee writers of one process.
type TraceLog struct {
	mu      sync.Mutex
	f       *os.File
	pid     string
	now     func() time.Time
	buf     bytes.Buffer      // render scratch, reused under mu
	pending map[string][]byte // tag → bytes of a frame not yet ended by '\n'
	open    bool
}

// OpenTraceLog rotates path if it exceeds maxBytes, then opens it for append.
// Rotation is best-effort: rename never truncates what another process is
// writing.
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
	return &TraceLog{
		f:       f,
		pid:     strconv.Itoa(os.Getpid()),
		now:     time.Now,
		pending: map[string][]byte{},
		open:    true,
	}, nil
}

// Writer returns an io.Writer that logs each write under tag ("<< ",
// ">> "). Best-effort: errors are swallowed and a full write is always
// reported, so io.TeeReader / io.MultiWriter never disturb the live
// protocol stream.
func (l *TraceLog) Writer(tag string) io.Writer { return tagWriter{l: l, tag: tag} }

// Printf logs one complete free-form line (the start banner) immediately
// — a banner must not wait for a '\n' that never comes. It owns tag ""
// so it can never mix with a frame stream.
func (l *TraceLog) Printf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.open {
		return
	}
	l.renderLocked("", []byte(fmt.Sprintf(format, args...)))
	l.emitLocked()
}

// Close flushes buffered partial frames and closes the file. SIGTERM alone
// does not reach it: Serve stays blocked on stdin until a frame or EOF.
func (l *TraceLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for tag, rest := range l.pending { // one map entry per stream
		if len(rest) > 0 {
			l.renderLocked(tag, rest)
		}
	}
	l.pending = nil
	l.emitLocked()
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

// write buffers p per tag and emits each completed frame as one line; an empty
// write still emits a blank line to show the process alive.
func (l *TraceLog) write(tag string, p []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.open {
		return
	}
	if len(p) == 0 {
		l.renderLocked(tag, nil)
		l.emitLocked()
		return
	}
	var rest []byte
	if held := l.pending[tag]; len(held) > 0 {
		rest = append(held, p...)
		delete(l.pending, tag)
	} else {
		// Own a private copy: p belongs to the caller (a stdin read
		// buffer) and the tail kept below outlives this call.
		rest = append([]byte(nil), p...)
	}
	for {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			break
		}
		l.renderLocked(tag, rest[:i])
		rest = rest[i+1:]
	}
	if len(rest) > tracePendingMax {
		// A stream that never ends a frame must not grow this writer
		// without bound: emit the accumulated bytes as a line of their own.
		l.renderLocked(tag, rest)
		rest = nil
	}
	if len(rest) > 0 {
		l.pending[tag] = rest
	}
	l.emitLocked()
}

// emitLocked issues the scratch buffer as ONE write(2) and clears it.
func (l *TraceLog) emitLocked() {
	if l.buf.Len() == 0 {
		return
	}
	_, _ = l.f.Write(l.buf.Bytes())
	l.buf.Reset()
}

// renderLocked appends one "<ts> pid=<pid> <tag><line>\n" to the scratch.
func (l *TraceLog) renderLocked(tag string, line []byte) {
	l.buf.WriteString(l.now().UTC().Format("2006-01-02T15:04:05.000Z"))
	l.buf.WriteString(" pid=")
	l.buf.WriteString(l.pid)
	l.buf.WriteByte(' ')
	l.buf.WriteString(tag)
	l.buf.Write(line)
	l.buf.WriteByte('\n')
}
