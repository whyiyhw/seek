//go:build unix

package fsobserve

import (
	"os"
	"syscall"
)

// Together they are stable for the LIFETIME of a file and change the moment a
// path is backed by a different file — which is what makes them worth carrying
// alongside size and mtime.
func fileIdent(fi os.FileInfo) (dev, ino uint64) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}
	return uint64(st.Dev), uint64(st.Ino)
}
