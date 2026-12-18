//go:build !windows

package store

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err != nil {
		return errors.Is(err, syscall.EPERM)
	}
	// On Linux a zombie still answers kill(pid, 0) until reaped; consult /proc
	// so a crashed child whose parent has not reaped it does not hold its lock.
	// A missing /proc mount (or an unreadable entry) stays conservative.
	if runtime.GOOS == "linux" {
		if zombie, known := procStateZombie(pid); known && zombie {
			return false
		}
	}
	return true
}

// parseProcStatState extracts the state character from /proc/<pid>/stat. The
// comm field can contain spaces and parentheses, so the state is the first field
// after the last ')'. Returns ok=false for a malformed record.
func parseProcStatState(raw string) (state byte, ok bool) {
	end := strings.LastIndexByte(raw, ')')
	if end < 0 || end+2 >= len(raw) || raw[end+1] != ' ' {
		return 0, false
	}
	return raw[end+2], true
}

// procStateZombie reports whether /proc/<pid>/stat shows a zombie/dead process.
// known is false when /proc is absent or unreadable (caller must stay alive).
func procStateZombie(pid int) (zombie, known bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if _, derr := os.Stat("/proc"); derr == nil {
				return true, true // /proc is mounted and the pid entry is gone
			}
		}
		return false, false
	}
	state, ok := parseProcStatState(string(raw))
	if !ok {
		return false, false
	}
	return state == 'Z' || state == 'X' || state == 'x', true
}
