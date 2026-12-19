//go:build !windows

package main

import (
	"os"
	"syscall"
)

func hasExtraLink(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return true
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Nlink > 1
	}
	return true
}
