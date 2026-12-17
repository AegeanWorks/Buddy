//go:build windows

package store

import "syscall"

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	const processQueryLimitedInformation = 0x1000
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		// Access denied means the process exists but we may not inspect it:
		// conservative, treat as alive (never steal a live lock).
		if err == syscall.ERROR_ACCESS_DENIED {
			return true
		}
		return false
	}
	defer syscall.CloseHandle(h)
	// WAIT_TIMEOUT means still running; WAIT_OBJECT_0 means exited. This avoids
	// the STILL_ACTIVE (259) ambiguity of GetExitCodeProcess.
	const waitTimeout = 258
	res, werr := syscall.WaitForSingleObject(h, 0)
	if werr != nil {
		return true // unknown: conservative
	}
	return res == waitTimeout
}
