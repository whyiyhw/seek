package acp

// Compaction-marker channel wire tests (/internal/acp/compaction.go): the
// capability gate (session.compaction as an object on the wire; absent /
// null / non-object = not advertised) and the exact compaction_update bytes
// the schema (zCompactionUpdate) validates. The lane wiring — which shape
// gets emitted when — is tested in cmd/seek's acp_compact_test.go.

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestClientCapabilities_SupportsCompaction pins the gate table.
func TestClientCapabilities_SupportsCompaction(t *testing.T) {
	cases := []struct {
		name string
		json string
		want bool
	}{
		{"absent", `{}`, false},
		{"session without compaction", `{"session":{"configOptions":{"boolean":{}}}}`, false},
		{"null compaction", `{"session":{"compaction":null}}`, false},
		{"empty object advertises", `{"session":{"compaction":{}}}`, true},
		{"object with fields", `{"session":{"compaction":{"summary":true}}}`, true},
		{"non-object string", `{"session":{"compaction":"yes"}}`, false},
		{"bare boolean", `{"session":{"compaction":true}}`, false},
		{"paseo base capabilities", `{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":true}`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var caps ClientCapabilities
			if err := json.Unmarshal([]byte(c.json), &caps); err != nil {
				t.Fatalf("decode %s: %v", c.json, err)
			}
			if got := caps.SupportsCompaction(); got != c.want {
				t.Fatalf("SupportsCompaction() = %v, want %v (%s)", got, c.want, c.json)
			}
			// The initialize-level gate goes through json.Unmarshal too:
			// the prompt lane reads InitializeParams, never ClientCapabilities.
			var p InitializeParams
			if err := json.Unmarshal([]byte(`{"protocolVersion":1,"clientCapabilities":`+c.json+`}`), &p); err != nil {
				t.Fatal(err)
			}
			if got := p.SupportsCompaction(); got != c.want {
				t.Fatalf("InitializeParams.SupportsCompaction() = %v, want %v", got, c.want)
			}
		})
	}
	// Nil-safety: no capabilities block at all.
	if (InitializeParams{}).SupportsCompaction() {
		t.Fatal("nil capabilities must answer false")
	}
}

// TestNewCompactionUpdate_WireShapes pins the exact JSON the schema
// validates: sessionUpdate FIRST, compactionId + status required, summary
// only on completed (as content blocks), error only on failed, and nothing
// else (omitted members are the schema's "leave unchanged" patch).
func TestNewCompactionUpdate_WireShapes(t *testing.T) {
	cases := []struct {
		name     string
		advert   bool
		id       string
		status   string
		summary  string
		errText  string
		wantOK   bool
		wantJSON string
	}{
		{
			name: "in_progress", advert: true, id: "s1-compact-1", status: CompactionInProgress,
			// summary/error supplied but not valid for in_progress: dropped.
			summary: "ignored", errText: "ignored", wantOK: true,
			wantJSON: `{"sessionUpdate":"compaction_update","compactionId":"s1-compact-1","status":"in_progress"}`,
		},
		{
			name: "completed with summary", advert: true, id: "s1-compact-1", status: CompactionCompleted,
			summary: "Context compacted — continuing the task.", errText: "ignored", wantOK: true,
			wantJSON: `{"sessionUpdate":"compaction_update","compactionId":"s1-compact-1","status":"completed","summary":[{"type":"text","text":"Context compacted — continuing the task."}]}`,
		},
		{
			name: "completed without summary", advert: true, id: "s1-compact-1", status: CompactionCompleted,
			wantOK: true, wantJSON: `{"sessionUpdate":"compaction_update","compactionId":"s1-compact-1","status":"completed"}`,
		},
		{
			name: "failed with error", advert: true, id: "s1-compact-1", status: CompactionFailed,
			summary: "ignored", errText: "Auto-compact failed.", wantOK: true,
			wantJSON: `{"sessionUpdate":"compaction_update","compactionId":"s1-compact-1","status":"failed","error":"Auto-compact failed."}`,
		},
		{
			name: "cancelled carries neither", advert: true, id: "s1-compact-1", status: CompactionCancelled,
			summary: "ignored", errText: "ignored", wantOK: true,
			wantJSON: `{"sessionUpdate":"compaction_update","compactionId":"s1-compact-1","status":"cancelled"}`,
		},
		{name: "unadvertised refused", advert: false, id: "s1-compact-1", status: CompactionInProgress, wantOK: false},
		{name: "empty id refused", advert: true, id: "", status: CompactionInProgress, wantOK: false},
		{name: "unknown status refused", advert: true, id: "s1-compact-1", status: "loading", wantOK: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			u, ok := NewCompactionUpdate(c.advert, c.id, c.status, c.summary, c.errText)
			if ok != c.wantOK {
				t.Fatalf("ok = %v, want %v", ok, c.wantOK)
			}
			if !ok {
				if u.SessionUpdate != "" || u.CompactionID != "" || u.Status != "" || u.Summary != nil || u.Error != "" {
					t.Fatalf("refused update must be zero, got %+v", u)
				}
				return
			}
			b, err := json.Marshal(u)
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != c.wantJSON {
				t.Fatalf("wire = %s\nwant   %s", b, c.wantJSON)
			}
			if !strings.HasPrefix(string(b), `{"sessionUpdate":"compaction_update"`) {
				t.Fatalf("sessionUpdate discriminant must be the first field: %s", b)
			}
		})
	}
}

// TestCompactionUpdate_EnvelopeShape pins the session/update envelope the
// backend hands the server: SessionID at the top level, the typed update
// underneath (the same nesting every other variant uses).
func TestCompactionUpdate_EnvelopeShape(t *testing.T) {
	u, ok := NewCompactionUpdate(true, "c1", CompactionCompleted, "done", "")
	if !ok {
		t.Fatal("advertised capability must build an update")
	}
	b, err := json.Marshal(SessionUpdate{SessionID: "sess-1", Update: u})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"sessionId":"sess-1","update":{"sessionUpdate":"compaction_update","compactionId":"c1","status":"completed","summary":[{"type":"text","text":"done"}]}}`
	if string(b) != want {
		t.Fatalf("envelope = %s\nwant      %s", b, want)
	}
}
