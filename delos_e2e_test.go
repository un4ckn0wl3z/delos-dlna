package main

// The client signed in to a Delos server (a stand-in that answers like Delos's API):
// the library shows on the TV, DTS is converted by Delos's /api/stream, posters on the
// web never get the token, offline downloads work and the token is renewed when Delos
// stops accepting it.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/un4ckn0wl3z/delos-dlna/internal/client"
)

type fakeDelos struct {
	file    string
	poster  string
	mu      sync.Mutex
	token   string
	logins  int
	streams atomic.Int32
}

func (d *fakeDelos) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	writeJ := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Username, Password string }
		json.NewDecoder(r.Body).Decode(&b)
		if b.Username != "bob" || b.Password != "pw-bob" {
			writeJ(w, 401, map[string]string{"error": "invalid username or password"})
			return
		}
		d.mu.Lock()
		d.logins++
		d.token = fmt.Sprintf("tok%d", d.logins)
		tok := d.token
		d.mu.Unlock()
		writeJ(w, 200, map[string]any{"token": tok, "expires": time.Now().Add(30 * 24 * time.Hour).Unix(), "user": "bob", "admin": false})
	})
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			d.mu.Lock()
			ok := r.Header.Get("Authorization") == "Bearer "+d.token
			d.mu.Unlock()
			if !ok {
				writeJ(w, 401, map[string]string{"error": "unauthorized"})
				return
			}
			h(w, r)
		}
	}
	st, _ := os.Stat(d.file)
	path := "films/Night Train (2021)/" + filepath.Base(d.file)
	mux.HandleFunc("GET /api/me", auth(func(w http.ResponseWriter, r *http.Request) {
		writeJ(w, 200, map[string]any{"user": "bob", "offline": true, "version": "2.8.15"})
	}))
	mux.HandleFunc("GET /api/libraries", auth(func(w http.ResponseWriter, r *http.Request) {
		writeJ(w, 200, map[string]any{"libraries": []map[string]any{{"id": "films", "name": "Films", "type": "movies", "count": 1}}})
	}))
	mux.HandleFunc("GET /api/lib/{id}", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") != "films" {
			writeJ(w, 404, map[string]string{"error": "no such library"})
			return
		}
		writeJ(w, 200, map[string]any{
			"items":  []map[string]any{{"path": path, "name": filepath.Base(d.file), "size": st.Size(), "mtime": st.ModTime().Unix(), "added": 1, "title": "Night Train", "year": 2021, "movieId": 7}},
			"movies": map[string]any{"7": map[string]any{"id": 7, "title": "Night Train", "year": 2021, "overview": "A train at night.", "poster": d.poster}},
		})
	}))
	mux.HandleFunc("GET /api/probe", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("path") != path {
			writeJ(w, 404, map[string]string{"error": "not found"})
			return
		}
		writeJ(w, 200, map[string]any{"duration": 30, "audio": []map[string]any{{"index": 0, "codec": "dts", "channels": 2, "language": "eng", "default": true}}})
	}))
	mux.HandleFunc("GET /api/raw", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("path") != path {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, d.file)
	}))
	mux.HandleFunc("GET /api/stream", auth(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("path") != path || q.Get("v") != "copy" || q.Get("acodec") != "ac3" || q.Get("fmt") != "mkv" {
			t.Errorf("unexpected stream request %s", r.URL.RawQuery)
			http.Error(w, "bad", 400)
			return
		}
		d.streams.Add(1)
		w.Header().Set("Content-Type", "video/x-matroska")
		cmd := exec.CommandContext(r.Context(), "ffmpeg", "-loglevel", "error", "-ss", q.Get("start"), "-i", d.file, "-map", "0:V:0", "-map", "0:a:"+q.Get("audio"),
			"-c:v", "copy", "-c:a", "ac3", "-f", "matroska", "pipe:1")
		cmd.Stdout = w
		cmd.Run()
	}))
	return mux
}

func TestDelosServer(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("needs ffmpeg")
	}
	dir := t.TempDir()
	film := filepath.Join(dir, "Night.Train.2021.DTS.mkv")
	if out, err := exec.Command(ff, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=25", "-f", "lavfi", "-i", "sine=frequency=330",
		"-t", "30", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25", "-c:a", "dca", "-strict", "-2", "-ac", "2", film).CombinedOutput(); err != nil {
		t.Skipf("can't make a DTS test file: %v %s", err, out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		time.Sleep(1500 * time.Millisecond)
	}()

	// a poster "on the web": it must never see the Delos token
	var posterAuth atomic.Bool
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			posterAuth.Store(true)
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("\xff\xd8\xff\xe0poster"))
	}))
	defer web.Close()
	fd := &fakeDelos{file: film, poster: web.URL + "/t/p/w342/night.jpg"}
	delos := httptest.NewServer(fd.handler(t))
	defer delos.Close()

	uaddr := freeAddr(t)
	cl, err := client.New(client.Config{UI: uaddr, DataDir: filepath.Join(dir, "cli"), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	go cl.Run(ctx)
	ubase := "http://" + uaddr
	xd := map[string]string{"X-Delos": "1"}
	waitFor(t, "client page", func() bool { r, err := http.Get(ubase + "/api/status"); return err == nil && r.StatusCode == 200 })

	var st struct {
		Error string
		DLNA  struct{ Port int } `json:"dlna"`
	}
	if code := jsonDo(t, "POST", ubase+"/api/login", xd, fmt.Sprintf(`{"server":%q,"name":"bob","password":"nope"}`, delos.URL), &st); code != 400 || !strings.Contains(st.Error, "invalid") {
		t.Fatalf("a wrong password should say so: %d %q", code, st.Error)
	}
	if code := jsonDo(t, "POST", ubase+"/api/login", xd, fmt.Sprintf(`{"server":%q,"name":"bob","password":"pw-bob"}`, delos.URL), &st); code != 200 {
		t.Fatalf("sign-in to Delos: %d %s", code, st.Error)
	}
	var full struct {
		Server struct{ Kind, Version string }
	}
	jsonDo(t, "GET", ubase+"/api/status", nil, "", &full)
	if full.Server.Kind != "delos" {
		t.Fatalf("server kind %q, want delos", full.Server.Kind)
	}
	tv := fmt.Sprintf("http://127.0.0.1:%d", st.DLNA.Port)

	var film1 tvItem
	waitFor(t, "the Delos film on the TV, marked for conversion", func() bool {
		for _, it := range browseAll(t, tv) {
			if it.title == "Night Train (2021)" && strings.Contains(it.info, "DLNA.ORG_OP=10") {
				film1 = it
				return true
			}
		}
		return false
	})

	// converted by Delos (the default), from 10 s
	req, _ := http.NewRequest("GET", film1.url, nil)
	req.Header.Set("TimeSeekRange.dlna.org", "npt=10-")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "delos.mkv")
	f, _ := os.Create(out)
	io.Copy(f, resp.Body)
	f.Close()
	resp.Body.Close()
	if o, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name", "-of", "csv=p=0", out).Output(); !strings.Contains(string(o), "ac3") {
		t.Fatalf("Delos conversion: streams %q", o)
	}
	if fd.streams.Load() == 0 {
		t.Fatal("the conversion didn't come from Delos")
	}

	// the poster, through the DLNA server and the settings page: no token to the web
	base, rest, _ := strings.Cut(film1.url, "/m/")
	art := base + "/a/" + strings.TrimSuffix(rest, filepath.Ext(rest)) + ".jpg"
	if r, err := http.Get(art); err != nil || r.StatusCode != 200 {
		t.Fatalf("poster via DLNA: %v %v", err, r)
	}
	var online struct{ Items []struct{ ID, Title string } }
	jsonDo(t, "GET", ubase+"/api/online", nil, "", &online)
	if len(online.Items) != 1 {
		t.Fatalf("online list: %+v", online)
	}
	if r, err := http.Get(ubase + "/api/art/" + online.Items[0].ID); err != nil || r.StatusCode != 200 {
		t.Fatalf("poster via the settings page: %v %v", err, r)
	}
	if posterAuth.Load() {
		t.Fatal("the Delos token was sent to the poster's web site")
	}

	// Delos forgets the token: the client signs in again by itself
	fd.mu.Lock()
	fd.token = "expired-elsewhere"
	fd.mu.Unlock()
	if code := jsonDo(t, "POST", ubase+"/api/rescan", xd, `{}`, nil); code != 200 {
		t.Fatalf("rescan after the token was dropped: %d", code)
	}
	fd.mu.Lock()
	logins := fd.logins
	fd.mu.Unlock()
	if logins < 2 {
		t.Fatalf("the token wasn't renewed (%d sign-ins)", logins)
	}

	// offline from Delos: byte for byte
	jsonDo(t, "POST", ubase+"/api/offline", xd, fmt.Sprintf(`{"ids":[%q]}`, online.Items[0].ID), nil)
	waitFor(t, "the download", func() bool {
		var o struct {
			Items []struct {
				Done  bool
				Error string
			}
		}
		jsonDo(t, "GET", ubase+"/api/offline", nil, "", &o)
		return len(o.Items) == 1 && o.Items[0].Done
	})
	got, _ := os.ReadFile(filepath.Join(dir, "cli", "offline", "Films", "Night Train (2021)", filepath.Base(film)))
	want, _ := os.ReadFile(film)
	if len(got) == 0 || string(got) != string(want) {
		t.Fatalf("downloaded file differs (%d vs %d bytes)", len(got), len(want))
	}
	if posterAuth.Load() {
		t.Fatal("the offline download sent the Delos token to the poster's web site")
	}
}
