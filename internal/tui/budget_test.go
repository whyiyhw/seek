package tui

import (
	"strings"
	"testing"

	"github.com/whyiyhw/seek/internal/i18n"
	"github.com/whyiyhw/seek/pkg/agent"
)

// budget_test.go pins the TUI's planned-stop notice (Config.MaxTotalTokens /
// MaxWallClock): an AgentEnd whose Finish names a round-level bound appends
// one muted history line after the turn footer, so a user looking at a
// paused conversation knows why it stopped. Any other finish adds nothing.

func TestApplyAgentEvent_AgentEndBudgetNotice(t *testing.T) {
	cases := []struct {
		name   string
		finish string
		key    string // i18n key the notice must render, "" = no notice
	}{
		{"token budget", agent.FinishTokenBudget, "view.budget.token"},
		{"wall clock", agent.FinishWallClock, "view.budget.wallclock"},
		{"max turns", agent.FinishMaxTurns, "view.budget.maxturns"},
		{"normal stop", "stop", ""},
		{"max_tokens", "max_tokens", ""},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := testModel().BuildPtr()
			cmds := m.applyAgentEvent(agent.AgentEnd{Finish: tc.finish})
			// Footer always comes first (the turn-boundary checkpoint).
			var lines []string
			for _, c := range cmds {
				lines = append(lines, cmdLines(t, c)...)
			}
			if len(lines) == 0 {
				t.Fatal("AgentEnd appended no footer")
			}
			if !strings.Contains(stripANSI(lines[0]), "┈ turn") {
				t.Errorf("first line = %q, want the turn footer", lines[0])
			}
			if tc.key == "" {
				if len(lines) != 1 {
					t.Errorf("finish %q: %d lines, want footer only: %q", tc.finish, len(lines), lines)
				}
				return
			}
			if len(lines) != 2 {
				t.Fatalf("finish %q: %d lines, want footer + notice: %q", tc.finish, len(lines), lines)
			}
			if got, want := stripANSI(lines[1]), i18n.T(tc.key); got != want {
				t.Errorf("notice = %q, want %q (i18n %s)", got, want, tc.key)
			}
		})
	}
}
