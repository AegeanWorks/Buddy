//go:build !windows

package effect

import (
	"os"
	"syscall"
)

func hasMultipleLinks(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return true
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Nlink > 1
	}
	return true
}
