// Package dlna is a small DLNA / UPnP media server so a TV on the same network
// can browse and play files: SSDP discovery, the device and service descriptions,
// ContentDirectory Browse and ConnectionManager over SOAP, and the media itself —
// local files with byte ranges, files passed through from a remote server, and
// files whose audio the TV can't play converted live to AC3 (seek by time).
//
// Ported from the Dart DLNA server in Delos (app/lib/dlna/dlna_server.dart).
package dlna

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
)

// Entry is one playable file.
type Entry struct {
	Key  string // stable and unique
	File string // absolute path (local files)
	Kind string // movie | episode | video | music

	Title, Show, EpisodeTitle, Artist, Album, Overview string
	Season, Episode, Track, Year                       int
	Size, Added                                        int64
	Duration                                           float64 // seconds, 0 = unknown
	Genres                                             []string

	// Poster: an http URL or a local image file ("" = none).
	Poster string

	// URL: played from here instead of File (passthrough of the server's files; must answer byte ranges).
	URL string
	// Ext of the source when it comes from URL ("mkv", "mp4"…).
	SrcExt string
	// Section: "" = this computer; otherwise its folder under "Online" (the server's library name).
	Section string

	// Convert: the TV can't play the audio; it goes out as AC3 (video copied), seekable by time.
	Convert bool
	// ServerConvert: when set, the converted stream comes from this URL (the server converts)
	// instead of ffmpeg here. start = seconds.
	ServerConvert func(start float64) string
	// The audio track to keep when converting, and its channels.
	AudioIndex, AudioChannels int

	// Headers sent with requests to URL, and to an http Poster on the same host (e.g. the server's token).
	Headers map[string]string
	// Origin: the original file when File is a converted TV copy (what ffmpeg reads for /r/).
	Origin string
}

func (e *Entry) Remote() bool { return e.URL != "" }

func (e *Entry) ext() string {
	if e.Remote() {
		return e.SrcExt
	}
	if e.Origin != "" {
		return media.Ext(e.Origin)
	}
	return media.Ext(e.File)
}

// ID: the short id used in URLs (/m/<id>.mkv) for a key.
func ID(key string) string {
	h := fnv.New64a()
	h.Write([]byte(key))
	return strconv.FormatUint(h.Sum64()&0x7FFFFFFFFFFFFFFF, 36)
}

// Server is the DLNA media server.
type Server struct {
	Name    string
	UUID    string // without "uuid:"
	Port    int    // preferred HTTP port (default 58200)
	Entries func() []Entry
	FFmpeg  func() string // ffmpeg for converting here ("" = can't: such files play as they are)
	Icon    []byte        // PNG shown next to the name on the TV (optional)
	Logf    func(format string, args ...any)

	updateID   atomic.Int64
	converting atomic.Int64
	streaming  atomic.Int64
	lastMedia  atomic.Int64 // unix nano

	mu       sync.Mutex
	http     *http.Server
	ln       net.Listener
	addrs    []net.IP
	clients  map[string]time.Time
	ssdp     *ssdp
	running  bool
	upstream *http.Client
}

func (s *Server) logf(f string, a ...any) {
	if s.Logf != nil {
		s.Logf(f, a...)
	}
}

// Touch: the library changed — TVs should read the folders again.
func (s *Server) Touch() { s.updateID.Add(1) }

func (s *Server) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// BoundPort: the HTTP port in use (0 when stopped).
func (s *Server) BoundPort() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil {
		return 0
	}
	return s.ln.Addr().(*net.TCPAddr).Port
}

// Addresses: this computer's LAN addresses the TV can reach us on.
func (s *Server) Addresses() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.addrs))
	for i, a := range s.addrs {
		out[i] = a.String()
	}
	return out
}

// Converting: live conversions running now.
func (s *Server) Converting() int { return int(s.converting.Load()) }

// Watching: a TV is streaming now, or did in the last few minutes (paused).
func (s *Server) Watching() bool {
	if s.streaming.Load() > 0 {
		return true
	}
	t := s.lastMedia.Load()
	return t != 0 && time.Since(time.Unix(0, t)) < 5*time.Minute
}

// Clients: TVs (addresses) that browsed or played lately.
func (s *Server) Clients() map[string]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]time.Time{}
	for k, v := range s.clients {
		if time.Since(v) < 24*time.Hour {
			out[k] = v
		}
	}
	return out
}

func (s *Server) Start() error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	if s.Port == 0 {
		s.Port = 58200
	}
	s.updateID.Store(1)
	// the fixed port first so a TV's remembered address stays valid; any free port as a fallback
	var ln net.Listener
	var err error
	for _, p := range []int{s.Port, s.Port + 1, s.Port + 2, 0} {
		if ln, err = net.Listen("tcp4", fmt.Sprintf(":%d", p)); err == nil {
			break
		}
	}
	if ln == nil {
		return fmt.Errorf("no free port for the DLNA server: %w", err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(s.handle), ReadHeaderTimeout: 20 * time.Second}
	s.mu.Lock()
	s.ln, s.http, s.clients, s.running = ln, srv, map[string]time.Time{}, true
	s.addrs = lanAddresses()
	s.upstream = &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: 30 * time.Second}}
	s.mu.Unlock()
	go srv.Serve(ln)
	ss, err := startSSDP(s)
	if err != nil {
		s.logf("ssdp: %v (TVs may not find this server by themselves)", err)
	}
	s.mu.Lock()
	s.ssdp = ss
	s.mu.Unlock()
	s.logf("DLNA \"%s\" on port %d, %s", s.Name, s.BoundPort(), strings.Join(s.Addresses(), ", "))
	return nil
}

func (s *Server) Stop() {
	s.mu.Lock()
	ss, srv := s.ssdp, s.http
	s.ssdp, s.http, s.ln, s.running = nil, nil, nil, false
	s.mu.Unlock()
	if ss != nil {
		ss.stop()
	}
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		srv.Shutdown(ctx)
		cancel()
		srv.Close()
	}
}

// ------------------------------------------------------------------ network

func lanAddresses() []net.IP {
	var out []net.IP
	ifs, _ := net.Interfaces()
	for _, ni := range ifs {
		n := strings.ToLower(ni.Name)
		if ni.Flags&net.FlagUp == 0 || ni.Flags&net.FlagLoopback != 0 ||
			strings.Contains(n, "vethernet") || strings.Contains(n, "virtualbox") || strings.Contains(n, "vmware") ||
			strings.HasPrefix(n, "docker") || strings.HasPrefix(n, "br-") || strings.HasPrefix(n, "veth") {
			continue
		}
		as, _ := ni.Addrs()
		for _, a := range as {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipn.IP.To4()
			if ip == nil || ip.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, ip)
		}
	}
	// real LANs first (192.168 / 10 / 172.16-31), then the rest
	rank := func(ip net.IP) int {
		switch {
		case ip[0] == 192 && ip[1] == 168:
			return 0
		case ip[0] == 10:
			return 1
		case ip[0] == 172 && ip[1] >= 16 && ip[1] < 32:
			return 2
		}
		return 3
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && rank(out[j]) < rank(out[j-1]); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// addrFor: our address the peer can reach (same /24, then same /16, then the first).
func (s *Server) addrFor(peer net.IP) net.IP {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := peer.To4()
	if p != nil && p.IsLoopback() {
		return net.IPv4(127, 0, 0, 1)
	}
	if len(s.addrs) == 0 {
		return net.IPv4(127, 0, 0, 1)
	}
	if p != nil {
		for _, n := range []int{3, 2} {
			for _, a := range s.addrs {
				if a[0] == p[0] && (n < 2 || a[1] == p[1]) && (n < 3 || a[2] == p[2]) {
					return a
				}
			}
		}
	}
	return s.addrs[0]
}

func serverHeader() string {
	return runtime.GOOS + "/1.0 UPnP/1.0 delos-dlna/1.0"
}

// ------------------------------------------------------------------ HTTP

var (
	reRaw   = regexp.MustCompile(`^/r/([0-9a-z]+)`)
	reMedia = regexp.MustCompile(`^/(m|a|s)/([0-9a-z]+)`)
)

func (s *Server) byID() map[string]*Entry {
	es := s.Entries()
	out := make(map[string]*Entry, len(es))
	for i := range es {
		out[ID(es[i].Key)] = &es[i]
	}
	return out
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Server", serverHeader())
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	peer := net.ParseIP(host)
	s.mu.Lock()
	if s.clients != nil && peer != nil && !peer.IsLoopback() {
		s.clients[host] = time.Now()
	}
	s.mu.Unlock()
	base := "http://" + r.Host
	if r.Host == "" {
		base = fmt.Sprintf("http://%s:%d", s.addrFor(peer), s.BoundPort())
	}
	p := r.URL.Path

	switch {
	case p == "/desc.xml":
		writeXML(w, s.deviceXML(base))
		return
	case p == "/cd.xml":
		writeXML(w, cdSCPD)
		return
	case p == "/cm.xml":
		writeXML(w, cmSCPD)
		return
	case p == "/icon.png" && s.Icon != nil:
		w.Header().Set("Content-Type", "image/png")
		w.Write(s.Icon)
		return
	case r.Method == "POST" && (p == "/ctl/cd" || p == "/ctl/cm"):
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		action := strings.Trim(r.Header.Get("SOAPACTION"), `"`)
		if i := strings.LastIndex(action, "#"); i >= 0 {
			action = action[i+1:]
		} else {
			action = ""
		}
		svc := "ContentDirectory"
		if p == "/ctl/cm" {
			svc = "ConnectionManager"
		}
		s.soap(w, svc, action, string(body), base)
		return
	case r.Method == "SUBSCRIBE" || r.Method == "UNSUBSCRIBE":
		// no events to send; say yes so picky TVs carry on
		w.Header().Set("SID", "uuid:"+ID(s.UUID+p+strconv.FormatInt(time.Now().UnixNano(), 10)))
		w.Header().Set("TIMEOUT", "Second-1800")
		return
	}
	// the original file, for ffmpeg on this machine (loopback only)
	if m := reRaw.FindStringSubmatch(p); m != nil {
		e := s.byID()[m[1]]
		if e == nil || peer == nil || !peer.IsLoopback() {
			http.NotFound(w, r)
			return
		}
		f := e.File
		if e.Origin != "" {
			f = e.Origin
		}
		s.serveFile(w, r, f, media.Mime(f))
		return
	}
	m := reMedia.FindStringSubmatch(p)
	if m == nil {
		http.NotFound(w, r)
		return
	}
	e := s.byID()[m[2]]
	if e == nil {
		http.NotFound(w, r)
		return
	}
	switch m[1] {
	case "m":
		// a TV is playing: counted so the computer can stay awake
		s.streaming.Add(1)
		s.lastMedia.Store(time.Now().UnixNano())
		defer func() {
			s.streaming.Add(-1)
			s.lastMedia.Store(time.Now().UnixNano())
		}()
		if s.converts(e) {
			s.live(w, r, e)
			return
		}
		if e.Remote() {
			s.proxy(w, r, e.URL, e.Headers, media.Mime("x."+e.SrcExt))
			return
		}
		if e.Kind != "music" {
			if srt := srtOf(e.File); srt != "" {
				w.Header().Set("CaptionInfo.sec", base+"/s/"+m[2]+".srt")
			}
		}
		s.serveFile(w, r, e.File, media.Mime(e.File))
	case "a":
		if strings.HasPrefix(e.Poster, "http") {
			var h map[string]string
			if sameOrigin(e.Poster, e.URL) { // the server's token goes to the server only, not to a poster on the web
				h = e.Headers
			}
			s.proxy(w, r, e.Poster, h, "")
			return
		}
		if e.Poster == "" {
			http.NotFound(w, r)
			return
		}
		s.serveFile(w, r, e.Poster, media.Mime(e.Poster))
	case "s":
		srt := ""
		if !e.Remote() {
			srt = srtOf(e.File)
		}
		if srt == "" {
			http.NotFound(w, r)
			return
		}
		s.serveFile(w, r, srt, "text/srt")
	}
}

// sameOrigin: a and b are on the same scheme://host:port.
func sameOrigin(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	return err1 == nil && err2 == nil && ua.Host != "" && ua.Scheme == ub.Scheme && strings.EqualFold(ua.Host, ub.Host)
}

func writeXML(w http.ResponseWriter, x string) {
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(x)))
	io.WriteString(w, x)
}

func dlnaFeatures(mime string) string {
	pn := ""
	switch mime {
	case "audio/mpeg":
		pn = "DLNA.ORG_PN=MP3;"
	case "image/jpeg":
		pn = "DLNA.ORG_PN=JPEG_TN;"
	}
	if strings.HasPrefix(mime, "image/") {
		return pn + "DLNA.ORG_OP=00;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=00f00000000000000000000000000000"
	}
	return pn + "DLNA.ORG_OP=01;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000"
}

// liveFeatures: a converted stream — seek by time (npt), not by bytes.
const liveFeatures = "DLNA.ORG_OP=10;DLNA.ORG_CI=1;DLNA.ORG_FLAGS=01700000000000000000000000000000"

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, path, mime string) {
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", mime)
	h.Set("Accept-Ranges", "bytes")
	if strings.HasPrefix(mime, "image/") {
		h.Set("transferMode.dlna.org", "Interactive")
	} else {
		h.Set("transferMode.dlna.org", "Streaming")
	}
	h.Set("contentFeatures.dlna.org", dlnaFeatures(mime))
	http.ServeContent(w, r, "", st.ModTime(), f) // ranges, HEAD, If-Range…
}

// proxy passes a request through to url (byte ranges included): the TV plays the server's files via us.
func (s *Server) proxy(w http.ResponseWriter, r *http.Request, url string, headers map[string]string, mime string) {
	method := "GET"
	if r.Method == "HEAD" {
		method = "HEAD"
	}
	req, err := http.NewRequestWithContext(r.Context(), method, url, nil)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if rg := r.Header.Get("Range"); rg != "" {
		req.Header.Set("Range", rg)
	}
	up, err := s.upstream.Do(req)
	if err != nil {
		s.logf("passthrough: %v", err)
		http.Error(w, "the server can't be reached", 502)
		return
	}
	defer up.Body.Close()
	h := w.Header()
	for _, k := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified"} {
		if v := up.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	if up.StatusCode < 300 {
		ct := mime
		if ct == "" || ct == "application/octet-stream" {
			ct = up.Header.Get("Content-Type")
		}
		if ct == "" {
			ct = "application/octet-stream"
		}
		h.Set("Content-Type", ct)
		if !strings.HasPrefix(ct, "image/") {
			h.Set("transferMode.dlna.org", "Streaming")
			h.Set("contentFeatures.dlna.org", dlnaFeatures(ct))
		}
	}
	w.WriteHeader(up.StatusCode)
	if r.Method != "HEAD" {
		io.CopyBuffer(w, up.Body, make([]byte, 256<<10)) // ends early when the TV seeks or stops: normal
	}
}

// converts: does e go out converted (needs ffmpeg here, unless the server converts)?
func (s *Server) converts(e *Entry) bool {
	if !e.Convert || e.Kind == "music" {
		return false
	}
	return e.ServerConvert != nil || (s.FFmpeg != nil && s.FFmpeg() != "")
}

// InputOf: what ffmpeg on this machine reads for e — the server's URL, or the file via our loopback.
func (s *Server) InputOf(e *Entry) string {
	if e.Remote() {
		return e.URL
	}
	f := e.File
	if e.Origin != "" {
		f = e.Origin
	}
	return fmt.Sprintf("http://127.0.0.1:%d/r/%s.%s", s.BoundPort(), ID(e.Key), media.Ext(f))
}

var reNpt = regexp.MustCompile(`npt\s*=\s*([0-9:.]+)`)

// npt: "npt=123.4-", "npt=0:02:03.400-" → seconds.
func npt(h string) float64 {
	m := reNpt.FindStringSubmatch(h)
	if m == nil {
		return 0
	}
	t := 0.0
	for _, p := range strings.Split(m[1], ":") {
		v, _ := strconv.ParseFloat(p, 64)
		t = t*60 + v
	}
	return t
}

// live: audio the TV can't play → AC3, video copied, as live Matroska. Seeking: the TV asks for a
// time (TimeSeekRange.dlna.org) and the conversion starts again from there.
func (s *Server) live(w http.ResponseWriter, r *http.Request, e *Entry) {
	tsr := r.Header.Get("TimeSeekRange.dlna.org")
	start := npt(tsr)
	if e.Duration > 0 && start > e.Duration {
		start = e.Duration
	}
	h := w.Header()
	h.Set("Content-Type", "video/x-matroska")
	h.Set("transferMode.dlna.org", "Streaming")
	h.Set("contentFeatures.dlna.org", liveFeatures)
	h.Set("Cache-Control", "no-store")
	if tsr != "" || start > 0 {
		d, end := "*", ""
		if e.Duration > 0 {
			d = strconv.FormatFloat(e.Duration, 'f', 3, 64)
			end = d
		}
		h.Set("TimeSeekRange.dlna.org", fmt.Sprintf("npt=%.3f-%s/%s", start, end, d))
	}
	if r.Method == "HEAD" {
		return
	}
	s.converting.Add(1)
	defer s.converting.Add(-1)
	if e.ServerConvert != nil { // the server converts; we just pass it on
		req, _ := http.NewRequestWithContext(r.Context(), "GET", e.ServerConvert(start), nil)
		for k, v := range e.Headers {
			req.Header.Set(k, v)
		}
		up, err := s.upstream.Do(req)
		if err != nil || up.StatusCode != 200 {
			if err == nil {
				up.Body.Close()
				err = errors.New(up.Status)
			}
			s.logf("server conversion: %v", err)
			http.Error(w, "the server couldn't convert it", 502)
			return
		}
		defer up.Body.Close()
		w.WriteHeader(200)
		copyFlush(w, up.Body)
		return
	}
	ff := s.FFmpeg()
	cmd := exec.CommandContext(r.Context(), ff, media.LiveArgs(s.InputOf(e), e.Headers, start, e.AudioIndex, e.AudioChannels, e.ext() == "mkv")...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	var stderr strings.Builder
	cmd.Stderr = &limited{w: &stderr, n: 4000}
	if err := cmd.Start(); err != nil {
		s.logf("ffmpeg: %v", err)
		http.Error(w, err.Error(), 500)
		return
	}
	w.WriteHeader(200)
	copyFlush(w, out) // stops when the TV seeks or stops (the request context ends ffmpeg)
	cmd.Process.Kill()
	if err := cmd.Wait(); err != nil && r.Context().Err() == nil && stderr.Len() > 0 {
		s.logf("ffmpeg: %s", strings.TrimSpace(stderr.String()))
	}
}

func copyFlush(w http.ResponseWriter, r io.Reader) {
	fl, _ := w.(http.Flusher)
	buf := make([]byte, 128<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := len(p)
		if k > l.n {
			k = l.n
		}
		l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

// srtOf: a subtitle file next to the video ("Movie.srt", "Movie.en.srt"…).
func srtOf(file string) string {
	if file == "" {
		return ""
	}
	base := strings.TrimSuffix(file, "."+media.Ext(file))
	if i := strings.LastIndex(file, "."); i >= 0 {
		base = file[:i]
	}
	for _, s := range []string{".srt", ".en.srt", ".th.srt", ".eng.srt", ".tha.srt"} {
		if st, err := os.Stat(base + s); err == nil && !st.IsDir() {
			return base + s
		}
	}
	return ""
}
