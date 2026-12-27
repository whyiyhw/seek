package hooksconfig

// Writers are other processes, so this polls. A corrupt complete line is
// consumed but not pushed (else it is rescanned forever); a trailing partial
// line waits for the next poll.

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
)

// AuditFollower incrementally tails one hooks-audit.jsonl. Not safe for
// concurrent use — exactly one caller goroutine per file (the web
// frontend runs one per audit log path).
type AuditFollower struct {
	path   string
	offset int64
}

// NewAuditFollower anchors at path's current end, so existing lines never
// replay; a missing file anchors at 0.
func NewAuditFollower(path string) *AuditFollower {
	fo := &AuditFollower{path: path}
	if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
		fo.offset = st.Size()
	}
	return fo
}

// Poll returns new complete lines. An open/stat failure consumes nothing; a
// shrunk file is re-read from 0 and clients dedupe.
func (fo *AuditFollower) Poll() []string {
	f, err := os.Open(fo.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	if st.Size() < fo.offset {
		fo.offset = 0
	}
	if st.Size() == fo.offset {
		return nil
	}
	r := bufio.NewReader(io.NewSectionReader(f, fo.offset, st.Size()-fo.offset))
	var lines []string
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 && err != nil {
			break // partial trailing line: the writer's next append completes it
		}
		if len(line) > 0 {
			fo.offset += int64(len(line))
			body := line[:len(line)-1]
			var e AuditEntry
			if json.Unmarshal(body, &e) == nil {
				lines = append(lines, string(body))
			}
		}
		if err != nil {
			break // clean EOF
		}
	}
	return lines
}
