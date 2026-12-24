//go:build !windows

package worldadapter

import (
	"os"
	"syscall"
)

// hasMultipleLinksPath reports whether the file at path has more than one hard
// link. Any inspection error fails closed (treated as a link violation): an
// unverifiable link count must not let a hard-linked envelope be skipped.
func hasMultipleLinksPath(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return true
	}
	return nlinkMulti(info)
}

// hasMultipleLinksFile inspects the already-opened file descriptor's link count
// (no path re-resolution, so a path swap cannot defeat the check).
func hasMultipleLinksFile(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return true
	}
	return nlinkMulti(info)
}

func nlinkMulti(info os.FileInfo) bool {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Nlink > 1
	}
	return true // unknown stat type: fail closed
}
