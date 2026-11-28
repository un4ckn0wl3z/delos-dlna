package main

// End to end: a server with a library, a client signed in to it, and a "TV" that
// finds the client over SSDP, browses it and plays a file as it is, converted on the
// server and converted on the client.

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/un4ckn0wl3z/delos-dlna/internal/client"
	"github.com/un4ckn0wl3z/delos-dlna/internal/server"
)

func freeAddr(t *testing.T) string {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for i := 0; i < 150; i++ {
		if f() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func jsonDo(t *testing.T, method, url string, hdr map[string]string, body string, out any) int {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

var reRes = regexp.MustCompile(`<item id="[^"]+"[^>]*>.*?<dc:title>(.*?)</dc:title>.*?<res protocolInfo="([^"]+)"[^>]*>([^<]+)</res>`)
var reCont = regexp.MustCompile(`<container id="([^"]+)"`)

type tvItem struct{ title, info, url string }

func browseAll(t *testing.T, base string) []tvItem {
	t.Helper()
	var out []tvItem
	var walk func(id string)
	walk = func(id string) {
		body := `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:Browse xmlns:u="urn:schemas-upnp-org:service:ContentDirectory:1"><ObjectID>` +
			html.EscapeString(id) + `</ObjectID><BrowseFlag>BrowseDirectChildren</BrowseFlag><Filter>*</Filter><StartingIndex>0</StartingIndex><RequestedCount>0</RequestedCount><SortCriteria></SortCriteria></u:Browse></s:Body></s:Envelope>`
		req, _ := http.NewRequest("POST", base+"/ctl/cd", strings.NewReader(body))
		req.Header.Set("SOAPACTION", `"urn:schemas-upnp-org:service:ContentDirectory:1#Browse"`)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		m := regexp.MustCompile(`(?s)<Result>(.*)</Result>`).FindStringSubmatch(string(b))
		if m == nil {
			t.Fatalf("browse %s: %s", id, b)
		}
		x := html.UnescapeString(m[1])
		for _, it := range reRes.FindAllStringSubmatch(x, -1) {
			out = append(out, tvItem{html.UnescapeString(it[1]), it[2], it[3]})
		}
		for _, c := range reCont.FindAllStringSubmatch(x, -1) {
			walk(html.UnescapeString(c[1]))
		}
	}
	walk("0")
	return out
}

func TestEndToEnd(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("needs ffmpeg")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("needs ffprobe")
	}
	dir := t.TempDir()
	films := filepath.Join(dir, "media", "Films", "Night Train (2021)")
	os.MkdirAll(films, 0o755)
	film := filepath.Join(films, "Night.Train.2021.1080p.DTS.mkv")
	if out, err := exec.Command(ff, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=25", "-f", "lavfi", "-i", "sine=frequency=330",
		"-t", "30", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-c:a", "dca", "-strict", "-2", "-ac", "2", film).CombinedOutput(); err != nil {
		t.Skipf("can't make a DTS test file: %v %s", err, out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		time.Sleep(1500 * time.Millisecond) // let everything close its files (Windows can't delete open ones)
	}()

	// --- the server
	saddr := freeAddr(t)
	srv, err := server.New(server.Config{Addr: saddr, DataDir: filepath.Join(dir, "srv"), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.AddUser("ann", "secret1", true); err != nil {
		t.Fatal(err)
	}
	go srv.Run(ctx)
	sbase := "http://" + saddr
	waitFor(t, "server", func() bool { r, err := http.Get(sbase + "/api/info"); return err == nil && r.StatusCode == 200 })
	var login struct{ Token string }
	jsonDo(t, "POST", sbase+"/api/login", nil, `{"name":"ann","password":"secret1"}`, &login)
	auth := map[string]string{"Authorization": "Bearer " + login.Token}
	if code := jsonDo(t, "POST", sbase+"/api/admin/libraries", auth, fmt.Sprintf(`{"name":"Films","path":%q,"type":"auto"}`, filepath.Join(dir, "media", "Films")), nil); code != 200 {
		t.Fatalf("add library: %d", code)
	}
	waitFor(t, "the scan", func() bool {
		var lib struct{ Items []map[string]any }
		jsonDo(t, "GET", sbase+"/api/library", auth, "", &lib)
		return len(lib.Items) == 1 && lib.Items[0]["audio"] != nil
	})

	// --- the client
	uaddr := freeAddr(t)
	cl, err := client.New(client.Config{UI: uaddr, DataDir: filepath.Join(dir, "cli"), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	go cl.Run(ctx)
	ubase := "http://" + uaddr
	xd := map[string]string{"X-Delos": "1"}
	waitFor(t, "client page", func() bool { r, err := http.Get(ubase + "/api/status"); return err == nil && r.StatusCode == 200 })
	if code := jsonDo(t, "POST", ubase+"/api/rescan", nil, `{}`, nil); code != 403 {
		t.Errorf("a change without X-Delos must be refused, got %d", code)
	}
	var st struct {
		Error string
		DLNA  struct {
			Running bool
			Port    int
		} `json:"dlna"`
	}
	if code := jsonDo(t, "POST", ubase+"/api/login", xd, fmt.Sprintf(`{"server":%q,"name":"ann","password":"secret1"}`, saddr), &st); code != 200 {
		t.Fatalf("client sign-in: %d %s", code, st.Error)
	}
	if !st.DLNA.Running {
		t.Fatal("DLNA server not running")
	}
	tv := fmt.Sprintf("http://127.0.0.1:%d", st.DLNA.Port)

	var items []tvItem
	waitFor(t, "the online library on the TV", func() bool { items = browseAll(t, tv); return len(items) > 0 })
	var film1 tvItem
	for _, it := range items {
		if it.title == "Night Train (2021)" {
			film1 = it
		}
	}
	if film1.url == "" {
		t.Fatalf("the TV doesn't list the film: %v", items)
	}
	if !strings.Contains(film1.info, "DLNA.ORG_OP=10") {
		t.Fatalf("a DTS film should be converted (time seek): %s", film1.info)
	}
	play := func(name string, from float64) {
		req, _ := http.NewRequest("GET", film1.url, nil)
		req.Header.Set("TimeSeekRange.dlna.org", fmt.Sprintf("npt=%.0f-", from))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dir, name+".mkv")
		f, _ := os.Create(out)
		io.Copy(f, resp.Body)
		f.Close()
		resp.Body.Close()
		o, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name", "-of", "csv=p=0", out).Output()
		if s := string(o); !strings.Contains(s, "ac3") || !strings.Contains(s, "h264") {
			t.Fatalf("%s: streams %q", name, s)
		}
		o, _ = exec.Command("ffprobe", "-v", "error", "-select_streams", "v", "-show_entries", "packet=pts_time", "-of", "csv=p=0", out).Output()
		f2 := strings.Fields(string(o))
		var last float64
		if len(f2) > 0 {
			fmt.Sscan(f2[len(f2)-1], &last)
		}
		if want := 30 - from; last < want-3 || last > want+1 {
			t.Errorf("%s from %.0f s: got %.1f s of video, want about %.0f", name, from, last, want)
		}
	}
	play("server", 10) // converted on the server (the default)
	jsonDo(t, "POST", ubase+"/api/settings", xd, `{"convertAt":"here"}`, nil)
	play("here", 20) // converted on this computer

	// offline: download it, it shows up under Movies and plays from disk
	var online struct{ Items []struct{ ID string } }
	jsonDo(t, "GET", ubase+"/api/online", nil, "", &online)
	if len(online.Items) != 1 {
		t.Fatalf("online list: %+v", online)
	}
	jsonDo(t, "POST", ubase+"/api/offline", xd, fmt.Sprintf(`{"ids":[%q]}`, online.Items[0].ID), nil)
	waitFor(t, "the download", func() bool {
		var o struct{ Items []struct{ Done bool } }
		jsonDo(t, "GET", ubase+"/api/offline", nil, "", &o)
		return len(o.Items) == 1 && o.Items[0].Done
	})
	got, _ := os.ReadFile(filepath.Join(dir, "cli", "offline", "Films", "Night Train (2021)", filepath.Base(film)))
	want, _ := os.ReadFile(film)
	if len(got) == 0 || string(got) != string(want) {
		t.Fatalf("downloaded file differs (%d vs %d bytes)", len(got), len(want))
	}

	// a TV copy of the offline file: it then plays as an ordinary file (byte ranges, no conversion)
	var cp struct{ Rows []struct{ Key, Where string } }
	jsonDo(t, "GET", ubase+"/api/copies", nil, "", &cp)
	key := ""
	for _, r := range cp.Rows {
		if r.Where == "offline" {
			key = r.Key
		}
	}
	if key == "" {
		t.Fatalf("no offline row to copy: %+v", cp)
	}
	jsonDo(t, "POST", ubase+"/api/copies", xd, fmt.Sprintf(`{"keys":[%q]}`, key), nil)
	waitFor(t, "the TV copy", func() bool {
		var c struct {
			Rows []struct {
				Key     string
				HasCopy bool
			}
		}
		jsonDo(t, "GET", ubase+"/api/copies", nil, "", &c)
		for _, r := range c.Rows {
			if r.Key == key && r.HasCopy {
				return true
			}
		}
		return false
	})
	items = browseAll(t, tv)
	found := false
	for _, v := range items {
		if strings.HasPrefix(v.title, "Night Train") && !strings.Contains(v.info, "OP=10") && strings.Contains(v.info, "OP=01") {
			found = true
			req, _ := http.NewRequest("GET", v.url, nil)
			req.Header.Set("Range", "bytes=0-99")
			resp, err := http.DefaultClient.Do(req)
			if err != nil || resp.StatusCode != 206 {
				t.Fatalf("TV copy range: %v %v", err, resp)
			}
			resp.Body.Close()
		}
	}
	if !found {
		t.Fatalf("the TV copy isn't listed as a plain file: %v", items)
	}
}
