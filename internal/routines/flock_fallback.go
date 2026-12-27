//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package routines

import "os"

// No flock on these platforms: cross-process locking is lost, so concurrent
// ticks could race the same job.
func tryFlockNB(_ *os.File) (bool, error) { return true, nil }

func flockUnlock(_ *os.File) error { return nil }
