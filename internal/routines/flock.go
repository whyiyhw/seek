package routines

import (
	"errors"
	"os"
	"path/filepath"
)

// Advisory cross-process lock. Close is nil-safe. Lock files are never
// deleted.
type FileLock struct {
	f *os.File
}

// ErrLockHeld is returned by TryLock when another process holds
// the lock. Distinguished from generic I/O errors so callers can
// surface "skip silently" vs "actual problem to log".
var ErrLockHeld = errors.New("routines: file lock held by another process")

// Returns (nil, false, nil) when the lock is held elsewhere; on true the
// caller must Close. The file is never truncated.
func TryLock(path string) (*FileLock, bool, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, false, err
	}
	ok, err := tryFlockNB(f)
	if err != nil {
		_ = f.Close()
		return nil, false, err
	}
	if !ok {
		_ = f.Close()
		return nil, false, nil
	}
	return &FileLock{f: f}, true, nil
}

// Close releases the lock and closes the underlying fd.
// Nil-receiver safe so defer chains work after a missed
// acquire.
func (l *FileLock) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	_ = flockUnlock(l.f)
	err := l.f.Close()
	l.f = nil
	return err
}
