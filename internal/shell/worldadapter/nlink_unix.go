//go:build !windows

package worldadapter

import (
	"os"
	"syscall"
)

func hasMultipleLinks(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return true // fail closed: unverifiable link count refuses the file
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Nlink > 1
	}
	return true // unknown stat type: fail closed
}
