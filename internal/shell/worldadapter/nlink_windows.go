//go:build windows

package worldadapter

import "syscall"

// fileFlagOpenReparsePoint inspects a reparse point itself instead of following it.
const fileFlagOpenReparsePoint = 0x00200000

// hasMultipleLinks reports whether the file has more than one hard link. A hard
// link is a plain regular file, so Lstat/EvalSymlinks cannot spot the redirect;
// the handle's link count can.
func hasMultipleLinks(path string) bool {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return true // fail closed: unverifiable link count refuses the file
	}
	h, err := syscall.CreateFile(p, 0, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|fileFlagOpenReparsePoint, 0)
	if err != nil {
		return true
	}
	defer syscall.CloseHandle(h)
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(h, &info); err != nil {
		return true
	}
	return info.NumberOfLinks > 1
}
