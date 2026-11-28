package server

// With a real rtorrent (on PATH, or DELOS_TEST_RTORRENT): torrents added into a library, the
// unfinished one kept out of the library, actions, the seeding rule and deleting a torrent's files.

import (
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func bencode(b *bytes.Buffer, v any) {
	switch x := v.(type) {
	case int:
		fmt.Fprintf(b, "i%de", x)
	case string:
		fmt.Fprintf(b, "%d:%s", len(x), x)
	case []any:
		b.WriteByte('l')
		for _, e := range x {
			bencode(b, e)
		}
		b.WriteByte('e')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('d')
		for _, k := range keys {
			bencode(b, k)
			bencode(b, x[k])
		}
		b.WriteByte('e')
	}
}

// makeTorrent: a .torrent of the folder dir (one file in it).
func makeTorrent(dir, file string, data []byte) []byte {
	const pl = 1 << 18
	var pieces bytes.Buffer
	for i := 0; i < len(data); i += pl {
		h := sha1.Sum(data[i:min(i+pl, len(data))])
		pieces.Write(h[:])
	}
	var b bytes.Buffer
	bencode(&b, map[string]any{"announce": "http://127.0.0.1:9/announce", "info": map[string]any{
		"name": filepath.Base(dir), "piece length": pl, "pieces": pieces.String(),
		"files": []any{map[string]any{"length": len(data), "path": []any{file}}}}})
	return b.Bytes()
}

func TestTorrentsWithRTorrent(t *testing.T) {
	bin := os.Getenv("DELOS_TEST_RTORRENT")
	if bin == "" {
		var err error
		if bin, err = exec.LookPath("rtorrent"); err != nil {
			t.Skip("needs rtorrent")
		}
	}
	dir, err := os.MkdirTemp("/tmp", "ddrt") // short: unix socket paths have a length limit
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	lib := filepath.Join(dir, "films")
	have := filepath.Join(lib, "Night Train (2021)")
	os.MkdirAll(have, 0o755)
	film := bytes.Repeat([]byte("delos-dlna "), 60000)
	os.WriteFile(filepath.Join(have, "Night.Train.2021.mkv"), film, 0o644)
	tHave := makeTorrent(have, "Night.Train.2021.mkv", film)
	tMissing := makeTorrent(filepath.Join(dir, "Rooftop"), "Rooftop.S01E01.mkv", bytes.Repeat([]byte("x"), 300000))

	sock := filepath.Join(dir, "rt.sock")
	os.MkdirAll(filepath.Join(dir, "session"), 0o755)
	rc := filepath.Join(dir, "rtorrent.rc")
	os.WriteFile(rc, []byte(fmt.Sprintf("session.path.set = %s/session\nnetwork.scgi.open_local = %s\nnetwork.port_range.set = 51900-51999\ndht.mode.set = disable\nsystem.daemon.set = true\n", dir, sock)), 0o644)
	cmd := exec.Command(bin, "-n", "-o", "import="+rc)
	cmd.Env = append(os.Environ(), "HOME="+dir)
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	for i := 0; i < 50; i++ {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	t.Setenv("DELOS_RTORRENT", sock)
	s, err := New(Config{DataDir: filepath.Join(dir, "data"), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	s.AddUser("ann", "secret1", true)
	if _, err := s.AddLibrary("Films", lib, "movies"); err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.routes())
	defer h.Close()
	tok, _, _ := s.store.Login("ann", "secret1", "test", "")
	call := func(method, path string, body any, out any) int {
		var rd *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, h.URL+path, rd)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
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
	type list struct {
		Error    string
		Torrents []torrentView
	}
	get := func() map[string]torrentView {
		var l list
		call("GET", "/api/admin/torrents", nil, &l)
		if l.Error != "" {
			t.Fatalf("torrents: %s", l.Error)
		}
		m := map[string]torrentView{}
		for _, x := range l.Torrents {
			m[x.Name] = x
		}
		return m
	}
	for _, tt := range [][]byte{tHave, tMissing} {
		if code := call("POST", "/api/admin/torrents", map[string]string{"file": base64.StdEncoding.EncodeToString(tt), "lib": "films"}, nil); code != 200 {
			t.Fatalf("add: %d", code)
		}
	}
	if code := call("POST", "/api/admin/torrents", map[string]string{"magnet": "not a link", "lib": "films"}, nil); code != 400 {
		t.Fatalf("a bad link should be refused: %d", code)
	}
	var m map[string]torrentView
	for i := 0; i < 100; i++ {
		m = get()
		if m["Night Train (2021)"].Status == "seeding" && m["Rooftop"].Status == "downloading" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if m["Night Train (2021)"].Status != "seeding" || !m["Night Train (2021)"].Ours || m["Night Train (2021)"].Lib != "Films" {
		t.Fatalf("existing data should be checked and seed: %+v", m)
	}

	// the unfinished torrent's files stay out of the library
	os.MkdirAll(filepath.Join(lib, "Rooftop"), 0o755)
	os.WriteFile(filepath.Join(lib, "Rooftop", "Rooftop.S01E01.mkv"), []byte("partial"), 0o644)
	s.tor.poll()
	s.idx.scan()
	var paths []string
	for _, it := range s.idx.list(nil) {
		paths = append(paths, it.Path)
	}
	if !strings.Contains(strings.Join(paths, "|"), "Night.Train") || strings.Contains(strings.Join(paths, "|"), "Rooftop") {
		t.Fatalf("an unfinished torrent is in the library: %v", paths)
	}

	// actions and the seeding rule (not for a torrent started again by hand)
	nt := m["Night Train (2021)"].Hash
	if code := call("POST", "/api/admin/torrents/"+nt, map[string]string{"action": "pause"}, nil); code != 200 || get()["Night Train (2021)"].Status != "paused" {
		t.Fatalf("pause: %d %+v", code, get()["Night Train (2021)"])
	}
	call("POST", "/api/admin/torrents/"+nt, map[string]string{"action": "resume"}, nil)
	s.store.UpdateSettings(func(st *Settings) { st.SeedHours = 0.000001 })
	s.tor.poll()
	if st := get()["Night Train (2021)"].Status; st != "seeding" {
		t.Fatalf("resumed by hand, the rule must leave it alone: %s", st)
	}
	s.tor.mu.Lock()
	s.tor.manual = map[string]bool{}
	s.tor.mu.Unlock()
	s.tor.poll()
	if st := get()["Night Train (2021)"].Status; st != "finished" {
		t.Fatalf("the seeding rule should have stopped it: %s", st)
	}

	// delete the unfinished one with its files; the library folder itself is never deleted
	if code := call("POST", "/api/admin/torrents/"+m["Rooftop"].Hash, map[string]string{"action": "remove_data"}, nil); code != 200 {
		t.Fatalf("remove_data: %d", code)
	}
	if _, err := os.Stat(filepath.Join(lib, "Rooftop")); !os.IsNotExist(err) {
		t.Fatal("the torrent's files are still there")
	}
	if _, err := os.Stat(have); err != nil {
		t.Fatal("other files were deleted")
	}
	if _, ok := get()["Rooftop"]; ok {
		t.Fatal("still in rtorrent")
	}
	if _, err := s.deletablePath(lib, "films"); err == nil {
		t.Fatal("a library folder must never be deletable")
	}
}
