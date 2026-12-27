//go:build windows

package taskproc

import (
	"os/exec"
	"strconv"
	"syscall"
)

const (
	processQueryLimitedInformation = 0x1000
	stillActive                    = 259
)

// syscall.Signal(0) does not work on Windows (Process.Signal rejects all but
// Kill/Interrupt), so a signal probe would report every running task as gone.
func ProbePID(pid int) Probe {
	if pid <= 0 {
		return ProbeGone
	}
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return ProbeGone
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return ProbeAlive // opened but unreadable: treat as alive
	}
	if code == stillActive {
		return ProbeAlive
	}
	return ProbeGone
}

// Windows has no process-group signals, so SIGTERM and SIGKILL both become a
// forced tree kill; there is no graceful half.
func SignalGroup(pid int, _ syscall.Signal) error {
	if pid <= 0 {
		return syscall.ESRCH
	}
	kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return kill.Run()
}
