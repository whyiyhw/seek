// close.go owns session/close — the ACP method that frees an agent-side
// session (card c_qi3l36).
//
// Why it exists: session/new and session/load each park a whole
// *session.Session (transcript + the agent's history) in the backend's
// session table, and until this card NOTHING deleted it — a long-lived
// `seek acp` process (Paseo keeps one per provider) grew without bound
// (field evidence: 7h23m → 144MB RSS in one process, its siblings at
// 21–29MB; 29 session/close frames in 14h, every one answered
// {"code":-32601,"message":"method not handled: session/close"} because
// seek neither advertised nor served the method, and Paseo's 1s-timeout
// .catch swallowed the error line).
//
// Semantics — deliberately narrower than the schema's "the agent must
// cancel any ongoing work (treat it as if session/cancel was called)":
//
//   - CLOSE IS A BETWEEN-TURNS METHOD. A prompt in flight (for ANY
//     session — the machine is shared) is refused with the same -32000
//     "a prompt is in flight" answer session/load, set_mode and
//     set_config_option give. The gate lives in the transport's dispatch;
//     implementations may therefore free state without locks.
//   - It frees the IN-MEMORY entry only. The durable transcript is
//     untouched: the completed state is already on disk (saveTurn per
//     TurnEnd, and the backend writes the entry once more before dropping
//     it, so a pick made after the last turn end is not lost), so a later
//     session/load of the same id still works. Deleting transcripts is a
//     TUI/filesystem action (sessionCapabilities.delete stays
//     unadvertised for the same reason as before this card).
//
// The capability is advertised as `sessionCapabilities.close` with the
// schema's object shape ({} on the wire = supported). Paseo gates its
// closeLoadedSession on exactly that field (acp-agent.js
// `if (!probe.initialize.agentCapabilities?.sessionCapabilities?.close)
// return;`), so an unadvertised close kept the client from ever calling
// it — which is why the leak stayed invisible.
package acp

// CloseSessionParams is session/close's request (schema:
// CloseSessionRequest — sessionId plus optional _meta).
type CloseSessionParams struct {
	SessionID string `json:"sessionId"`
}

// SessionCloseCapabilities is the schema's close sub-capability — an
// intentionally EMPTY object (its only schema occupant is _meta, which
// seek does not use). Presence on the wire is the advertisement, exactly
// like SessionListCapabilities.
type SessionCloseCapabilities struct{}

// SessionCloser is the OPTIONAL backend half of session/close (AGENTS.md:
// extend by sibling interface, not by widening Backend — every existing
// fake keeps compiling, and a backend without it answers the standard
// -32601, the same answer an agent that never heard of the method gives).
type SessionCloser interface {
	// CloseSession frees the session's in-memory state. A non-nil error
	// means nothing was freed (unknown id); the transport answers -32000.
	CloseSession(p CloseSessionParams) error
}
