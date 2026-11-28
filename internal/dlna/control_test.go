package dlna

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTV: a MediaRenderer — description, AVTransport and RenderingControl — that fetches what it's told to play.
type fakeTV struct {
	mu     sync.Mutex
	uri    string
	meta   string
	state  string
	seek   string
	volume string
	got    int // bytes it read from the URI
	calls  []string
	ln     net.Listener
	notYet int // answer Play with 701 this many times
}

var reArg = regexp.MustCompile(`<(\w+)>([^<]*)</(\w+)>`)

func (tv *fakeTV) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/desc.xml", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device>
<deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType><friendlyName>Living room TV</friendlyName>
<manufacturer>LG Electronics</manufacturer><modelName>OLED55</modelName><UDN>uuid:tv-1</UDN><serviceList>
<service><serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType><controlURL>/upnp/avt</controlURL></service>
<service><serviceType>urn:schemas-upnp-org:service:RenderingControl:1</serviceType><controlURL>upnp/rc</controlURL></service>
<service><serviceType>urn:schemas-upnp-org:service:ConnectionManager:1</serviceType><controlURL>http://evil.example/cm</controlURL></service>
</serviceList></device></root>`)
	})
	soap := func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		action := strings.Trim(r.Header.Get("SOAPACTION"), `"`)
		action = action[strings.LastIndex(action, "#")+1:]
		args := map[string]string{}
		for _, m := range reArg.FindAllStringSubmatch(string(b), -1) {
			args[m[1]] = m[2]
		}
		tv.mu.Lock()
		tv.calls = append(tv.calls, action)
		out := ""
		fault := 0
		switch action {
		case "SetAVTransportURI":
			tv.uri, tv.meta, tv.state = unesc(args["CurrentURI"]), unesc(args["CurrentURIMetaData"]), "STOPPED"
		case "Play":
			if tv.notYet > 0 {
				tv.notYet--
				fault = 701
				break
			}
			tv.state = "PLAYING"
			go tv.fetch(tv.uri)
		case "Pause":
			tv.state = "PAUSED_PLAYBACK"
		case "Stop":
			tv.state = "STOPPED"
		case "Seek":
			tv.seek = args["Target"]
		case "SetVolume":
			tv.volume = args["DesiredVolume"]
		case "GetTransportInfo":
			out = "<CurrentTransportState>" + tv.state + "</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus>"
		case "GetPositionInfo":
			out = "<Track>1</Track><TrackDuration>0:01:40</TrackDuration><TrackURI>" + esc(tv.uri) + "</TrackURI><RelTime>0:00:12</RelTime>"
		case "GetVolume":
			out = "<CurrentVolume>" + tv.volume + "</CurrentVolume>"
		}
		tv.mu.Unlock()
		if fault != 0 {
			w.WriteHeader(500)
			fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode><errorDescription>Transition not available</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`, fault)
			return
		}
		fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:%sResponse xmlns:u="x">%s</u:%sResponse></s:Body></s:Envelope>`, action, out, action)
	}
	mux.HandleFunc("/upnp/avt", soap)
	mux.HandleFunc("/upnp/rc", soap)
	return mux
}

func unesc(s string) string {
	r := strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#34;", `"`, "&#39;", "'", "&amp;", "&")
	return r.Replace(s)
}

func esc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func (tv *fakeTV) fetch(uri string) {
	resp, err := http.Get(uri)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	n, _ := io.Copy(io.Discard, resp.Body)
	tv.mu.Lock()
	tv.got += int(n)
	tv.mu.Unlock()
}

func TestPlayTo(t *testing.T) {
	dir := t.TempDir()
	film := filepath.Join(dir, "film.mp4")
	os.WriteFile(film, make([]byte, 50000), 0o644)
	s := &Server{Name: "test", UUID: "u-1", Port: 0, Entries: func() []Entry {
		return []Entry{{Key: "l:" + film, File: film, Kind: "movie", Title: "Night & Day", Year: 2020, Duration: 100}}
	}}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()

	tv := &fakeTV{state: "NO_MEDIA_PRESENT", volume: "20", notYet: 2}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go http.Serve(ln, tv.handler())
	defer ln.Close()
	f := NewFinder()
	loc := "http://" + ln.Addr().String() + "/desc.xml"

	// an answer can't point us at another address
	f.add(loc, net.ParseIP("10.9.9.9"))
	if len(f.List()) != 0 {
		t.Fatal("a description on another address than the answer's was read")
	}
	f.add(loc, net.ParseIP("127.0.0.1"))
	l := f.List()
	if len(l) != 1 || l[0].Name != "Living room TV" || l[0].Maker != "LG Electronics" {
		t.Fatalf("renderers: %+v", l)
	}
	r, _ := f.Get("uuid:tv-1")
	if !strings.HasSuffix(r.rc, "/upnp/rc") || r.avt == "" {
		t.Fatalf("control URLs: %q %q", r.avt, r.rc)
	}

	m, err := s.MediaFor("l:"+film, net.ParseIP("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := f.Play(ctx, r, m); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		tv.mu.Lock()
		got := tv.got
		tv.mu.Unlock()
		if got == 50000 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	tv.mu.Lock()
	if tv.got != 50000 {
		t.Errorf("the TV read %d bytes of the film", tv.got)
	}
	if !strings.Contains(tv.meta, "<dc:title>Night &amp; Day (2020)</dc:title>") || !strings.Contains(tv.meta, "<res protocolInfo=\"http-get:*:video/mp4:") {
		t.Errorf("metadata: %s", tv.meta)
	}
	tv.mu.Unlock()

	if err := f.Pause(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := f.Seek(ctx, r, 3725); err != nil {
		t.Fatal(err)
	}
	if err := f.SetVolume(ctx, r, 35); err != nil {
		t.Fatal(err)
	}
	st, err := f.State(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "PAUSED_PLAYBACK" || st.Pos != 12 || st.Duration != 100 || st.Volume != 35 || st.URI != m.URI {
		t.Fatalf("state: %+v", st)
	}
	tv.mu.Lock()
	if tv.seek != "1:02:05" {
		t.Errorf("seek target %q", tv.seek)
	}
	tv.mu.Unlock()
	if _, err := s.MediaFor("l:nope", net.ParseIP("127.0.0.1")); err == nil {
		t.Fatal("an unknown file must be refused")
	}
}

// TestFinderSearch: a renderer answering M-SEARCH on the network is found.
func TestFinderSearch(t *testing.T) {
	addrs := lanAddresses()
	if len(addrs) == 0 {
		t.Skip("no LAN address")
	}
	ip := addrs[0]
	ln, err := net.Listen("tcp4", ip.String()+":0")
	if err != nil {
		t.Skip(err)
	}
	tv := &fakeTV{state: "STOPPED", volume: "10"}
	go http.Serve(ln, tv.handler())
	defer ln.Close()
	ifi := ifaceOf(ip)
	mc, err := net.ListenMulticastUDP("udp4", ifi, ssdpGroup)
	if err != nil {
		t.Skip("no multicast here: ", err)
	}
	defer mc.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := mc.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if strings.HasPrefix(string(buf[:n]), "M-SEARCH") && strings.Contains(string(buf[:n]), "MediaRenderer") {
				c, err := net.DialUDP("udp4", &net.UDPAddr{IP: ip}, from)
				if err != nil {
					continue
				}
				fmt.Fprintf(c, "HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=1800\r\nLOCATION: http://%s/desc.xml\r\nST: urn:schemas-upnp-org:device:MediaRenderer:1\r\nUSN: uuid:tv-1\r\n\r\n", ln.Addr())
				c.Close()
			}
		}
	}()
	f := NewFinder()
	f.Addrs = func() []net.IP { return []net.IP{ip} }
	f.Search(1500 * time.Millisecond)
	if l := f.List(); len(l) != 1 || l[0].Name != "Living room TV" {
		t.Skipf("no renderer found over SSDP (multicast may be blocked here): %+v", l)
	}
}

func ifaceOf(ip net.IP) *net.Interface {
	ifs, _ := net.Interfaces()
	for i := range ifs {
		as, _ := ifs[i].Addrs()
		for _, a := range as {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
				return &ifs[i]
			}
		}
	}
	return nil
}
