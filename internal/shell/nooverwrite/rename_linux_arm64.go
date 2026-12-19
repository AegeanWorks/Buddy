//go:build linux && arm64

package nooverwrite

import (
	"os"
	"syscall"
	"unsafe"
)

const sysRenameat2 = 276

const atFDCWD = ^uintptr(99) // AT_FDCWD (-100)

const renameNoReplaceFlag = 1 // RENAME_NOREPLACE

func renameNoReplace(src, dst string) error {
	oldp, err := syscall.BytePtrFromString(src)
	if err != nil {
		return err
	}
	newp, err := syscall.BytePtrFromString(dst)
	if err != nil {
		return err
	}
	_, _, errno := syscall.Syscall6(sysRenameat2,
		atFDCWD, uintptr(unsafe.Pointer(oldp)),
		atFDCWD, uintptr(unsafe.Pointer(newp)),
		renameNoReplaceFlag, 0)
	if errno != 0 {
		if errno == syscall.EEXIST {
			return os.ErrExist
		}
		return errno
	}
	return nil
}
