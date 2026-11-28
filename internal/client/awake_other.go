//go:build !windows

package client

import "os"

func preventSleep(bool) {}

func pid() int { return os.Getpid() }
