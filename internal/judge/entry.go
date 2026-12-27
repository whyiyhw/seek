// `id` is the caller's; seek never generates one (that would be state). `meta`
// passes through verbatim.
package judge

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Item is one parsed input line.
type Item struct {
	// ID is the caller's identifier, echoed back on the output row.
	// Never synthesised, never rewritten.
	ID string `json:"id"`
	// Text is the content under judgement, plain text.
	Text string `json:"text"`
	// Meta is opaque caller metadata, re-emitted byte-for-byte. Raw so
	// there is no possible "helpful normalisation" step.
	Meta json.RawMessage `json:"meta,omitempty"`
}

// A line-level error becomes one error row, never a batch failure.
type Entry struct {
	Item Item
	// Err is non-empty when the line itself could not be used
	// (invalid JSON, missing/empty id, missing/empty text). The row it
	// produces carries this text verbatim.
	Err string
}

// A bad line still yields an Entry with Err set, so row count matches
// non-blank input lines. A UTF-8 BOM is tolerated.
func ParseEntries(data []byte) []Entry {
	lines := strings.Split(string(data), "\n")
	out := make([]Entry, 0, len(lines))
	first := true
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if first {
			s = strings.TrimPrefix(s, "\ufeff")
			s = strings.TrimSpace(s)
			first = false
		}
		if s == "" {
			continue
		}
		out = append(out, parseEntry(s))
	}
	return out
}

// ParseEntry parses one line. Exposed so a caller streaming lines from
// its own reader can feed Batch without buffering the whole file.
func ParseEntry(line []byte) Entry { return parseEntry(string(line)) }

func parseEntry(line string) Entry {
	var raw struct {
		ID   *string         `json:"id"`
		Text *string         `json:"text"`
		Meta json.RawMessage `json:"meta"`
	}
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		// Deliberately no id salvage: a line we could not decode is a
		// line we cannot attribute, and guessing an id from a fragment
		// would corrupt the caller's join.
		return Entry{Err: "invalid JSON line: " + err.Error()}
	}
	item := Item{}
	if raw.ID != nil {
		item.ID = strings.TrimSpace(*raw.ID)
	}
	if raw.Text != nil {
		item.Text = *raw.Text
	}
	item.Meta = raw.Meta

	switch {
	case item.ID == "":
		return Entry{Item: item, Err: "missing id (id is required and caller-owned; seek never generates one)"}
	case strings.TrimSpace(item.Text) == "":
		return Entry{Item: item, Err: fmt.Sprintf("entry %s: empty text", item.ID)}
	}
	return Entry{Item: item}
}
