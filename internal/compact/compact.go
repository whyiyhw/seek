// Package compact is the one implementation of /compact. Two things must not
// drift: the full history is saved before the agent is reset, and the
// bootstrap wording is replayed to the model on every later turn.
package compact

import (
	"errors"
	"fmt"
	"strings"

	"github.com/whyiyhw/seek/internal/session"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// ErrEmptySummary: the summariser returned blank text; resetting onto it would
// silently drop the conversation, so every path refuses it.
var ErrEmptySummary = errors.New("compact: summariser returned an empty summary")

// Usable returns ErrEmptySummary for a blank summary.
func Usable(summary string) error {
	if strings.TrimSpace(summary) == "" {
		return ErrEmptySummary
	}
	return nil
}

// History is the slice of the agent this mechanism needs. Both
// *agent.Agent and the TUI's AgentClient satisfy it structurally.
type History interface {
	Messages() []deepseek.Message
	Reset(history []deepseek.Message)
}

// BootstrapUserPrefix and BootstrapAssistantReply open the compacted history;
// the assistant turn keeps the API from seeing two user turns in a row, and
// transcript readers key on its opening.
const (
	BootstrapUserPrefix     = "Here is a summary of our earlier conversation. Continue from this context:\n\n"
	BootstrapAssistantReply = "Understood — I have the context. Ready to continue."
)

// Bootstrap returns the history a compacted agent continues from, a pure
// function of summary (byte-identical); Agent.Reset re-prepends the system
// prompt.
func Bootstrap(summary string) []deepseek.Message {
	return []deepseek.Message{
		{Role: deepseek.RoleUser, Content: BootstrapUserPrefix + summary},
		{Role: deepseek.RoleAssistant, Content: BootstrapAssistantContent()},
	}
}

// Fill stamps the caller's header fields onto the snapshot session before it
// is written; it must not touch Messages. nil is allowed.
type Fill func(*session.Session)

// ForkSnapshot saves the full history under the parent id and returns a forked
// child holding the bootstrap pair. A failed parent save aborts; a failed
// child save returns (child, err). Effort and Goal are copied, since Fork
// drops them.
func withoutLeadingSystem(history []deepseek.Message) []deepseek.Message {
	if len(history) > 0 && history[0].Role == deepseek.RoleSystem {
		return history[1:]
	}
	return history
}

func ForkSnapshot(parent *session.Session, store *session.Store, ag History, summary string, fill Fill, afterFork func(*session.Session)) (*session.Session, error) {
	if parent == nil || store == nil || ag == nil {
		return nil, fmt.Errorf("compact: fork-snapshot needs a session, a store and an agent")
	}
	if err := Usable(summary); err != nil {
		return nil, err
	}
	return forkSnapshot(parent, store, ag, ag.Messages(), Bootstrap(summary), fill, afterFork)
}

// The order is load-bearing: save the full history under the parent id, fork,
// reset the agent, save the child.
func forkSnapshot(parent *session.Session, store *session.Store, ag History, history, next []deepseek.Message, fill Fill, afterFork func(*session.Session)) (*session.Session, error) {
	parent.Messages = history
	if fill != nil {
		fill(parent)
	}
	if err := store.Save(parent); err != nil {
		return nil, fmt.Errorf("compact: save snapshot %s: %w", parent.ID, err)
	}

	child := parent.Fork()
	child.Effort = parent.Effort
	child.Goal = parent.Goal
	if afterFork != nil {
		afterFork(child)
	}

	ag.Reset(next)
	// No system line on disk: the header's SystemPrompt field is its one
	// authority.
	child.Messages = withoutLeadingSystem(ag.Messages())
	if fill != nil {
		fill(child)
	}
	if err := store.Save(child); err != nil {
		return child, fmt.Errorf("compact: save child %s: %w", child.ID, err)
	}
	return child, nil
}

// InPlace keeps live.ID (the client holds it) and moves the full history to an
// archive id. The derived title is pinned before the reset; a failed archive
// save aborts, a failed live save returns (archive, err).
func InPlace(live *session.Session, store *session.Store, ag History, summary string) (*session.Session, error) {
	if live == nil || store == nil || ag == nil {
		return nil, fmt.Errorf("compact: in-place compaction needs a session, a store and an agent")
	}
	if err := Usable(summary); err != nil {
		return nil, err
	}

	return inPlace(live, store, ag, ag.Messages(), Bootstrap(summary))
}

// The order is load-bearing: archive the history, pin a derived title, reset
// the agent, then save live.
func inPlace(live *session.Session, store *session.Store, ag History, history, next []deepseek.Message) (*session.Session, error) {
	live.Messages = history
	archive := live.Archive()
	if err := store.Save(archive); err != nil {
		return nil, fmt.Errorf("compact: save archive %s: %w", archive.ID, err)
	}

	if live.Title == "" {
		live.Title = session.FirstUserTitle(store.Dir(), archive.ID)
	}

	ag.Reset(next)
	live.Messages = withoutLeadingSystem(ag.Messages())
	live.ParentID = archive.ID
	live.Turns, live.ToolCalls, live.Usage = 0, 0, deepseek.Usage{}
	if err := store.Save(live); err != nil {
		return archive, fmt.Errorf("compact: save compacted %s: %w", live.ID, err)
	}
	return archive, nil
}
