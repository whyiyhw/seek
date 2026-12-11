//go:build windows

package atomicfile

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A plain os.Open (no FILE_SHARE_DELETE) on the target makes the
// rename fail with ACCESS_DENIED until it is closed: Write must ride
// that out, and ReadFile readers must not cause it.
func TestWrite_WindowsTargetHeldOpenBriefly(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "manifest.json")
	if err := Write(p, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(200*time.Millisecond, func() { f.Close() })
	if err := Write(p, []byte("v2"), 0o644); err != nil {
		t.Fatalf("Write while target briefly held: %v", err)
	}
	if got, _ := ReadFile(p); string(got) != "v2" {
		t.Fatalf("got %q, want v2", got)
	}
	assertNoTemps(t, dir)
}

// Held for longer than the bound: the error surfaces (no hang), the
// target keeps its old bytes and the temp is cleaned up.
func TestWrite_WindowsTargetHeldPastBoundErrors(t *testing.T) {
	old := retryBound
	retryBound = 300 * time.Millisecond
	t.Cleanup(func() { retryBound = old })
	dir := t.TempDir()
	p := filepath.Join(dir, "manifest.json")
	if err := Write(p, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	err = Write(p, []byte("v2"), 0o644)
	d := time.Since(start)
	f.Close()
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		t.Fatalf("err = %v, want ACCESS_DENIED after the bound", err)
	}
	if d > 5*time.Second {
		t.Errorf("took %v, bound is %v", d, retryBound)
	}
	if got, _ := os.ReadFile(p); string(got) != "v1" {
		t.Fatalf("target changed on failed write: %q", got)
	}
	assertNoTemps(t, dir)
}

// ReadFile holds its handle with FILE_SHARE_DELETE, so a reader does
// not block a rename onto the file (os.Open, above, does).
func TestReadFile_WindowsDoesNotBlockRename(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a")
	if err := Write(p, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(syscall.StringToUTF16Ptr(p), syscall.GENERIC_READ,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(h)
	if err := os.Rename(p, p+".moved"); err != nil {
		t.Fatalf("rename of a FILE_SHARE_DELETE-held file: %v", err)
	}
}
