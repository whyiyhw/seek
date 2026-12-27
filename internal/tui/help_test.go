package tui

import (
	"reflect"
	"runtime"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func cmdName(c tea.Cmd) string {
	if c == nil {
		return "<nil>"
	}
	fn := runtime.FuncForPC(reflect.ValueOf(c).Pointer())
	if fn == nil {
		return "<anonymous>"
	}
	return fn.Name()
}

// isQuit reports whether c is the tea.Quit sentinel (or its batched
// equivalent). Used to assert that handleKey returns the quit cmd.
func isQuit(c tea.Cmd) bool {
	if c == nil {
		return false
	}
	return reflect.ValueOf(c).Pointer() == reflect.ValueOf(tea.Quit).Pointer()
}

func TestHelpOverlay_CtrlCQuits(t *testing.T) {
	t.Parallel()

	m := testModel().WithCustomState(func(m *Model) {
		m.helpOverlayOpen = true
		m.helpContent = "(rendered help)"
	}).Build()

	out, cmd := m.handleKey(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	final := out.(Model)

	if !isQuit(cmd) {
		t.Errorf("Ctrl+C while help overlay open must return tea.Quit, got %s",
			cmdName(cmd))
	}
	_ = final
}

func TestHelpOverlay_OtherKeysDismiss(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"Esc", tea.KeyPressMsg{Code: tea.KeyEsc}},
		{"Enter", tea.KeyPressMsg{Code: tea.KeyEnter}},
		{"q", tea.KeyPressMsg{Text: "q"}},
		{"random rune", tea.KeyPressMsg{Text: "x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := testModel().WithCustomState(func(m *Model) {
				m.helpOverlayOpen = true
				m.helpContent = "(rendered help)"
			}).Build()

			out, cmd := m.handleKey(tc.key)
			final := out.(Model)

			if isQuit(cmd) {
				t.Errorf("%s should NOT quit while help is open, only Ctrl+C does", tc.name)
			}
			if final.helpOverlayOpen {
				t.Errorf("%s should dismiss the overlay, got helpOverlayOpen=true", tc.name)
			}
			if final.helpContent != "" {
				t.Errorf("%s should clear helpContent, got %q", tc.name, final.helpContent)
			}
		})
	}
}
