//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// notifyShutdownSignals delivers os.Interrupt and SIGTERM for graceful sealed
// shutdown and returns a stop function mirroring signal.Stop.
func notifyShutdownSignals(ch chan<- os.Signal) func() {
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	return func() { signal.Stop(ch) }
}
