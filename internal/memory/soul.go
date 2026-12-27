package memory

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/whyiyhw/seek/internal/atomicfile"
	"github.com/whyiyhw/seek/internal/paths"
)

// Raw holds the whole file so Save() round-trips bytes outside the recognised
// sections.
type Soul struct {
	Path          string
	SchemaVersion int
	UpdatedAt     time.Time
	Stable        string // body of "## Stable..." up to next "## " or EOF
	Pending       string // body of "## Pending..." up to next "## " or EOF
	Raw           string
}

// LoadSoul reads ~/.seek/soul.md. Missing file returns a zero-value
// Soul (no error) — the steady state until `seek -dream` produces L
// candidates is "no L content yet, inject nothing".
func LoadSoul() (*Soul, error) {
	path, err := paths.Soul()
	if err != nil {
		return nil, err
	}
	data, err := atomicfile.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Soul{Path: path}, nil
		}
		return nil, err
	}
	return parseSoul(path, string(data)), nil
}

func parseSoul(path, raw string) *Soul {
	s := &Soul{Path: path, Raw: raw}

	body := raw
	if strings.HasPrefix(body, "---\n") {
		// Frontmatter ends at the next "\n---\n" sequence. Anything
		// outside frontmatter is the markdown body.
		if end := strings.Index(body[4:], "\n---\n"); end >= 0 {
			parseSoulFrontmatter(body[4:4+end], s)
			body = body[4+end+len("\n---\n"):]
		}
	}

	s.Stable = extractSoulSection(body, "## Stable")
	s.Pending = extractSoulSection(body, "## Pending")
	return s
}

func parseSoulFrontmatter(front string, s *Soul) {
	for line := range strings.SplitSeq(front, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch key {
		case "schema_version":
			n, err := strconv.Atoi(val)
			if err == nil {
				s.SchemaVersion = n
			}
		case "updated_at":
			t, err := time.Parse(time.RFC3339, val)
			if err == nil {
				s.UpdatedAt = t
			}
		}
	}
}

// HasPrefix so a captioned header such as "## Stable（已确认 ≥3 次会话无反例）
// " matches "## Stable".
func extractSoulSection(body, prefix string) string {
	lines := strings.Split(body, "\n")
	start, end := -1, len(lines)
	for i, line := range lines {
		if start < 0 && strings.HasPrefix(line, prefix) {
			start = i + 1
			continue
		}
		if start >= 0 && strings.HasPrefix(line, "## ") {
			end = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	return strings.TrimSpace(strings.Join(lines[start:end], "\n"))
}

// Writes Raw, so the caller must keep Raw in sync with the structured fields.
func (s *Soul) Save() error {
	path := s.Path
	if path == "" {
		p, err := paths.Soul()
		if err != nil {
			return err
		}
		path = p
	}
	return atomicWrite(path, []byte(s.Raw))
}

// Full re-render: any content outside the Stable and Pending sections is lost.
func (s *Soul) SetSections(stable, pending string) {
	s.Stable = stable
	s.Pending = pending
	s.SchemaVersion = 1
	s.UpdatedAt = time.Now().UTC()
	s.Raw = renderSoul(s.SchemaVersion, s.UpdatedAt, stable, pending)
}

// Headers must match what parseSoul expects, so parse → save → parse is
// invariant.
func renderSoul(version int, updatedAt time.Time, stable, pending string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "---\nschema_version: %d\nupdated_at: %s\n---\n\n", version, updatedAt.Format(time.RFC3339))
	sb.WriteString("# User profile\n\n")
	sb.WriteString("## Stable\n\n")
	if s := strings.TrimSpace(stable); s != "" {
		sb.WriteString(s)
		sb.WriteString("\n\n")
	}
	sb.WriteString("## Pending\n\n")
	if p := strings.TrimSpace(pending); p != "" {
		sb.WriteString(p)
		sb.WriteString("\n")
	}
	return sb.String()
}
