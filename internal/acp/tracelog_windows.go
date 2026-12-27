//go:build windows

package acp

import (
	"os"
	"syscall"
)

// openTraceAppend adds FILE_SHARE_DELETE, which Go's open omits, so other
// processes can rotate the log while this handle holds it.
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
