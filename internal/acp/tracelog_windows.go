//go:build windows

package acp

import (
	"os"
	"syscall"
)

// openTraceAppend is os.OpenFile(O_CREATE|O_WRONLY|O_APPEND) plus
// FILE_SHARE_DELETE. Go's open omits that share mode, and then no other
// `seek acp` can rename (rotate) the log while this one holds it; with
// it, the rename succeeds and this handle keeps appending to the
// renamed file, as an open fd does on POSIX. Access mask mirrors
// syscall.Open's O_APPEND case (append-only: every write lands at EOF).
func openTraceAppend(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	const fileWriteEA = 0x10 // FILE_WRITE_EA, unexported in syscall
	h, err := syscall.CreateFile(p,
		syscall.FILE_APPEND_DATA|syscall.FILE_WRITE_ATTRIBUTES|fileWriteEA|syscall.STANDARD_RIGHTS_WRITE|syscall.SYNCHRONIZE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}
