//go:build darwin

package taskproc

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// Darwin process states (sys/proc.h). SIDL (being created) and SZOMB
// (exiting, waiting for its parent) are both "not running work any more";
// only SZOMB is a zombie in the sense seek reports.
const (
	stateSZomb = 5
	stateSIdl  = 1
)

// Reads sysctl kern.proc.pid because kill(pid, 0) cannot tell a zombie from a
// live process, and darwin has no /proc.
func ProbePID(pid int) Probe {
	if pid <= 0 {
		return ProbeGone
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return ProbeGone
	}
	switch kp.Proc.P_stat {
	case stateSZomb:
		return ProbeZombie
	case stateSIdl:
		return ProbeZombie
	}
	return ProbeAlive
}

// SignalGroup delivers sig to the wrapper's process group, falling back
// to the bare pid. The wrapper is a setsid leader, so -pid is the group.
func SignalGroup(pid int, sig syscall.Signal) error {
	if pid <= 0 {
		return syscall.ESRCH
	}
	if err := syscall.Kill(-pid, sig); err == nil {
		return nil
	}
	return syscall.Kill(pid, sig)
}
