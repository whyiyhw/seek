package guards

import (
	"reflect"
	"testing"
)

// Mid-turn compaction (pkg/agent/midturn.go) blocks the round on a
// CompactStart/CompactCommit handshake that only a lane answering those
// events can complete. It is armed through a setter, not a Config field,
// precisely so a lane that copies Config cannot arm it by accident — and
// this guard keeps the setter's callers to the shared helper
// (cmd/seek/compact_midturn.go:armLaneMidTurnCompact) and the helper's
// callers to the lanes that answer the handshake
// (docs/design/midturn-compact.md §3.1): ACP, print/json and the TUI (the
// latter's two call sites are both inside run(): the TUI entry and
// RebuildAgent). A new lane arms it by answering all three events first,
// then widening this list.
func TestGuardMidTurnCompactArmedOnlyByHandshakeLanes(t *testing.T) {
	root := repoRoot(t)
	dirs := []string{"cmd", "internal", "pkg"}
	for _, c := range []struct {
		name string
		want []string
	}{
		{"SetMidTurnCompact", []string{"cmd/seek/compact_midturn.go:armLaneMidTurnCompact"}},
		{"armLaneMidTurnCompact", []string{
			"cmd/seek/acp_compact.go:armMidTurnCompact",
			"cmd/seek/main.go:run",     // TUI entry (armLaneMidTurnCompact before tui.Run)
			"cmd/seek/main.go:run",     // TUI RebuildAgent closure (/new, /reset)
			"cmd/seek/main.go:runJSON", // print/json: json lane
			"cmd/seek/main.go:runPrint",
		}},
	} {
		got, err := CallSites(root, dirs, c.name)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s production call sites = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestGuardCallSites_FixtureCatchesExtraCaller(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"go.mod":      "module example.com/x\n\ngo 1.22\n",
		"a/a.go":      "package a\n\nfunc ok(x interface{ SetMidTurnCompact() }) { x.SetMidTurnCompact() }\n\nfunc sneaky(x interface{ SetMidTurnCompact() }) { x.SetMidTurnCompact() }\n\nvar _ = func() int { SetMidTurnCompact(); return 0 }()\n\nfunc SetMidTurnCompact() {}\n",
		"a/a_test.go": "package a\n\nfunc testOnly(x interface{ SetMidTurnCompact() }) { x.SetMidTurnCompact() }\n",
	})
	got, err := CallSites(root, []string{"a"}, "SetMidTurnCompact")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a/a.go:-", "a/a.go:ok", "a/a.go:sneaky"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CallSites = %v, want %v (test files excluded)", got, want)
	}
}
