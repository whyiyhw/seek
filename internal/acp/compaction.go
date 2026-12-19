// compaction.go is the wire half of ACP's experimental compaction channel:
// the context-compaction upserts a client renders as its own compaction
// marker (the "正在压缩…" divider Paseo shows for Claude), instead of
// inferring one from prose.
//
// Wire shape read from the locally bundled SDK (Paseo 0.21.6,
// @agentclientprotocol/sdk 1.4.0 `zod.gen.js`: zCompactionUpdate /
// zClientSessionCapabilities.compaction):
//
//	compaction_update {compactionId, status, summary?, error?, _meta?}
//
// The schema is explicit about the gate: "Agents MUST only send this update
// when the Client advertised ClientSessionCapabilities::compaction". So the
// gate is checked once at initialize (InitializeParams.SupportsCompaction)
// and NewCompactionUpdate takes that boolean — an unadvertised client gets
// ok=false and the lane falls back to a plain assistant message instead.
// (Paseo 0.21.6 carries the zod schema but its generic ACP path sends no
// `session.compaction` and drops the update in translateSessionUpdate's
// default branch, so on Paseo today only the fallback is actually seen.)
//
// `compactionId` is the Agent's own id, unique within the session. The first
// update for an id fixes the marker's timeline position; later updates with
// the same id patch it in place (in_progress → completed | failed | cancelled).
package acp

import "bytes"

// Compaction statuses seek emits (schema zCompactionStatus). An in_progress
// id MUST be closed by one of the terminal statuses.
const (
	CompactionInProgress = "in_progress"
	CompactionCompleted  = "completed"
	CompactionFailed     = "failed"
	CompactionCancelled  = "cancelled"
)

// SupportsCompaction is the gate for the compaction channel: the client
// advertised `clientCapabilities.session.compaction` as a JSON object. The
// schema's on-switch is `{}` (CompactionCapabilities is an open record); an
// omitted member, an explicit null, or any non-object value is "not
// advertised". Nil-safe.
func (c ClientCapabilities) SupportsCompaction() bool {
	if c.Session == nil {
		return false
	}
	raw := bytes.TrimSpace(c.Session.Compaction)
	return len(raw) > 0 && raw[0] == '{'
}

// SupportsCompaction is the nil-safe initialize-level gate (same shape as
// SupportsTerminal / SupportsElicitationForm).
func (p InitializeParams) SupportsCompaction() bool {
	return p.ClientCapabilities != nil && p.ClientCapabilities.SupportsCompaction()
}

// CompactionUpdate is the `compaction_update` session/update variant
// (schema zCompactionUpdate plus the sessionUpdate discriminant).
//
// `summary` is valid only with completed and `error` only with failed —
// NewCompactionUpdate pins that, so an update can never reach the wire in a
// shape the schema rejects. Both are omitempty: omission is the schema's
// "leave the stored value unchanged" patch semantics.
type CompactionUpdate struct {
	SessionUpdate string `json:"sessionUpdate"` // always "compaction_update"
	CompactionID  string `json:"compactionId"`
	Status        string `json:"status"`
	// Summary is the user-displayable summary retained by the compaction
	// (a content-block list on the wire). seek retains one text block: the
	// compaction's own notice, shown in the marker's expanded view.
	Summary []ContentBlock `json:"summary,omitempty"`
	// Error is the human-readable reason a failed compaction did not
	// happen (schema: "only valid with failed").
	Error string `json:"error,omitempty"`
}

// NewCompactionUpdate is the ONE constructor for a compaction_update: it
// pins the sessionUpdate discriminant and refuses to build one unless the
// client advertised the capability at initialize (ok=false → the lane sends
// its plain-text fallback instead).
//
// status must be one of the four Compaction* constants. summary is kept
// only with CompactionCompleted and errText only with CompactionFailed; any
// other pairing is dropped rather than sent in an invalid shape.
func NewCompactionUpdate(advertised bool, compactionID, status, summary, errText string) (u CompactionUpdate, ok bool) {
	if !advertised || compactionID == "" {
		return CompactionUpdate{}, false
	}
	switch status {
	case CompactionInProgress, CompactionCompleted, CompactionFailed, CompactionCancelled:
	default:
		return CompactionUpdate{}, false
	}
	u = CompactionUpdate{SessionUpdate: "compaction_update", CompactionID: compactionID, Status: status}
	switch status {
	case CompactionCompleted:
		if summary != "" {
			u.Summary = []ContentBlock{{Type: "text", Text: summary}}
		}
	case CompactionFailed:
		u.Error = errText
	}
	return u, true
}
