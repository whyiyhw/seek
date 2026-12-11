// Package atomicfile is the one write-temp-then-rename body for state
// files that several seek processes may write at once (memory, session
// transcripts, config, checkpoint indexes, trust store, caches).
//
// The temp file gets a UNIQUE name in the target's directory
// (os.CreateTemp, "<base>.*.tmp"). A fixed "<path>.tmp" is atomic only
// against crashes: two processes staging into the same tmp interleave
// their bytes and the rename publishes the mix — observed as a
// manifest.json with an extra trailing "}" (docs/pitfalls/filesystem/,
// "A fixed <path>.tmp is crash-atomic but not writer-atomic"). A
// unique temp makes each rename publish one writer's complete bytes.
//
// What this does NOT give: read-modify-write serialisation. Two
// processes that each load, mutate and Write still race as last
// writer wins — callers needing merge semantics must lock.
//
// Stdlib only, no in-module imports (kernel leaf, see
// scripts/kernel-packages.txt).
package atomicfile

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// TempSuffix ends every staging file's name. Directory scanners that
// must ignore in-flight writes can match on it.
const TempSuffix = ".tmp"

// Write atomically replaces path with data at mode perm. The parent
// directory must exist.
func Write(path string, data []byte, perm os.FileMode) error {
	return WriteFunc(path, perm, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// WriteFunc atomically replaces path with whatever fill writes, at
// mode perm. fill streams into a uniquely named temp file in path's
// directory; the temp is synced, closed and renamed over path. On any
// error (fill included) the temp is removed and path is untouched.
func WriteFunc(path string, perm os.FileMode, fill func(io.Writer) error) (err error) {
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	f, err := os.CreateTemp(dir, base+".*"+TempSuffix)
	if err != nil {
		return fmt.Errorf("atomicfile: create temp for %s: %w", path, err)
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	// CreateTemp opens at 0600; widen/narrow to what the caller asked.
	if err = f.Chmod(perm); err != nil {
		return fmt.Errorf("atomicfile: chmod temp for %s: %w", path, err)
	}
	if err = fill(f); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return fmt.Errorf("atomicfile: sync temp for %s: %w", path, err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("atomicfile: close temp for %s: %w", path, err)
	}
	if err = os.Rename(tmp, path); err != nil {
		return fmt.Errorf("atomicfile: rename onto %s: %w", path, err)
	}
	return nil
}
