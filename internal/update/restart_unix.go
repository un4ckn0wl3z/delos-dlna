//go:build !windows

package update

import (
	"os"
	"syscall"
)

// restart: the new binary in this same process (same PID; listening sockets close on exec).
func restart(exe string) error {
	return syscall.Exec(exe, os.Args, append(os.Environ(), "DELOS_DLNA_RESTARTED=1"))
}
