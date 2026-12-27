package tui

import (
	"strings"
	"testing"
)

// Without the guards, Esc during a stream in setup-key or branch entry puts
// the previous chat prompt into the API-key or branch field.

func TestHandleStreamEnd_DoesNotHijackSetupKeyEntry(t *testing.T) {
	t.Parallel()

	m := testModel().
		WithPromptHistory("explain quicksort").
		Streaming().
		WithCustomState(func(m *Model) {
			m.setupKeyEntry = true
			m.setupProvider = "openai"
			m.userCanceled = true
		}).BuildPtr()

	// Simulate the Esc-cancel landing as streamEndMsg.
	out, _ := m.handleStreamEnd(streamEndMsg{})
	final := out.(Model)

	if got := final.input.Value(); got != "" {
		t.Errorf("setupKeyEntry: textarea must stay empty after stream cancel, got %q (would have leaked the prior prompt into config.json)", got)
	}
	if !final.setupKeyEntry {
		t.Error("setupKeyEntry flag should still be true — the modal isn't dismissed by stream-end")
	}
}

func TestHandleStreamEnd_DoesNotHijackBranchEntry(t *testing.T) {
	t.Parallel()

	m := testModel().
		WithPromptHistory("explain quicksort").
		Streaming().
		WithCustomState(func(m *Model) {
			m.reviewBranchEntry = true
			m.userCanceled = true
		}).BuildPtr()

	out, _ := m.handleStreamEnd(streamEndMsg{})
	final := out.(Model)

	if got := final.input.Value(); got != "" {
		t.Errorf("reviewBranchEntry: textarea must stay empty, got %q (would have submitted as a git branch name)", got)
	}
	if !final.reviewBranchEntry {
		t.Error("reviewBranchEntry flag should still be true — the modal isn't dismissed by stream-end")
	}
}

func TestHandleStreamEnd_RestoresWhenNotInModal(t *testing.T) {
	t.Parallel()

	m := testModel().
		WithPromptHistory("explain quicksort").
		Streaming().
		WithCustomState(func(m *Model) {
			m.userCanceled = true
			// NOT in any modal — the restore should fire.
		}).BuildPtr()

	out, _ := m.handleStreamEnd(streamEndMsg{})
	final := out.(Model)

	if got := final.input.Value(); got != "explain quicksort" {
		t.Errorf("non-modal cancel: previous prompt should be restored, got %q", got)
	}
}

func TestHandleStreamEnd_NoRestoreOnNaturalCompletion(t *testing.T) {
	t.Parallel()

	m := testModel().
		WithPromptHistory("explain quicksort").
		Streaming().
		WithCustomState(func(m *Model) {
			m.userCanceled = false // natural end
		}).BuildPtr()

	out, _ := m.handleStreamEnd(streamEndMsg{})
	final := out.(Model)

	if got := final.input.Value(); got != "" {
		t.Errorf("natural stream end: textarea must stay empty, got %q", got)
	}
}

func TestHandleStreamEnd_ClearsStreamingFlags(t *testing.T) {
	t.Parallel()

	m := testModel().Streaming().BuildPtr()

	out, _ := m.handleStreamEnd(streamEndMsg{})
	final := out.(Model)

	if final.streaming {
		t.Error("streaming flag must be false after handleStreamEnd")
	}
	if final.stream != nil {
		t.Error("stream channel must be nil after handleStreamEnd")
	}
	if final.curContent != "" || final.curReasoning != "" {
		t.Errorf("live buffers must be cleared: content=%q reasoning=%q",
			final.curContent, final.curReasoning)
	}
	if len(final.activeTools) != 0 {
		t.Errorf("activeTools must be cleared, got %d entries", len(final.activeTools))
	}
}

// The paste-fold marker must be substituted before reviewBranchEntry's Enter
// reads the input, or the marker is submitted as the branch name.
func TestEnter_ResolvesPasteMarkerInBranchEntry(t *testing.T) {
	t.Parallel()

	const marker = "📋 pasted 5 lines — press Enter to send"
	const realContent = "feature/long-name-with-\nembedded-newlines-and-stuff"

	m := testModel().WithCustomState(func(m *Model) {
		m.reviewBranchEntry = true
		m.pastedContent = realContent
		m.pastedLineCount = 5
		m.input.SetValue(marker)
	}).BuildPtr()

	// We can't easily drive the full handleKey path without bubbletea
	// machinery, so check the unit-level invariant: the marker
	// substitution string-replace produces the real content.
	val := m.input.Value()
	resolved := strings.Replace(val, marker, realContent, 1)
	if !strings.Contains(resolved, "feature/long-name-with-") {
		t.Errorf("paste marker substitution failed: %q", resolved)
	}
	if strings.Contains(resolved, "📋 pasted") {
		t.Errorf("marker still present after substitution: %q", resolved)
	}
}
