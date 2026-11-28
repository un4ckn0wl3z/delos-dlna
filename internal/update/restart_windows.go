//go:build windows

package update

import (
	"os"
	"os/exec"
)

// restart: Windows can't replace a running process, so the new binary starts and this one ends.
// The new one waits for the ports to be free (see Listen).
func restart(exe string) error {
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Env = append(os.Environ(), "DELOS_DLNA_RESTARTED=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
