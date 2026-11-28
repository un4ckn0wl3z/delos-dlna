package update

import (
	"net"
	"time"
)

// Listen: net.Listen, but right after an update it waits (up to 20 s) for the old process to let go of the port.
func Listen(network, addr string) (net.Listener, error) {
	ln, err := net.Listen(network, addr)
	for i := 0; err != nil && Restarted() && i < 40; i++ {
		time.Sleep(500 * time.Millisecond)
		ln, err = net.Listen(network, addr)
	}
	return ln, err
}
