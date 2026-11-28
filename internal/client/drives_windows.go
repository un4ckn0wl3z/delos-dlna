//go:build windows

package client

import "os"

// drives: the drive letters that exist (for the folder picker).
func drives() []string {
	var out []string
	for c := 'C'; c <= 'Z'; c++ {
		d := string(c) + `:\`
		if _, err := os.Stat(d); err == nil {
			out = append(out, d)
		}
	}
	return out
}
