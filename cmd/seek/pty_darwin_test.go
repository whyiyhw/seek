//go:build darwin

package main

// pty_darwin_test.go holds the macOS half of openPTY (the Linux dialect
// lives in pty_linux_test.go). Seam: pty_unix_test.go opens the master
// and drives the child; only the unlock/name dance differs per platform.

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// openPTY returns the master and slave ends of a fresh pseudo-terminal.
func openPTY() (master, slave *os.File, err error) {
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	fd := int(m.Fd())
	ok := false
	defer func() {
		if !ok {
			_ = m.Close()
		}
	}()

	// macOS: grant + unlock, then read the slave's device name out of
	// TIOCPTYGNAME (a char* buffer, hence the raw ioctl).
	if err = unix.IoctlSetPointerInt(fd, unix.TIOCPTYGRANT, 0); err != nil {
		return nil, nil, fmt.Errorf("pty grant: %w", err)
	}
	if err = unix.IoctlSetPointerInt(fd, unix.TIOCPTYUNLK, 0); err != nil {
		return nil, nil, fmt.Errorf("pty unlock: %w", err)
	}
	var name [128]byte
	if _, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(unix.TIOCPTYGNAME), uintptr(unsafe.Pointer(&name[0]))); e != 0 {
		return nil, nil, fmt.Errorf("pty name: %w", e)
	}
	n := 0
	for n < len(name) && name[n] != 0 {
		n++
	}
	s, err := os.OpenFile(string(name[:n]), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	// A 0x0 pty makes bubbletea's first frame degenerate (it renders
	// against the reported winsize), so the placeholder never paints.
	// 24x80 is the conventional floor the eval driver uses too.
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80}); err != nil {
		_ = s.Close()
		return nil, nil, fmt.Errorf("pty winsize: %w", err)
	}
	ok = true
	return m, s, nil
}
