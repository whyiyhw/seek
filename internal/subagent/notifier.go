package subagent

import (
	"context"
	"strings"

	"github.com/whyiyhw/seek/internal/hooks"
	"github.com/whyiyhw/seek/internal/paths"
	"github.com/whyiyhw/seek/pkg/deepseek"
)

// Notifier is the PrePromptHook that delivers background-subagent terminal
// notices into the parent session (feature-orchestration PRD §4.1 D2).
//
// REGISTRATION CONTRACT: register on the PARENT's hooks Registry only. Child
// subagents share the parent's hook surface through a
// hooks.Registry.CloneWithout(notifier) snapshot (cmd/seek wiring) — a child
// Prompt running this hook would drain the parent's pending notices into the
// wrong transcript.
type Notifier struct {
	mgr *Manager
}

// NewNotifier constructs the delivery hook for mgr's background
// notices. mgr must be the same Manager the parent's `agent` tool
// dispatches to.
func NewNotifier(m *Manager) *Notifier {
	return &Notifier{mgr: m}
}

// Delivery is also the `notified` WRITE point (PRD §4.1 D3/D5): each drained
// notice appends one consumption marker event to subagents.jsonl. The marker
// is what the resume backfill's fold reads to skip already-ingested rows —
// repeated resume never re-injects (幂等).
//
// Marker writes are best-effort with the error swallowed: by the time we get
// here the notice IS delivered (the Prepend below is the delivery), so failing
// the whole Prompt over a marker would trade a delivered notice for nothing.
// The residual risk of a swallowed error is one duplicate delivery on the next
// resume — the same degradation class as runAndFinish's swallowed
// terminal-event writes.
func (n *Notifier) OnPrePrompt(_ context.Context, _ hooks.PrePromptIn) (hooks.PrePromptOut, error) {
	notices := n.mgr.DrainNotices()
	if len(notices) == 0 {
		return hooks.PrePromptOut{}, nil
	}
	var out hooks.PrePromptOut
	for _, nt := range notices {
		out.Prepend = append(out.Prepend, deepseek.Message{
			Role:    deepseek.RoleUser,
			Content: "<context>\n" + strings.TrimSpace(nt.Summary) + "\n</context>",
		})
		_ = n.mgr.markNotified(nt.SubSid)
	}
	return out, nil
}

// Called ONLY from OnPrePrompt: the marker means "ingested into the parent
// transcript", which is a property of Prepend delivery, not of enqueueing.
func (m *Manager) markNotified(subSid string) error {
	indexPath, err := paths.SubagentsIndex(m.opts.ProjectAbsPath)
	if err != nil {
		return err
	}
	return appendEvent(indexPath, event{Kind: "notified", SubSid: subSid})
}

// Compile-time assertion: Notifier is registrable as a PrePromptHook.
var _ hooks.PrePromptHook = (*Notifier)(nil)
