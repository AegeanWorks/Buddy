//go:build windows

package store

import "syscall"

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	// PROCESS_QUERY_LIMITED_INFORMATION | SYNCHRONIZE: waiting on the handle
	// requires SYNCHRONIZE, otherwise WaitForSingleObject always fails.
	const access = 0x1000 | 0x00100000
	h, err := syscall.OpenProcess(access, false, uint32(pid))
	if err != nil {
		// Access denied means the process exists but we may not inspect it:
		// conservative, treat as alive (never steal a live lock). Other unknown
		// errors are also conservative; only "no such process" is definitely dead.
		if err == syscall.Errno(87) { // ERROR_INVALID_PARAMETER: no such PID
			return false
		}
		return true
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
