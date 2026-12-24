//go:build windows

package worldadapter

import (
	"os"
	"syscall"
)

// fileFlagOpenReparsePoint inspects a reparse point itself instead of following it.
const fileFlagOpenReparsePoint = 0x00200000

// hasMultipleLinksPath reports whether the file at path has more than one hard
// link. Any inspection error fails closed (treated as a link violation): an
// unverifiable link count must not let a hard-linked envelope be skipped.
func hasMultipleLinksPath(path string) bool {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return true
	}
	h, err := syscall.CreateFile(p, 0, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|fileFlagOpenReparsePoint, 0)
	if err != nil {
		return true
	}
	defer syscall.CloseHandle(h)
	return linkCountMulti(h)
}

// hasMultipleLinksFile inspects the link count of the already-opened file
// handle (no path re-resolution, so a path swap cannot defeat the check).
func hasMultipleLinksFile(f *os.File) bool {
	return linkCountMulti(syscall.Handle(f.Fd()))
}

func linkCountMulti(h syscall.Handle) bool {
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		return true
	}
	return info.NumberOfLinks > 1
}
