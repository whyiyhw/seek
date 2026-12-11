//go:build windows

package atomicfile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// errSharingViolation is ERROR_SHARING_VIOLATION (32); package syscall
// does not export it.
const errSharingViolation syscall.Errno = 32

// MoveFileEx(REPLACE_EXISTING) fails with ACCESS_DENIED while another
// process holds the target open without FILE_SHARE_DELETE (every plain
// os.Open does) or has its own rename onto it in flight, and an open
// can hit a sharing violation mid-rename. All clear in milliseconds, so
// both sides retry within retryBound (cmd/go's robustio, same codes).
func transientErr(err error, notFound bool) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case syscall.ERROR_ACCESS_DENIED, errSharingViolation:
		return true
	case syscall.ERROR_FILE_NOT_FOUND:
		return notFound
	}
	return false
}

// rename retries FILE_NOT_FOUND too: the source is our own just-closed
// temp, so a not-found is spurious by construction.
//
// Renames onto the same target from one process are serialised first:
// in-process writers would otherwise only contend with each other, and
// under load a writer can lose every retry for the whole bound (seen on
// a busy CI runner with 16 goroutines on one file). Cross-process
// contention is left to the bounded retry.
func rename(oldpath, newpath string) error {
	mu := renameLock(newpath)
	mu.Lock()
	defer mu.Unlock()
	return retry(retryBound, func(err error) bool { return transientErr(err, true) },
		func() error { return os.Rename(oldpath, newpath) })
}

// renameLocks maps a cleaned absolute target path to its *sync.Mutex.
// Entries are never removed: one per distinct file this process
// replaces, a small fixed set (manifests, transcripts, configs).
var renameLocks sync.Map

func renameLock(path string) *sync.Mutex {
	key := filepath.Clean(path)
	if abs, err := filepath.Abs(key); err == nil {
		key = abs
	}
	mu, _ := renameLocks.LoadOrStore(key, new(sync.Mutex))
	return mu.(*sync.Mutex)
}

// readFile does NOT retry FILE_NOT_FOUND: the file may genuinely be
// absent, and callers treat that as "fresh".
func readFile(path string) ([]byte, error) {
	var data []byte
	err := retry(retryBound, func(err error) bool { return transientErr(err, false) },
		func() (err error) {
			data, err = readShared(path)
			return err
		})
	return data, err
}

// readShared is os.ReadFile, but opened with FILE_SHARE_DELETE so the
// reader itself does not block a writer's rename onto path.
func readShared(path string) ([]byte, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING,
		syscall.FILE_ATTRIBUTE_NORMAL|syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	return io.ReadAll(f)
}
