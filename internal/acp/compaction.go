// The compaction_update channel. The schema requires sending it only to
// clients that advertised the compaction capability; `compactionId` is the
// Agent's own id, unique within the session.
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

// SupportsCompaction reports whether the client advertised
// `session.compaction` as a JSON object; omitted, null or non-object is not
// advertised. Nil-safe.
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

// NewCompactionUpdate builds a compaction_update, returning ok=false if the
// client did not advertise the capability; summary is kept only when
// completed, errText only when failed.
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
