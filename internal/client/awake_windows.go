//go:build windows

package client

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
)

// SetThreadExecutionState belongs to the calling thread, so one goroutine locked to one
// OS thread does all the calls. On Modern Standby machines (handhelds like the ROG Ally,
// most new laptops) the screen going off is itself sleep, so the screen is kept on there too.

var (
	setExec  = syscall.NewLazyDLL("kernel32.dll").NewProc("SetThreadExecutionState")
	awakeReq = make(chan bool)
)

const (
	esContinuous      = 0x80000000
	esSystemRequired  = 0x00000001
	esDisplayRequired = 0x00000002
)

func init() {
	go func() {
		runtime.LockOSThread()
		s0 := modernStandby()
		for on := range awakeReq {
			if on {
				f := uintptr(esContinuous | esSystemRequired)
				if s0 {
					f |= esDisplayRequired
				}
				setExec.Call(f)
			} else {
				setExec.Call(uintptr(esContinuous))
			}
		}
	}()
}

// modernStandby: does this PC sleep when the screen goes off ("S0 Low Power Idle")?
func modernStandby() bool {
	cmd := exec.Command("powercfg", "/a")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	s := strings.ReplaceAll(string(out), "\r\n", "\n")
	first := strings.SplitN(s, "\n\n", 2)[0] // the states available
	return strings.Contains(first, "S0")
}

func preventSleep(on bool) { awakeReq <- on }

func pid() int { return os.Getpid() }
