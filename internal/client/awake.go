package client

import (
	"os/exec"
	"runtime"
	"strconv"
	"sync"
)

// keepAwake stops the computer from sleeping while a TV watches, a TV copy is made
// or a download runs (Windows: SetThreadExecutionState; macOS: caffeinate; Linux: systemd-inhibit).
type keepAwake struct {
	mu  sync.Mutex
	on  bool
	cmd *exec.Cmd
}

func (k *keepAwake) Set(on bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if on == k.on {
		return
	}
	k.on = on
	switch runtime.GOOS {
	case "windows":
		preventSleep(on)
	case "darwin", "linux":
		if on {
			var c *exec.Cmd
			if runtime.GOOS == "darwin" {
				c = exec.Command("caffeinate", "-i", "-s", "-w", strconv.Itoa(pid()))
			} else {
				c = exec.Command("systemd-inhibit", "--what=sleep:idle", "--who=delos-dlna", "--why=A TV is playing", "--mode=block", "sleep", "infinity")
			}
			if c.Start() == nil {
				k.cmd = c
			}
		} else if k.cmd != nil {
			k.cmd.Process.Kill()
			k.cmd.Wait()
			k.cmd = nil
		}
	}
}
