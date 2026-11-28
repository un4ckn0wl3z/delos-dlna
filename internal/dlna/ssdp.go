package dlna

import (
	"bufio"
	"bytes"
	"fmt"
	"math/rand"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SSDP: answers M-SEARCH on 239.255.255.250:1900 and announces the server
// (NOTIFY alive at start, a few times more, then every 30 s; byebye on stop).

var ssdpGroup = &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}

var ssdpTypes = []string{
	"upnp:rootdevice",
	"urn:schemas-upnp-org:device:MediaServer:1",
	"urn:schemas-upnp-org:service:ContentDirectory:1",
	"urn:schemas-upnp-org:service:ConnectionManager:1",
}

type sender struct {
	conn *net.UDPConn
	ip   net.IP
}

type ssdp struct {
	s       *Server
	listens []*net.UDPConn
	senders []sender
	done    chan struct{}
	wg      sync.WaitGroup
}

func startSSDP(s *Server) (*ssdp, error) {
	d := &ssdp{s: s, done: make(chan struct{})}
	var firstErr error
	// listeners on :1900, one per network card that does multicast. ListenMulticastUDP shares
	// the port (SO_REUSEADDR) with other UPnP programs and Windows' own SSDP service.
	ifs, _ := net.Interfaces()
	for i := range ifs {
		if ifs[i].Flags&net.FlagUp == 0 || ifs[i].Flags&net.FlagMulticast == 0 {
			continue
		}
		if c, err := net.ListenMulticastUDP("udp4", &ifs[i], ssdpGroup); err == nil {
			d.listens = append(d.listens, c)
		} else if firstErr == nil {
			firstErr = err
		}
	}
	if len(d.listens) == 0 {
		if c, err := net.ListenMulticastUDP("udp4", nil, ssdpGroup); err == nil {
			d.listens = append(d.listens, c)
			firstErr = nil
		} else {
			firstErr = fmt.Errorf("listen on UDP 1900: %w", err)
		}
	} else {
		firstErr = nil
	}
	for _, c := range d.listens {
		d.wg.Add(1)
		go d.read(c)
	}
	// one sender per LAN address so NOTIFY goes out of every network card
	for _, ip := range s.addrs {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
		if err != nil {
			continue
		}
		d.senders = append(d.senders, sender{c, ip})
		d.wg.Add(1)
		go d.read(c)
	}
	d.announce("ssdp:alive")
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		n := 0
		for {
			select {
			case <-d.done:
				return
			case <-t.C:
				n++
				if n <= 3 || n%10 == 0 {
					d.announce("ssdp:alive")
				}
			}
		}
	}()
	return d, firstErr
}

func (d *ssdp) stop() {
	d.announce("ssdp:byebye")
	time.Sleep(150 * time.Millisecond)
	close(d.done)
	for _, c := range d.listens {
		c.Close()
	}
	for _, s := range d.senders {
		s.conn.Close()
	}
	d.wg.Wait()
}

func (d *ssdp) location(ip net.IP) string {
	return fmt.Sprintf("http://%s:%d/desc.xml", ip, d.s.BoundPort())
}

func usn(uuid, t string) string {
	if strings.HasPrefix(t, "uuid:") {
		return t
	}
	return "uuid:" + uuid + "::" + t
}

func (d *ssdp) announce(nts string) {
	uuid := d.s.UUID
	all := append([]string{"uuid:" + uuid}, ssdpTypes...)
	for _, s := range d.senders {
		for _, nt := range all {
			var b strings.Builder
			b.WriteString("NOTIFY * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\n")
			if nts == "ssdp:alive" {
				fmt.Fprintf(&b, "CACHE-CONTROL: max-age=1800\r\nLOCATION: %s\r\nSERVER: %s\r\n", d.location(s.ip), serverHeader())
			}
			fmt.Fprintf(&b, "NT: %s\r\nNTS: %s\r\nUSN: %s\r\n\r\n", nt, nts, usn(uuid, nt))
			s.conn.WriteToUDP([]byte(b.String()), ssdpGroup)
		}
	}
}

func (d *ssdp) read(c net.PacketConn) {
	defer d.wg.Done()
	buf := make([]byte, 4096)
	for {
		n, from, err := c.ReadFrom(buf)
		if err != nil {
			select {
			case <-d.done:
				return
			default:
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		if ua, ok := from.(*net.UDPAddr); ok {
			d.onPacket(c, ua, append([]byte(nil), buf[:n]...))
		}
	}
}

func (d *ssdp) onPacket(c net.PacketConn, from *net.UDPAddr, data []byte) {
	if !bytes.HasPrefix(data, []byte("M-SEARCH")) {
		return
	}
	req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(data)))
	if err != nil {
		return
	}
	st := req.Header.Get("ST")
	uuid := d.s.UUID
	var answer []string
	switch {
	case st == "ssdp:all":
		answer = append([]string{"uuid:" + uuid}, ssdpTypes...)
	case st == "uuid:"+uuid:
		answer = []string{st}
	default:
		for _, t := range ssdpTypes {
			if t == st {
				answer = []string{st}
			}
		}
	}
	if len(answer) == 0 {
		return
	}
	me := d.s.addrFor(from.IP)
	mx, _ := strconv.Atoi(req.Header.Get("MX"))
	if mx < 1 {
		mx = 1
	}
	if mx > 3 {
		mx = 3
	}
	// answer after a random 0..MX delay, as the spec asks (capped so TVs don't wait)
	delay := time.Duration(rand.Intn(mx*300+1)) * time.Millisecond
	time.AfterFunc(delay, func() {
		for _, t := range answer {
			msg := fmt.Sprintf("HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=1800\r\nDATE: %s\r\nEXT:\r\nLOCATION: %s\r\nSERVER: %s\r\nST: %s\r\nUSN: %s\r\nContent-Length: 0\r\n\r\n",
				time.Now().UTC().Format(http.TimeFormat), d.location(me), serverHeader(), t, usn(uuid, t))
			c.WriteTo([]byte(msg), from)
		}
	})
}
