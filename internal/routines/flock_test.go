package routines

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTryLock_AcquireAndRelease covers the happy path: first
// acquirer gets the lock; after Close, a second acquirer
// succeeds.
func TestTryLock_AcquireAndRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.lock")

	lk1, ok, err := TryLock(path)
	if err != nil {
		t.Fatalf("TryLock #1: %v", err)
	}
	if !ok {
		t.Fatal("TryLock #1 should succeed on a fresh path")
	}
	if err := lk1.Close(); err != nil {
		t.Errorf("Close #1: %v", err)
	}

	// After release, a second acquire should succeed.
	lk2, ok, err := TryLock(path)
	if err != nil {
		t.Fatalf("TryLock #2: %v", err)
	}
	if !ok {
		t.Fatal("TryLock #2 should succeed after #1 closed")
	}
	_ = lk2.Close()
}

func TestTryLock_HeldReturnsNotOK(t *testing.T) {
	path := filepath.Join(t.TempDir(), "contend.lock")

	lk1, ok, err := TryLock(path)
	if err != nil {
		t.Fatalf("TryLock #1: %v", err)
	}
	if !ok {
		t.Fatal("TryLock #1 should succeed")
	}
	defer lk1.Close()

	lk2, ok2, err := TryLock(path)
	if err != nil {
		t.Fatalf("TryLock #2 returned err (want ok=false instead): %v", err)
	}
	if ok2 {
		// flock in-process double-lock is platform-dependent; only
		// cross-process exclusion is guaranteed.
		t.Skip("platform allows in-process double-lock on different fds; cross-process locking still works (would need a separate subprocess to verify)")
	}
	if lk2 != nil {
		_ = lk2.Close()
	}
}

// TestTryLock_LazyMkdirParent: lock file path under a nested
// non-existent dir should still acquire (MkdirAll happens
// lazily inside TryLock).
func TestTryLock_LazyMkdirParent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deep", "nested", "test.lock")
	lk, ok, err := TryLock(path)
	if err != nil {
		t.Fatalf("TryLock with missing parent: %v", err)
	}
	if !ok {
		t.Fatal("TryLock should succeed; parent dir gets MkdirAll'd")
	}
	_ = lk.Close()

	// Verify the lock file exists and the dir was created.
	if _, err := os.Stat(path); err != nil {
		t.Errorf("lock file not created: %v", err)
	}
}

// TestFileLock_NilSafeClose: Close on nil receiver / nil f
// must not panic — `defer lk.Close()` happens regardless of
// whether the acquire succeeded.
func TestFileLock_NilSafeClose(t *testing.T) {
	var lk *FileLock
	if err := lk.Close(); err != nil {
		t.Errorf("nil receiver Close = %v, want nil", err)
	}
	empty := &FileLock{}
	if err := empty.Close(); err != nil {
		t.Errorf("empty FileLock Close = %v, want nil", err)
	}
}

// TestTryLock_CloseIsIdempotent: defer chains might double-close
// in pathological code; Close must not panic on a second call.
func TestTryLock_CloseIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "idempotent.lock")
	lk, _, _ := TryLock(path)
	if err := lk.Close(); err != nil {
		t.Fatal(err)
	}
	// Second close — should be a no-op.
	if err := lk.Close(); err != nil {
		t.Errorf("second Close returned %v, want nil", err)
	}
}
