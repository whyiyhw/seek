// Package atomicfile is write-temp-then-rename for files several processes
// write. Temp names are unique, since a shared one interleaves writers;
// readers racing writers use ReadFile. It does not serialise
// read-modify-write. See docs/pitfalls/filesystem/.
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
	if err = rename(tmp, path); err != nil {
		return fmt.Errorf("atomicfile: rename onto %s: %w", path, err)
	}
	return nil
}

// ReadFile is os.ReadFile for files other processes replace via Write:
// on Windows it opens with FILE_SHARE_DELETE (the read does not block a
// writer's rename) and retries transient sharing errors for a bounded
// time. A missing file is reported at once (os.ErrNotExist).
func ReadFile(path string) ([]byte, error) { return readFile(path) }
