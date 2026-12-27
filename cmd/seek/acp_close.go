// acp_close.go is the backend half of session/close (transport half:
// internal/acp/server.go's dispatch arm; contract: internal/acp/close.go).
//
// The leak this closes (card c_qi3l36): every session/new and
// session/load parked a full *session.Session (its whole message
// history) in b.sessions, and nothing ever removed one. A Paseo child
// runs for days and opens a conversation per agent switch, so RSS grew
// with the number of conversations (field: 144MB after 7h23m, siblings
// on the same machine at 21–29MB) while every one of the 29 closes it
// sent in 14h came back -32601.
//
// What close does — and deliberately does NOT do:
//
//   - frees the IN-MEMORY table entry (the history slices, the menu/
//     effort/context state). That entry is the smallest of the copies,
//     not the win by itself (see the next bullet);
//   - when the closed entry was the INSTALLED one, also resets the
//     shared machine: the agent's message slice, the live session slot
//     (re-keyed in place to a brand-new session/id, so a later
//     session/new on the now-empty table — or a bare unknown-id prompt —
//     can never write a fresh conversation over the closed id's
//     transcript), the effort, a model picked but never run, the plan
//     tool, the permission workflow and the context meter. Between turns
//     by construction, so the reset races no turn;
//   - saves first what only memory has (the "存档已完成" half of the
//     contract): a model/effort/context pick made after the last turn, or
//     a turn whose save failed. Otherwise the file is not written at all.
//     If that save fails, nothing is freed. A session that never ran a
//     turn has no transcript worth minting (Paseo's model probes
//     open sessions and close them without a prompt — writing empty
//     files for those would litter session/list). The id stays loadable
//     either way: session/load re-reads the transcript exactly as after
//     any process restart;
//   - never deletes, truncates or renames a transcript file, and never
//     reuses a closed id for a new conversation.
//
// Closed ids are REMEMBERED (bounded, see closedCap) so a later
// session/prompt for one fails loud instead of silently re-creating it
// from the installed session — "your session was closed" is a fact the
// client can act on; a resurrected session the client believes is gone
// is the bug class c_n3hdal describes.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/whyiyhw/seek/internal/acp"
	"github.com/whyiyhw/seek/internal/permission"
	"github.com/whyiyhw/seek/internal/session"
)

// closedCap bounds the closed-id memory. The set exists only to give a
// clear error to a prompt sent AFTER close; past the cap the oldest ids
// are forgotten (they then read as unknown ids again, i.e. the
// pre-P1-2 fallback). Paseo terminates the child right after a close, so
// this only bites a long-lived shared process, and 1024 ids of ~40B
// each is a rounding error next to one freed session's history.
const closedCap = 1024

// CloseSession implements acp.SessionCloser: session/close frees the id's
// in-memory state. The transport rejects the call while ANY prompt is in
// flight (between-turns rule), so no turn can be holding the entry.
func (b *acpBackend) CloseSession(p acp.CloseSessionParams) error {
	if p.SessionID == "" {
		return errors.New("session/close: empty sessionId")
	}
	b.mu.Lock()
	st := b.sessions[p.SessionID]
	b.mu.Unlock()
	if st == nil {
		return fmt.Errorf("unknown session %q (nothing to close — a session/load brings a stored transcript back)", p.SessionID)
	}

	// Save first, and keep the session when that fails. Only what the file
	// does not have yet: rewriting a session that was merely viewed would move
	// it to the top of the list and undo what another process added to it. A
	// conversation that never ran has nothing worth minting.
	if st.unsaved && b.store != nil && st.sess != nil && st.sess.ID != "" && len(st.sess.Messages) > 0 {
		c := *st.sess
		if err := b.store.Save(&c); err != nil {
			return fmt.Errorf("session/close: %q kept open, its transcript could not be saved: %w", p.SessionID, err)
		}
	}

	b.mu.Lock()
	// The entry read above happened outside mu; re-read it so a concurrent
	// removal that took the entry out from under us (it cannot while a
	// close is in flight — the read loop is serial and close is dispatched
	// inline — but the guard costs nothing) answers "unknown" instead of
	// half-freeing something that is gone.
	cur, ok := b.sessions[p.SessionID]
	if !ok {
		b.mu.Unlock()
		return fmt.Errorf("unknown session %q (nothing to close)", p.SessionID)
	}
	delete(b.sessions, p.SessionID)
	b.markClosed(p.SessionID)
	wasInstalled := b.installed == cur
	if wasInstalled {
		b.installed = nil
		b.sessionID = ""
	}
	live := len(b.sessions)
	b.mu.Unlock()

	// Drop our own references eagerly: the map entry was the last owner
	// unless a turn's goroutine snapshot is still finishing (it is not —
	// the transport rejected close while anything was in flight).
	if cur.sess != nil && len(cur.sess.Messages) > 0 {
		cur.sess.Messages = nil
	}
	cur.sess = nil
	cur.grants, cur.denials = nil, nil

	// The installed session's history ALSO lives in the shared machine (the
	// agent's message slice + the live session slot), and those are the
	// biggest copies — dropping only the table entry would free the smallest
	// one and leave the 144MB class of leak standing (c_qi3l36). Between
	// turns by construction, so the reset races no turn. The plan tool is
	// process-level and follows the same reset (restorePlan(nil) empties it,
	// exactly the TUI-resume fold of an empty transcript); the permission
	// axes go back to neutral rather than leaving the closed session's
	// plan-mode posture on the shared policy for the next bare prompt.
	if wasInstalled {
		b.mu.Lock()
		if b.sess != nil {
			// Re-key the slot IN PLACE to a brand-new session (pointer
			// preserved — main's closures captured it): same model/cwd/
			// system prompt/yolo/plan, fresh id, empty history. Merely
			// clearing Messages left the closed id in b.sess.ID, and with
			// the table now empty the next session/new takes the "first"
			// branch (main.go NewSession) and hands that closed id out
			// again — its prompt's saveTurn would then rewrite the old
			// transcript wholesale, and a bare unknown-id prompt would do
			// the same through saveTurn. A new id means neither can
			// target the closed transcript.
			*b.sess = *session.New(b.sess.Model, b.sess.CWD, b.sess.SystemPrompt, b.sess.Yolo, b.sess.Plan)
		}
		b.mu.Unlock()
		if b.ag != nil {
			b.ag.Reset(nil)
			b.ag.SetModeLabel("")
			// The next session/new installs without an activate, so the closed
			// session's effort comes off the agent here, and so does a model
			// it picked but never ran. One it ran is the lane new sessions
			// inherit, closed or not (NewSession).
			b.ag.SetEffort(b.effortDefault)
			if b.sess != nil {
				if err := b.applyLane(b.sess.Model); err != nil {
					fmt.Fprintf(os.Stderr, "acp: warning: model reset on close failed: %v\n", err)
				}
			}
		}
		if b.policy != nil {
			b.policy.SetWorkflow(permission.WorkflowNone)
		}
		if b.restorePlan != nil {
			b.restorePlan(nil)
		}
		b.ctxMeter.reset()
	}
	fmt.Fprintf(os.Stderr, "acp: session closed id=%s (live sessions=%d)\n", p.SessionID, live)
	return nil
}

// markClosed records a closed id (bounded ring — closedCap). Caller holds mu.
func (b *acpBackend) markClosed(id string) {
	if b.closedIDs == nil {
		b.closedIDs = make(map[string]struct{}, 8)
	}
	if _, ok := b.closedIDs[id]; ok {
		return
	}
	if len(b.closedOrder) >= closedCap {
		delete(b.closedIDs, b.closedOrder[0])
		b.closedOrder = b.closedOrder[1:]
	}
	b.closedIDs[id] = struct{}{}
	b.closedOrder = append(b.closedOrder, id)
}

// wasClosed reports whether id was closed earlier in this process — the
// probe session/prompt makes to answer a loud error instead of silently
// resurrecting the session. Caller holds mu.
func (b *acpBackend) wasClosed(id string) bool {
	_, ok := b.closedIDs[id]
	return ok
}

// forgetClosedLocked drops an id from the closed set: session/new or
// session/load handing the id out again makes it live, so the "was
// closed" memory must not outlive the re-creation (a resumed transcript
// is a normal thing to do — Paseo's own resume path does it). Caller
// holds mu.
func (b *acpBackend) forgetClosedLocked(id string) {
	if _, ok := b.closedIDs[id]; !ok {
		return
	}
	delete(b.closedIDs, id)
	for i, v := range b.closedOrder {
		if v == id {
			b.closedOrder = append(b.closedOrder[:i], b.closedOrder[i+1:]...)
			return
		}
	}
}
