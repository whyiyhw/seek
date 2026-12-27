//go:build windows

package main

import "testing"

func TestAskToolsMount_TUILaneHasBoth(t *testing.T) {
	t.Skip("no pty on windows: the TUI lane's mount set is covered by TestMountsAskTools_LaneMatrix")
}
