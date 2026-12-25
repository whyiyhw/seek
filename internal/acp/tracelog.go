// tracelog.go — the SEEK_ACP_LOG protocol trace file.
//
// Paseo runs one `seek acp` per agent and users point every one of them
// at the same SEEK_ACP_LOG path, so the file is a many-process append
// log: it grew to 222 MB unrotated, and lines carried no pid, making
// interleaved processes indistinguishable. Every line is therefore
// prefixed "<UTC ts> pid=<pid> <tag>" and batched into a single write(2)
// on an O_APPEND fd (whole lines from different processes do not
// splice); the file is rotated by size at open time.
//
// One line is ONE frame (c_jisow4). The tee writers sit on a byte
// stream — a stdin read can cut mid-frame — so bytes are buffered per
// tag until the '\n' ending the frame arrives and only then rendered
// with the prefix. Terminating the cut as its own line (the old
// behaviour) made the trace unreadable exactly when it was needed:
// 26–54 % of inbound lines in real logs failed json.loads, and an
// `initialize` frame cut at 64 B became `…{"protoco"` plus a
// continuation line. A frame is stamped when its last byte arrives; a
// SIGKILL mid-frame loses that one unterminated frame — the price of
// frame-aligned lines (an exit that makes Serve return — stdin EOF —
// flushes it via Close; SIGTERM alone with stdin still open does not).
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

// tracePendingMax bounds one tag's unterminated buffer. Real single-line
// JSON-RPC frames stay far below it (19 KB max measured over ~450k
// frames in /tmp/seek-acp.log*); a stream that never delivers '\n'
// (a broken client) is emitted as a line of its own at the bound and the
// buffer restarts, so memory stays bounded and the stall stays visible.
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

// Close flushes the unterminated frames still buffered, then closes the
// file; later writes are dropped. An exit that makes Serve return (stdin
// EOF → runACP's deferred Close) therefore keeps a last frame that was
// mid-write instead of losing it. SIGTERM alone does not: Serve checks
// ctx only before Decode, so a signal while blocked reading stdin leaves
// Serve — and the deferred Close — waiting for the next frame or EOF.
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

// write buffers p under tag, emitting every frame it completes as one
// prefixed line; the tail after the last '\n' waits for the write that
// ends it. A chunk cut mid-frame (a stdin read) is therefore a single
// line once complete instead of two fragments (c_jisow4). An empty write
// still emits a blank prefixed line: a turn with no frames must still
// show the process alive.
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
