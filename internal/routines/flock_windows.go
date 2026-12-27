//go:build windows

package routines

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// The lock is keyed by handle, so unlock must use the same one.
func tryFlockNB(f *os.File) (bool, error) {
	var ol windows.Overlapped
	err := windows.LockFileEx(
		windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0,          // reserved
		0xFFFFFFFF, // nNumberOfBytesToLockLow — entire file
		0xFFFFFFFF, // nNumberOfBytesToLockHigh
		&ol,
	)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return false, err
}

// flockUnlock releases the lock without closing the handle.
// Matches Unix flockUnlock so the higher-level FileLock.Close
// path is platform-uniform.
func flockUnlock(f *os.File) error {
	var ol windows.Overlapped
	return windows.UnlockFileEx(
		windows.Handle(f.Fd()),
		0,
		0xFFFFFFFF,
		0xFFFFFFFF,
		&ol,
	)
}
