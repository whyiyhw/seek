//go:build linux

package main

// pty_linux_test.go holds the Linux half of openPTY (the macOS dialect
// lives in pty_darwin_test.go). Seam: pty_unix_test.go opens the master
// and drives the child; only the unlock/name dance differs per platform.

import (
	"fmt"
	"os"
	"syscall"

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

	// Linux: unlock with TIOCSPTLCK (int* 0), read the index with
	// TIOCGPTN, then build /dev/pts/N.
	if err = unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return nil, nil, fmt.Errorf("pty unlock: %w", err)
	}
	n, gerr := unix.IoctlGetUint32(fd, unix.TIOCGPTN)
	if gerr != nil {
		return nil, nil, fmt.Errorf("pty number: %w", gerr)
	}
	s, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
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
