// Package nooverwrite provides an atomic move that never clobbers an existing
// destination. Hard links are the primary portable mechanism; platforms with
// an atomic no-replace rename fallback use it when hard links are unsupported.
package nooverwrite

import (
	"errors"
	"fmt"
	"os"
)

// Move atomically moves src to dst only if dst does not exist. It returns
// os.ErrExist when dst exists or appeared concurrently, leaving src in place.
func Move(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return unlinkSource(src, dst)
	} else if errors.Is(err, os.ErrExist) || os.IsExist(err) {
		return os.ErrExist
	}
	if err := renameNoReplace(src, dst); err != nil {
		if errors.Is(err, os.ErrExist) || os.IsExist(err) {
			return os.ErrExist
		}
		return err
	}
	return nil
}

func unlinkSource(src, dst string) error {
	if err := os.Remove(src); err != nil && !errors.Is(err, os.ErrNotExist) && !os.IsNotExist(err) {
		_ = os.Remove(dst)
		return fmt.Errorf("nooverwrite: unlink source: %w", err)
	}
	return nil
}
