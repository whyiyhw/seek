package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/whyiyhw/seek/internal/askuser"
	"github.com/whyiyhw/seek/internal/hooks"
)

// Caps the question text in hooks.NotificationEvent.Title, which reaches the
// hook process as the SEEK_NOTIFY_TITLE env var.
const notifyTitleMax = 120

// A Cmd, not a synchronous call: a shell `notification` hook can block for its
// timeout and would freeze the picker. nil registry → nil Cmd.
func askUserNotificationCmd(hreg *hooks.Registry, question string) tea.Cmd {
	if hreg == nil {
		return nil
	}
	title := truncateOneLine(question, notifyTitleMax)
	return func() tea.Msg {
		// context.Background: the notification is a standalone fact
		// ("a picker appeared"), not part of the turn that spawned it.
		hreg.NotifyNotification(context.Background(), hooks.NotificationEvent{
			Kind:  "ask_user",
			Title: title,
		})
		return nil
	}
}

// batchNotificationTitle renders the Notification title for a v2 ask_user
// batch: the first question — what the user is answering right now, which is
// what a hook author wants to key on — plus a "(1/N)" suffix when the batch
// has more, so a hook can tell 1-of-1 from 1-of-4 (update.go's wiring comment
// promises exactly this).
func batchNotificationTitle(b askuser.Batch) string {
	if len(b.Questions) == 0 {
		return "ask_user"
	}
	title := b.Questions[0].Question
	if len(b.Questions) > 1 {
		title = fmt.Sprintf("%s (1/%d)", title, len(b.Questions))
	}
	return title
}
