//go:build windows

package nooverwrite

import (
	"errors"
	"os"
	"syscall"
)

// MoveFileW fails instead of replacing an existing destination, giving an
// atomic no-clobber fallback where hard links (FAT/exFAT) are unsupported.
func renameNoReplace(src, dst string) error {
	from, err := syscall.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	if err := syscall.MoveFile(from, to); err != nil {
		if errors.Is(err, syscall.ERROR_ALREADY_EXISTS) || errors.Is(err, syscall.ERROR_FILE_EXISTS) {
			return os.ErrExist
		}
		return err
	}
	return nil
}
