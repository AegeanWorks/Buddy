//go:build windows

package main

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
)

var (
	kernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleCtrlHandler = kernel32.NewProc("SetConsoleCtrlHandler")
)

// notifyShutdownSignals handles Ctrl-C via the Go runtime signal path
// (os.Interrupt) and registers a Windows console control handler for
// close/logoff/shutdown events so they also produce a graceful sealed shutdown.
func notifyShutdownSignals(ch chan<- os.Signal) func() {
	signal.Notify(ch, os.Interrupt)
	var once sync.Once
	cb := syscall.NewCallback(func(ctrlType uintptr) uintptr {
		switch ctrlType {
		case 2, 5, 6: // CTRL_CLOSE_EVENT, CTRL_LOGOFF_EVENT, CTRL_SHUTDOWN_EVENT
			select {
			case ch <- os.Interrupt:
			default:
			}
			return 1 // handled here; do not let the default terminator run
		default:
			return 0 // let the Go runtime deliver CTRL_C_EVENT/CTRL_BREAK_EVENT
		}
	})
	// Best effort: on non-console hosts (e.g. service/redirection) registration
	// may fail; signal.Notify still covers Ctrl-C.
	_, _, _ = procSetConsoleCtrlHandler.Call(cb, 1)
	return func() {
		once.Do(func() {
			signal.Stop(ch)
			_, _, _ = procSetConsoleCtrlHandler.Call(cb, 0)
		})
	}
}
