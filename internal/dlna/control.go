package dlna

// Play To: this computer as a UPnP control point. It finds the TVs (MediaRenderer) on the
// network with SSDP, and tells one to play a file from our own DLNA server through
// AVTransport (SetAVTransportURI, Play, Pause, Stop, Seek) and RenderingControl (volume).

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
)

// Media: what a TV is told to play.
type Media struct {
	URI, Meta, Mime, Title string
	Live                   bool // converted on the fly (seek by time)
}

// MediaFor: the URL and DIDL-Lite of the file key, as the TV at peer can reach it.
func (s *Server) MediaFor(key string, peer net.IP) (Media, error) {
	if !s.Running() {
		return Media{}, errors.New("the DLNA server is off")
	}
	var e *Entry
	for _, x := range s.Entries() {
		if x.Key == key {
			x := x
			e = &x
			break
		}
	}
	if e == nil {
		return Media{}, errors.New("that file isn't here any more")
	}
	if !e.Remote() {
		if _, err := os.Stat(e.File); err != nil {
			return Media{}, errors.New("that file isn't here any more")
		}
	}
	base := fmt.Sprintf("http://%s:%d", s.addrFor(peer), s.BoundPort())
	n := &node{id: "p/i" + ID(e.Key), parent: "p", title: Label(e), entry: e, cls: classOf(e), art: artOf(e)}
	conv := s.converts(e)
	ext := e.ext()
	if conv {
		ext = "mkv"
	}
	return Media{URI: base + "/m/" + ID(e.Key) + "." + ext, Meta: s.didl([]*node{n}, base), Mime: media.Mime("x." + ext), Title: Label(e), Live: conv}, nil
}

// ------------------------------------------------------------------ renderers

// Renderer: a TV (or speaker, or player) that can be told what to play.
type Renderer struct {
	ID       string    `json:"id"` // UDN
	Name     string    `json:"name"`
	Maker    string    `json:"maker,omitempty"`
	Model    string    `json:"model,omitempty"`
	IP       string    `json:"ip"`
	Seen     time.Time `json:"-"`
	location string
	avt, rc  string // control URLs
	avtType  string
	rcType   string
}

// Finder keeps the renderers seen on the network.
type Finder struct {
	mu    sync.Mutex
	m     map[string]*Renderer
	last  time.Time
	busy  bool
	httpc *http.Client
	// Search for renderers on these addresses only (tests); nil = every LAN address.
	Addrs func() []net.IP
}

func NewFinder() *Finder {
	return &Finder{m: map[string]*Renderer{}, httpc: &http.Client{Timeout: 8 * time.Second}}
}

// List: the renderers seen in the last 10 minutes, by name.
func (f *Finder) List() []Renderer {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []Renderer{}
	for _, r := range f.m {
		if time.Since(r.Seen) < 10*time.Minute {
			out = append(out, *r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// Get: a renderer by id.
func (f *Finder) Get(id string) (*Renderer, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.m[id]
	if !ok {
		return nil, false
	}
	cp := *r
	return &cp, true
}

// Searched: when the network was last searched.
func (f *Finder) Searched() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

// Search asks the network for renderers (M-SEARCH from every LAN address) and waits for answers.
func (f *Finder) Search(wait time.Duration) {
	f.mu.Lock()
	if f.busy {
		f.mu.Unlock()
		time.Sleep(wait)
		return
	}
	f.busy = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.busy, f.last = false, time.Now()
		f.mu.Unlock()
	}()
	addrs := lanAddresses()
	if f.Addrs != nil {
		addrs = f.Addrs()
	}
	mx := int(wait / time.Second)
	if mx < 1 {
		mx = 1
	}
	var wg sync.WaitGroup
	for _, ip := range addrs {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: ip})
		if err != nil {
			continue
		}
		for _, st := range []string{"urn:schemas-upnp-org:device:MediaRenderer:1", "urn:schemas-upnp-org:service:AVTransport:1"} {
			msg := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: " + strconv.Itoa(mx) + "\r\nST: " + st + "\r\nUSER-AGENT: " + serverHeader() + "\r\n\r\n"
			c.WriteToUDP([]byte(msg), ssdpGroup)
		}
		wg.Add(1)
		go func(c *net.UDPConn) {
			defer wg.Done()
			defer c.Close()
			c.SetReadDeadline(time.Now().Add(wait))
			buf := make([]byte, 4096)
			seen := map[string]bool{}
			for {
				n, from, err := c.ReadFromUDP(buf)
				if err != nil {
					return
				}
				loc := header(string(buf[:n]), "LOCATION")
				if loc == "" || seen[loc] {
					continue
				}
				seen[loc] = true
				wg.Add(1)
				go func() { defer wg.Done(); f.add(loc, from.IP) }()
			}
		}(c)
	}
	wg.Wait()
}

func header(msg, name string) string {
	for _, l := range strings.Split(msg, "\r\n") {
		if k, v, ok := strings.Cut(l, ":"); ok && strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

type xmlDevice struct {
	DeviceType   string      `xml:"deviceType"`
	FriendlyName string      `xml:"friendlyName"`
	Manufacturer string      `xml:"manufacturer"`
	ModelName    string      `xml:"modelName"`
	UDN          string      `xml:"UDN"`
	Services     []xmlSvc    `xml:"serviceList>service"`
	Devices      []xmlDevice `xml:"deviceList>device"`
}

type xmlSvc struct {
	ServiceType string `xml:"serviceType"`
	ControlURL  string `xml:"controlURL"`
}

// add reads a device description; it is kept when it is a renderer with AVTransport.
// Only descriptions on the address that answered are read (an answer can't send us elsewhere).
func (f *Finder) add(loc string, from net.IP) {
	u, err := url.Parse(loc)
	if err != nil || u.Scheme != "http" || !net.ParseIP(u.Hostname()).Equal(from) {
		return
	}
	resp, err := f.httpc.Get(loc)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	var d struct {
		URLBase string    `xml:"URLBase"`
		Device  xmlDevice `xml:"device"`
	}
	if resp.StatusCode != 200 || xml.NewDecoder(io.LimitReader(resp.Body, 512<<10)).Decode(&d) != nil {
		return
	}
	base := u
	if b, err := url.Parse(strings.TrimSpace(d.URLBase)); err == nil && b.Scheme == "http" && net.ParseIP(b.Hostname()).Equal(from) {
		base = b
	}
	var find func(x *xmlDevice) *Renderer
	find = func(x *xmlDevice) *Renderer {
		r := &Renderer{ID: strings.TrimSpace(x.UDN), Name: strings.TrimSpace(x.FriendlyName), Maker: strings.TrimSpace(x.Manufacturer),
			Model: strings.TrimSpace(x.ModelName), IP: from.String(), Seen: time.Now(), location: loc}
		for _, s := range x.Services {
			ctl, err := base.Parse(strings.TrimSpace(s.ControlURL))
			if err != nil || !net.ParseIP(ctl.Hostname()).Equal(from) {
				continue
			}
			switch {
			case strings.Contains(s.ServiceType, ":service:AVTransport:"):
				r.avt, r.avtType = ctl.String(), strings.TrimSpace(s.ServiceType)
			case strings.Contains(s.ServiceType, ":service:RenderingControl:"):
				r.rc, r.rcType = ctl.String(), strings.TrimSpace(s.ServiceType)
			}
		}
		if r.avt != "" && r.ID != "" {
			return r
		}
		for i := range x.Devices {
			if r := find(&x.Devices[i]); r != nil {
				return r
			}
		}
		return nil
	}
	r := find(&d.Device)
	if r == nil {
		return
	}
	if r.Name == "" {
		r.Name = r.IP
	}
	f.mu.Lock()
	f.m[r.ID] = r
	f.mu.Unlock()
}

// ------------------------------------------------------------------ SOAP

// UPnPError: the TV said no (e.g. 701 "transition not available", 714 "illegal MIME type").
type UPnPError struct {
	Code int
	Desc string
}

func (e *UPnPError) Error() string {
	if e.Desc != "" {
		return fmt.Sprintf("the TV refused (%d %s)", e.Code, e.Desc)
	}
	return fmt.Sprintf("the TV refused (%d)", e.Code)
}

func (f *Finder) call(ctx context.Context, ctl, svc, action string, args [][2]string) (map[string]string, error) {
	if ctl == "" {
		return nil, errors.New("this TV doesn't offer that")
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`)
	b.WriteString(`<u:` + action + ` xmlns:u="` + html.EscapeString(svc) + `">`)
	for _, a := range args {
		b.WriteString("<" + a[0] + ">" + html.EscapeString(a[1]) + "</" + a[0] + ">")
	}
	b.WriteString(`</u:` + action + `></s:Body></s:Envelope>`)
	req, err := http.NewRequestWithContext(ctx, "POST", ctl, strings.NewReader(b.String()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPACTION", `"`+svc+"#"+action+`"`)
	req.Header.Set("User-Agent", serverHeader())
	resp, err := f.httpc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the TV doesn't answer: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	out := leaves(body)
	if resp.StatusCode != 200 {
		if c, err := strconv.Atoi(out["errorCode"]); err == nil {
			return nil, &UPnPError{c, out["errorDescription"]}
		}
		return nil, fmt.Errorf("the TV answered %s", resp.Status)
	}
	return out, nil
}

// leaves: element name → text, for every element without children.
func leaves(body []byte) map[string]string {
	out := map[string]string{}
	d := xml.NewDecoder(bytes.NewReader(body))
	var name string
	var text strings.Builder
	for {
		t, err := d.Token()
		if err != nil {
			return out
		}
		switch v := t.(type) {
		case xml.StartElement:
			name = v.Name.Local
			text.Reset()
		case xml.CharData:
			text.Write(v)
		case xml.EndElement:
			if name == v.Name.Local {
				out[name] = strings.TrimSpace(text.String())
			}
			name = ""
		}
	}
}

func hms(secs float64) string {
	t := int(secs)
	if t < 0 {
		t = 0
	}
	return fmt.Sprintf("%d:%02d:%02d", t/3600, t/60%60, t%60)
}

func parseHMS(s string) float64 {
	var t float64
	for _, p := range strings.Split(s, ":") {
		v, err := strconv.ParseFloat(p, 64)
		if err != nil {
			return 0
		}
		t = t*60 + v
	}
	return t
}

var inst = [2]string{"InstanceID", "0"}

// Play tells r to play m (whatever it was playing stops).
func (f *Finder) Play(ctx context.Context, r *Renderer, m Media) error {
	f.call(ctx, r.avt, r.avtType, "Stop", [][2]string{inst}) // many TVs refuse a new URI while playing
	if _, err := f.call(ctx, r.avt, r.avtType, "SetAVTransportURI", [][2]string{inst, {"CurrentURI", m.URI}, {"CurrentURIMetaData", m.Meta}}); err != nil {
		return err
	}
	var err error
	for i := 0; i < 5; i++ { // some TVs need a moment after SetAVTransportURI (701 = not ready yet)
		if _, err = f.call(ctx, r.avt, r.avtType, "Play", [][2]string{inst, {"Speed", "1"}}); err == nil {
			return nil
		}
		var ue *UPnPError
		if !errors.As(err, &ue) || ue.Code != 701 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(700 * time.Millisecond):
		}
	}
	return err
}

func (f *Finder) Resume(ctx context.Context, r *Renderer) error {
	_, err := f.call(ctx, r.avt, r.avtType, "Play", [][2]string{inst, {"Speed", "1"}})
	return err
}

func (f *Finder) Pause(ctx context.Context, r *Renderer) error {
	_, err := f.call(ctx, r.avt, r.avtType, "Pause", [][2]string{inst})
	return err
}

func (f *Finder) Stop(ctx context.Context, r *Renderer) error {
	_, err := f.call(ctx, r.avt, r.avtType, "Stop", [][2]string{inst})
	return err
}

// Seek to secs from the start.
func (f *Finder) Seek(ctx context.Context, r *Renderer, secs float64) error {
	_, err := f.call(ctx, r.avt, r.avtType, "Seek", [][2]string{inst, {"Unit", "REL_TIME"}, {"Target", hms(secs)}})
	return err
}

// SetVolume: 0–100.
func (f *Finder) SetVolume(ctx context.Context, r *Renderer, v int) error {
	_, err := f.call(ctx, r.rc, r.rcType, "SetVolume", [][2]string{inst, {"Channel", "Master"}, {"DesiredVolume", strconv.Itoa(max(0, min(100, v)))}})
	return err
}

// State: what the TV is doing.
type State struct {
	State    string  `json:"state"` // PLAYING, PAUSED_PLAYBACK, STOPPED, TRANSITIONING, NO_MEDIA_PRESENT
	URI      string  `json:"-"`
	Pos      float64 `json:"pos"`
	Duration float64 `json:"duration"`
	Volume   int     `json:"volume"` // -1 = unknown
}

func (f *Finder) State(ctx context.Context, r *Renderer) (State, error) {
	st := State{Volume: -1}
	t, err := f.call(ctx, r.avt, r.avtType, "GetTransportInfo", [][2]string{inst})
	if err != nil {
		return st, err
	}
	st.State = t["CurrentTransportState"]
	if p, err := f.call(ctx, r.avt, r.avtType, "GetPositionInfo", [][2]string{inst}); err == nil {
		st.Pos, st.Duration, st.URI = parseHMS(p["RelTime"]), parseHMS(p["TrackDuration"]), p["TrackURI"]
	}
	if r.rc != "" {
		if v, err := f.call(ctx, r.rc, r.rcType, "GetVolume", [][2]string{inst, {"Channel", "Master"}}); err == nil {
			if n, err := strconv.Atoi(v["CurrentVolume"]); err == nil {
				st.Volume = n
			}
		}
	}
	return st, nil
}
