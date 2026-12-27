//go:build windows

package bash

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

// useRawCmdLine hands cmd.exe the command line built by cmdExeCmdLine
// instead of the escaped Args join, for the plain cmd.exe /C <command>
// shape (sandbox.Argv is the identity on Windows). The rest of the
// argv stays intact; only Args is emptied, as os/exec documents for
// SysProcAttr.CmdLine.
func useRawCmdLine(cmd *exec.Cmd, shellArgs []string) {
	if len(shellArgs) != 2 || shellArgs[0] != "/C" {
		return
	}
	cmd.Args = nil
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = cmdExeCmdLine(shellArgs[1])
}

// detachStdin is a no-op on Windows. The controlling-terminal problem
// described in bash_unix.go is Unix-specific; Windows console handles
// and process groups have different semantics.
func detachStdin(cmd *exec.Cmd) {}

// killProcessGroup terminates the process and its entire child tree.
// Windows has no Unix-style process groups / signals, so we shell out to
// taskkill /T (tree) /F (force) /PID. This walks the parent→child
// relationship from cmd's PID, so cmd.exe and everything it spawned go
// down together — the equivalent of the Unix /proc-walk + SIGKILL.
//
// Why taskkill and not a Job Object: a Job Object is more elegant
// (KILL_ON_JOB_CLOSE handles teardown atomically) but must be created and
// assigned at launch time and threaded through to the kill site, which
// this `killProcessGroup(cmd)` signature can't carry. taskkill needs only
// the PID, which is stable here — the bg wait goroutine hasn't reaped the
// process yet when Kill fires (PRD feature-bash-monitor §8). HideWindow
// keeps taskkill from flashing a console in the user's TUI.
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = kill.Run()
}

// cmdExe is the full path of the shell: PATH can hold a folder of the project,
// and a cmd.exe in there would run every command, the unasked ones included.
func cmdExe() string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return "cmd.exe"
	}
	return filepath.Join(dir, "cmd.exe")
}
