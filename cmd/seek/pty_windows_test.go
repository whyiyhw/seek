//go:build windows

package main

// pty_windows_test.go: Windows has no POSIX pty, so the TUI-lane mount
// assertion cannot be driven there. Skipping loudly beats a fake fixture —
// the decision function itself is pinned cross-platform in
// asktools_mount_test.go's lane matrix.

import "testing"

func TestAskToolsMount_TUILaneHasBoth(t *testing.T) {
	t.Skip("no pty on windows: the TUI lane's mount set is covered by TestMountsAskTools_LaneMatrix")
}
