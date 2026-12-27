// Session titling — deriving a one-line label for a stored transcript (headers
// carry no title field).
package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/whyiyhw/seek/internal/machineuser"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

const (
	// TitleMaxRunes caps a derived title (the serve-side rename
	// validation reuses the same cap so a rename can't outgrow the
	// derived form it overrides).
	TitleMaxRunes = 80
	// firstUserScanLines bounds the label scan: real sessions open with
	// the user's prompt; one that does not is not worth a whole-file
	// read for a label.
	firstUserScanLines = 32
)

// ResolveTitle applies the title fallback chain shared by every list surface
// (serve /rpc, ACP, `seek -list`):
//
//	human override (sessmeta rename) > generated header Title > derived first user line
func ResolveTitle(dir, id, headerTitle, override string) string {
	if override != "" {
		return override
	}
	if headerTitle != "" {
		return headerTitle
	}
	return FirstUserTitle(dir, id)
}

// FirstUserTitle flattens a session's first human-written user message
// into a one-line label (seek's own user turns are skipped). Best-effort by design: a missing file, a torn tail
// (concurrent append) or a corrupt line ends the scan quietly — a list
// view must never fail because one file is mid-write.
func FirstUserTitle(dir, id string) string {
	f, err := os.Open(filepath.Join(dir, id+".jsonl"))
	if err != nil {
		return ""
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 16<<10)
	first := true
	for scanned := 0; ; {
		line, rerr := r.ReadBytes('\n')
		if first {
			first = false
			if rerr != nil {
				return ""
			}
			continue
		}
		trimmed := bytes.TrimSuffix(line, []byte{'\n'})
		if len(trimmed) == 0 {
			if rerr != nil {
				return ""
			}
			continue
		}
		if !json.Valid(trimmed) {
			return "" // torn or corrupt: no label rather than a failed list
		}
		scanned++
		var m deepseek.Message
		if err := json.Unmarshal(trimmed, &m); err != nil {
			return ""
		}
		// Skip user turns seek wrote itself: with memory on, the first
		// user message is the injected <context source="memory.soul">
		// block, not anything the human typed.
		if m.Role == deepseek.RoleUser && !machineuser.Is(m) {
			return oneLineTitle(m.Content)
		}
		if rerr != nil || scanned == firstUserScanLines {
			return ""
		}
	}
}

func oneLineTitle(content string) string {
	if i := strings.IndexByte(content, '\n'); i >= 0 {
		content = content[:i]
	}
	content = strings.TrimSpace(content)
	if utf8.RuneCountInString(content) <= TitleMaxRunes {
		return content
	}
	runes := []rune(content)
	return string(runes[:TitleMaxRunes]) + "…"
}
