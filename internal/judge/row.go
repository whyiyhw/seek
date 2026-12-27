// row.go — the output contract (PRD §3.3): one JSON line per input entry, same
// id, terminal state; and `_meta` as the LAST line.
package judge

import (
	"encoding/json"
	"fmt"
	"strings"
)

// `id` is never omitted: an unattributable input line renders `"id":""`.
type Row struct {
	ID      string                     `json:"id"`
	Verdict string                     `json:"verdict,omitempty"`
	Reasons []string                   `json:"reasons,omitempty"`
	Signals map[string]json.RawMessage `json:"signals,omitempty"`
	Meta    json.RawMessage            `json:"meta,omitempty"`
	Error   string                     `json:"error,omitempty"`
}

// Counts are of output rows: items = kept+dropped+gray+errors.
type Meta struct {
	Model          string  `json:"model"`
	RubricSHA256   string  `json:"rubric_sha256"`
	Items          int     `json:"items"`
	Kept           int     `json:"kept"`
	Dropped        int     `json:"dropped"`
	Gray           int     `json:"gray"`
	PromptTokens   int     `json:"prompt_tokens"`
	CacheHitTokens int     `json:"cache_hit_tokens"`
	OutputTokens   int     `json:"output_tokens"`
	CostUSD        float64 `json:"cost_usd"`
	// Deliberately not omitempty: a null temperature means no key was sent,
	// distinct from 0; an empty effort means no override.
	Temperature *float64 `json:"temperature"`
	Effort      string   `json:"effort"`
}

// Result is one batch's complete output: rows in input order, then the
// meta aggregate.
type Result struct {
	Rows []Row
	Meta Meta
}

// Errors returns the number of error rows — the CLI's exit-code 1
// trigger (PRD §3.4: partial failure is file-visible, not an exception).
func (r *Result) Errors() int {
	n := 0
	for _, row := range r.Rows {
		if row.Error != "" {
			n++
		}
	}
	return n
}

// Every line ends with '\n', and the `_meta` line is emitted even for an empty
// batch.
func (r *Result) JSONL() ([]byte, error) {
	var b strings.Builder
	for i, row := range r.Rows {
		line, err := MarshalRow(row)
		if err != nil {
			return nil, fmt.Errorf("judge: marshal row %d: %w", i, err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	line, err := MarshalMeta(r.Meta)
	if err != nil {
		return nil, fmt.Errorf("judge: marshal _meta: %w", err)
	}
	b.Write(line)
	b.WriteByte('\n')
	return []byte(b.String()), nil
}

// Shared by the streaming CLI and JSONL() so both write byte-identical rows.
func MarshalRow(r Row) ([]byte, error) { return marshalCompact(r) }

// MarshalMeta renders the trailing `_meta` line (again without the
// newline). Same rationale as MarshalRow.
func MarshalMeta(m Meta) ([]byte, error) {
	return marshalCompact(struct {
		Meta Meta `json:"_meta"`
	}{Meta: m})
}

func marshalCompact(v any) ([]byte, error) {
	// encoding/json escapes <, >, & into \u003c etc. by default; SetEscapeHTML(false)
	// keeps a judge output line readable (reasons often quote code or URLs) and
	// byte-stable for diffing. It is still valid JSON either way.
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return []byte(strings.TrimRight(buf.String(), "\n")), nil
}
