//go:build windows

package bash

import (
	"os/exec"
	"testing"
)

// The CI box that found this: os/exec joins Args with CommandLineToArgvW
// quoting (`\"`), which cmd.exe reads literally — a quoted native path in
// a redirect never reached the file.
func TestCmdExeCmdLine_KeepsEmbeddedQuotesRaw(t *testing.T) {
	command := `echo deny-e2e-ran-3 > "C:\Users\runneradmin\AppData\Local\Temp\t\001\deny-e2e-ran-3"`
	want := `cmd.exe /S /C "` + command + `"`
	if got := cmdExeCmdLine(command); got != want {
		t.Fatalf("cmdExeCmdLine = %q, want %q", got, want)
	}
}

func TestUseRawCmdLine_SetsCmdLineAndClearsArgs(t *testing.T) {
	command := `echo ran > "C:\dir\f"`
	cmd := exec.Command("cmd.exe", "/C", command)
	useRawCmdLine(cmd, []string{"/C", command})
	if len(cmd.Args) != 0 {
		t.Errorf("Args = %q, want empty (SysProcAttr.CmdLine carries the line)", cmd.Args)
	}
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CmdLine != `cmd.exe /S /C "`+command+`"` {
		t.Fatalf("SysProcAttr.CmdLine = %+v", cmd.SysProcAttr)
	}
}

// Shape guard: a future non-/C argv must be left to os/exec's own join
// rather than be pasted into the /S /C template.
func TestUseRawCmdLine_LeavesOtherShapesAlone(t *testing.T) {
	cmd := exec.Command("cmd.exe", "/K", "echo hi")
	useRawCmdLine(cmd, []string{"/K", "echo hi"})
	if len(cmd.Args) == 0 || cmd.SysProcAttr != nil {
		t.Fatalf("non-/C argv was rewritten: Args=%q SysProcAttr=%+v", cmd.Args, cmd.SysProcAttr)
	}
}
