//go:build !windows

package atomicfile

import "os"

// POSIX rename(2) replaces a target that others hold open, and opens
// never hit sharing violations: no retry needed.
func rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }

func readFile(path string) ([]byte, error) { return os.ReadFile(path) }
