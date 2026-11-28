package dlna

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func browse(t *testing.T, base, id, flag string) string {
	t.Helper()
	body := `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>` +
		`<u:Browse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1"><ObjectID>` + id + `</ObjectID><BrowseFlag>` + flag +
		`</BrowseFlag><Filter>*</Filter><StartingIndex>0</StartingIndex><RequestedCount>0</RequestedCount><SortCriteria></SortCriteria></u:Browse></s:Body></s:Envelope>`
	req, _ := http.NewRequest("POST", base+"/ctl/cd", strings.NewReader(body))
	req.Header.Set("SOAPACTION", `"urn:schemas-upnp-org:service:ContentDirectory:1#Browse"`)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("browse %s: %s %s", id, resp.Status, b)
	}
	return string(b)
}

func start(t *testing.T, entries []Entry, ffmpeg string) (*Server, string) {
	t.Helper()
	s := &Server{Name: "Test", UUID: "11111111-2222-4333-a444-555555555555", Port: 58900,
		Entries: func() []Entry { return entries }, FFmpeg: func() string { return ffmpeg }, Logf: t.Logf}
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	return s, fmt.Sprintf("http://127.0.0.1:%d", s.BoundPort())
}

func TestBrowseAndRanges(t *testing.T) {
	dir := t.TempDir()
	film := filepath.Join(dir, "Film.mkv")
	os.WriteFile(film, []byte(strings.Repeat("x", 1000)), 0o644)
	os.WriteFile(filepath.Join(dir, "Film.srt"), []byte("1\n00:00:01,000 --> 00:00:02,000\nHi\n"), 0o644)
	ep := filepath.Join(dir, "Show.S01E02.mp4")
	os.WriteFile(ep, []byte("abc"), 0o644)
	_, base := start(t, []Entry{
		{Key: "film", File: film, Kind: "movie", Title: "Film", Year: 2020, Added: 2},
		{Key: "ep", File: ep, Kind: "episode", Title: "Ep", Show: "Show", Season: 1, Episode: 2, Added: 1},
		{Key: "on", URL: "http://example.invalid/x", SrcExt: "mkv", Kind: "movie", Title: "Remote", Section: "Films"},
	}, "")

	root := browse(t, base, "0", "BrowseDirectChildren")
	for _, want := range []string{"Recently added", "Movies", "TV shows", "Online"} {
		if !strings.Contains(root, want) {
			t.Errorf("root lacks %q: %s", want, root)
		}
	}
	movies := browse(t, base, "0/m", "BrowseDirectChildren")
	if !strings.Contains(movies, "Film (2020)") || !strings.Contains(movies, "/m/"+ID("film")+".mkv") || !strings.Contains(movies, `size=&#34;1000&#34;`) && !strings.Contains(movies, "size=") {
		t.Errorf("movies: %s", movies)
	}
	if !strings.Contains(movies, "/s/"+ID("film")+".srt") {
		t.Errorf("no subtitle link: %s", movies)
	}
	online := browse(t, base, "o/"+ID("Films"), "BrowseDirectChildren")
	if !strings.Contains(online, "Remote") {
		t.Errorf("online: %s", online)
	}
	// one season: episodes straight under the show
	show := browse(t, base, "0/t/"+ID("Show"), "BrowseDirectChildren")
	if !strings.Contains(show, "S01E02") {
		t.Errorf("show: %s", show)
	}
	if md := browse(t, base, "0/m", "BrowseMetadata"); !strings.Contains(md, "<NumberReturned>1</NumberReturned>") {
		t.Errorf("metadata: %s", md)
	}

	req, _ := http.NewRequest("GET", base+"/m/"+ID("film")+".mkv", nil)
	req.Header.Set("Range", "bytes=10-19")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 206 || len(b) != 10 || resp.Header.Get("Content-Range") != "bytes 10-19/1000" {
		t.Fatalf("range: %s %d %q", resp.Status, len(b), resp.Header.Get("Content-Range"))
	}
	if !strings.Contains(resp.Header.Get("contentFeatures.dlna.org"), "DLNA.ORG_OP=01") {
		t.Errorf("features: %q", resp.Header.Get("contentFeatures.dlna.org"))
	}
	// /r/ is for ffmpeg on this machine only — still served over loopback
	if r2, _ := http.Get(base + "/r/" + ID("film") + ".mkv"); r2 == nil || r2.StatusCode != 200 {
		t.Errorf("/r/ over loopback should work")
	}
	if r3, _ := http.Get(base + "/desc.xml"); r3 == nil || r3.StatusCode != 200 {
		t.Errorf("desc.xml")
	}
}

func TestPassthrough(t *testing.T) {
	data := strings.Repeat("y", 5000)
	up := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", 401)
			return
		}
		http.ServeContent(w, r, "x.mkv", time.Now(), strings.NewReader(data))
	})}
	ln, _ := net.Listen("tcp4", "127.0.0.1:0")
	go up.Serve(ln)
	defer up.Close()
	_, base := start(t, []Entry{{Key: "r", URL: "http://" + ln.Addr().String() + "/x", SrcExt: "mkv", Kind: "movie", Title: "R", Section: "S",
		Headers: map[string]string{"Authorization": "Bearer tok"}}}, "")
	req, _ := http.NewRequest("GET", base+"/m/"+ID("r")+".mkv", nil)
	req.Header.Set("Range", "bytes=4990-")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 206 || len(b) != 10 || resp.Header.Get("Content-Type") != "video/x-matroska" {
		t.Fatalf("passthrough: %s %d %q", resp.Status, len(b), resp.Header.Get("Content-Type"))
	}
}

func TestLiveConversion(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "dts.mkv")
	if out, err := exec.Command(ff, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=25", "-f", "lavfi", "-i", "sine=frequency=440",
		"-t", "20", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-c:a", "dca", "-strict", "-2", "-ac", "2", src).CombinedOutput(); err != nil {
		t.Skipf("can't make a DTS file here: %v %s", err, out)
	}
	_, base := start(t, []Entry{{Key: "d", File: src, Kind: "movie", Title: "D", Convert: true, AudioChannels: 2, Duration: 20}}, ff)
	movies := browse(t, base, "0/m", "BrowseDirectChildren")
	if !strings.Contains(movies, "DLNA.ORG_OP=10") {
		t.Fatalf("converted item should be time-seekable: %s", movies)
	}
	req, _ := http.NewRequest("GET", base+"/m/"+ID("d")+".mkv", nil)
	req.Header.Set("TimeSeekRange.dlna.org", "npt=10.0-")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out.mkv")
	f, _ := os.Create(out)
	io.Copy(f, resp.Body)
	f.Close()
	resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("TimeSeekRange.dlna.org"), "npt=10.000-") {
		t.Errorf("TimeSeekRange answer: %q", resp.Header.Get("TimeSeekRange.dlna.org"))
	}
	probe, _ := exec.LookPath("ffprobe")
	if probe == "" {
		return
	}
	o, _ := exec.Command(probe, "-v", "error", "-show_entries", "stream=codec_name", "-of", "csv=p=0", out).Output()
	got := string(o)
	if !strings.Contains(got, "ac3") || !strings.Contains(got, "h264") {
		t.Fatalf("converted streams: %q", got)
	}
	// live Matroska has no duration in its header: the last video packet's time tells
	o, _ = exec.Command(probe, "-v", "error", "-select_streams", "v", "-show_entries", "packet=pts_time", "-of", "csv=p=0", out).Output()
	lines := strings.Fields(string(o))
	var d float64
	if len(lines) > 0 {
		fmt.Sscan(lines[len(lines)-1], &d)
	}
	if d < 8 || d > 12 {
		t.Errorf("seeked to 10 s of 20: got %.1f s left", d)
	}
}

func TestSSDP(t *testing.T) {
	s, _ := start(t, nil, "")
	c, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		t.Skip(err)
	}
	defer c.Close()
	msg := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 1\r\nST: urn:schemas-upnp-org:device:MediaServer:1\r\n\r\n"
	if _, err := c.WriteToUDP([]byte(msg), ssdpGroup); err != nil {
		t.Skipf("no multicast here: %v", err)
	}
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 2048)
	for {
		n, _, err := c.ReadFromUDP(buf)
		if err != nil {
			t.Skipf("no SSDP answer (multicast may not work in this sandbox): %v", err)
		}
		r := string(buf[:n])
		if strings.Contains(r, "uuid:"+s.UUID) {
			if !strings.Contains(r, fmt.Sprintf(":%d/desc.xml", s.BoundPort())) {
				t.Fatalf("answer without our location: %s", r)
			}
			return
		}
	}
}
