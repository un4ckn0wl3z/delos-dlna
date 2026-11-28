package client

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
)

//go:embed web/index.html
var indexHTML []byte

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func httpErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		httpErr(w, 400, "bad request")
		return false
	}
	return true
}

// guard: the settings page controls this computer's files, so
//   - only this computer may use it, unless DELOS_UI_PASSWORD is set (then others sign in with it);
//   - the Host must be ours (no DNS rebinding);
//   - changes need the X-Delos header, which other web sites can't send (no cross-site requests).
func guard(h http.Handler) http.Handler {
	pw := os.Getenv("DELOS_UI_PASSWORD")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		ip := net.ParseIP(host)
		local := ip != nil && ip.IsLoopback()
		if !local {
			if pw == "" {
				http.Error(w, "the delos-dlna settings page only opens on this computer (set DELOS_UI_PASSWORD to allow other devices)", 403)
				return
			}
			_, p, ok := r.BasicAuth()
			if !ok || subtle.ConstantTimeCompare([]byte(p), []byte(pw)) != 1 {
				w.Header().Set("WWW-Authenticate", `Basic realm="delos-dlna"`)
				http.Error(w, "password needed", 401)
				return
			}
		} else {
			hn := r.Host
			if h, _, err := net.SplitHostPort(r.Host); err == nil {
				hn = h
			}
			if hn != "localhost" && net.ParseIP(hn) == nil {
				http.Error(w, "open this page as http://localhost", 403)
				return
			}
		}
		if r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("X-Delos") != "1" {
			http.Error(w, "missing X-Delos header", 403)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func ago(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func (c *Client) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(indexHTML)
	})
	mux.HandleFunc("GET /icon.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(iconPNG)
	})
	mux.HandleFunc("GET /api/status", c.handleStatus)
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Server, Name, Password string }
		if !decode(w, r, &b) {
			return
		}
		if err := c.Login(b.Server, b.Name, b.Password); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		c.handleStatus(w, r)
	})
	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		c.Logout()
		c.handleStatus(w, r)
	})
	mux.HandleFunc("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name        *string   `json:"name"`
			On          *bool     `json:"on"`
			Online      *bool     `json:"online"`
			Hidden      *[]string `json:"hidden"`
			ConvertAt   *string   `json:"convertAt"`
			Fix         *bool     `json:"fix"`
			BadAudio    *[]string `json:"badAudio"`
			AutoCopy    *bool     `json:"autoCopy"`
			Awake       *bool     `json:"awake"`
			DownloadDir *string   `json:"downloadDir"`
			AutoUpdate  *bool     `json:"autoUpdate"`
		}
		if !decode(w, r, &b) {
			return
		}
		if b.DownloadDir != nil && *b.DownloadDir != "" {
			if err := os.MkdirAll(*b.DownloadDir, 0o755); err != nil {
				httpErr(w, 400, "that folder can't be used: "+err.Error())
				return
			}
		}
		restart := false
		c.update(func(s *Settings) {
			if b.Name != nil && strings.TrimSpace(*b.Name) != s.Name {
				s.Name, restart = strings.TrimSpace(*b.Name), true
			}
			if b.Online != nil {
				s.OnlineOff = !*b.Online
			}
			if b.Hidden != nil {
				s.Hidden = *b.Hidden
			}
			if b.ConvertAt != nil && (*b.ConvertAt == "server" || *b.ConvertAt == "here") {
				s.ConvertAt = *b.ConvertAt
			}
			if b.Fix != nil {
				s.NoFix = !*b.Fix
			}
			if b.BadAudio != nil {
				s.BadAudio = *b.BadAudio
			}
			if b.AutoCopy != nil {
				s.AutoCopy = *b.AutoCopy
			}
			if b.Awake != nil {
				s.NoAwake = !*b.Awake
			}
			if b.DownloadDir != nil {
				s.DownloadDir = strings.TrimSpace(*b.DownloadDir)
			}
			if b.On != nil {
				s.Off = !*b.On
			}
			if b.AutoUpdate != nil {
				s.NoAutoUpdate = !*b.AutoUpdate
			}
		})
		st := c.Settings()
		switch {
		case st.Off:
			c.stopDLNA()
		case restart: // TVs read the name from the description: start again so they notice
			c.stopDLNA()
			c.startDLNA()
		default:
			if err := c.startDLNA(); err != nil {
				httpErr(w, 500, err.Error())
				return
			}
		}
		if b.AutoCopy != nil && *b.AutoCopy {
			go c.copies.auto()
		}
		c.handleStatus(w, r)
	})
	mux.HandleFunc("POST /api/folders", func(w http.ResponseWriter, r *http.Request) {
		var f Folder
		if !decode(w, r, &f) {
			return
		}
		p, err := filepath.Abs(strings.TrimSpace(f.Path))
		if st, e := os.Stat(p); err != nil || e != nil || !st.IsDir() {
			httpErr(w, 400, "that folder doesn't exist")
			return
		}
		f.Path = p
		if f.Type == "" {
			f.Type = "auto"
		}
		dup := false
		c.update(func(s *Settings) {
			for _, x := range s.Folders {
				dup = dup || x.Path == p
			}
			if !dup {
				s.Folders = append(s.Folders, f)
			}
		})
		c.local.Scan()
		c.handleStatus(w, r)
	})
	mux.HandleFunc("DELETE /api/folders", func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Query().Get("path")
		c.update(func(s *Settings) {
			out := s.Folders[:0]
			for _, x := range s.Folders {
				if x.Path != p {
					out = append(out, x)
				}
			}
			s.Folders = out
		})
		c.local.Scan()
		c.handleStatus(w, r)
	})
	mux.HandleFunc("GET /api/browse", func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Query().Get("path")
		if p == "" {
			p, _ = os.UserHomeDir()
		}
		p = filepath.Clean(p)
		ents, err := os.ReadDir(p)
		if err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		dirs := []string{}
		for _, e := range ents {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				dirs = append(dirs, e.Name())
			}
		}
		sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i]) < strings.ToLower(dirs[j]) })
		writeJSON(w, 200, map[string]any{"path": p, "parent": filepath.Dir(p), "dirs": dirs, "sep": string(filepath.Separator), "drives": drives()})
	})
	mux.HandleFunc("POST /api/rescan", func(w http.ResponseWriter, r *http.Request) {
		c.local.Scan()
		err := c.refreshOnline()
		if err != nil && err != errNotConnected {
			httpErr(w, 502, err.Error())
			return
		}
		c.handleStatus(w, r)
	})

	// the server's files, to pick some for offline use
	mux.HandleFunc("GET /api/online", func(w http.ResponseWriter, r *http.Request) {
		lib, _ := c.onlineLib()
		if lib == nil {
			writeJSON(w, 200, map[string]any{"items": []any{}, "libraries": []any{}})
			return
		}
		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		only := r.URL.Query().Get("lib")
		state := map[string]string{}
		for _, o := range c.offline.list() {
			switch {
			case o.Done:
				state[o.Item.ID] = "done"
			case o.Active || o.Queued:
				state[o.Item.ID] = "queued"
			case o.Error != "":
				state[o.Item.ID] = "error"
			}
		}
		type row struct {
			ID, Lib, Kind, Title, Show, EpisodeTitle, Artist, Album string
			Year, Season, Episode                                   int
			Size                                                    int64
			Art                                                     bool
			State                                                   string
			Convert                                                 bool
		}
		st := c.Settings()
		var out []row
		for _, it := range lib.Items {
			if only != "" && it.Lib != only {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(it.Title+" "+it.Show+" "+it.EpisodeTitle+" "+it.Artist+" "+it.Album+" "+it.Path), q) {
				continue
			}
			_, _, codec := mainAudio(it.Audio)
			out = append(out, row{it.ID, it.Lib, it.Kind, it.Title, it.Show, it.EpisodeTitle, it.Artist, it.Album, it.Year, it.Season, it.Episode,
				it.Size, it.Art, state[it.ID], it.Kind != "music" && media.NeedsConvert(codec, st.badAudio())})
		}
		sort.SliceStable(out, func(i, j int) bool {
			a, b := out[i], out[j]
			ka, kb := strings.ToLower(firstNon(a.Show, a.Artist, a.Title)), strings.ToLower(firstNon(b.Show, b.Artist, b.Title))
			if ka != kb {
				return ka < kb
			}
			if a.Season != b.Season {
				return a.Season < b.Season
			}
			if a.Episode != b.Episode {
				return a.Episode < b.Episode
			}
			return strings.ToLower(a.Album+a.Title) < strings.ToLower(b.Album+b.Title)
		})
		more := false
		if len(out) > 400 {
			out, more = out[:400], true
		}
		writeJSON(w, 200, map[string]any{"items": out, "libraries": lib.Libraries, "more": more})
	})
	mux.HandleFunc("GET /api/art/{id}", func(w http.ResponseWriter, r *http.Request) {
		// the server's poster, through here (the page can't send the token itself)
		it := c.itemByID(r.PathValue("id"))
		if it == nil {
			http.NotFound(w, r)
			return
		}
		art, auth := c.artFor(it)
		if art == "" {
			http.NotFound(w, r)
			return
		}
		req, _ := http.NewRequestWithContext(r.Context(), "GET", art, nil)
		if auth {
			for k, v := range c.authHeaders() {
				req.Header.Set(k, v)
			}
		}
		resp, err := httpc.Do(req)
		if err != nil {
			http.Error(w, "server unreachable", 502)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		w.Header().Set("Cache-Control", "private, max-age=86400")
		w.WriteHeader(resp.StatusCode)
		buf := make([]byte, 64<<10)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				w.Write(buf[:n])
			}
			if err != nil {
				break
			}
		}
	})
	mux.HandleFunc("GET /api/offline", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"items": c.offline.list(), "dir": c.downloadDir()})
	})
	mux.HandleFunc("POST /api/offline", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ IDs []string }
		if !decode(w, r, &b) {
			return
		}
		if err := c.offline.Add(b.IDs); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("DELETE /api/offline/{id}", func(w http.ResponseWriter, r *http.Request) {
		c.offline.Remove(r.PathValue("id"))
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/offline/{id}/retry", func(w http.ResponseWriter, r *http.Request) {
		c.offline.Retry(r.PathValue("id"))
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/copies", func(w http.ResponseWriter, r *http.Request) {
		rows, st := c.copies.rows()
		if rows == nil {
			rows = []copyRow{}
		}
		writeJSON(w, 200, map[string]any{"rows": rows, "state": st})
	})
	mux.HandleFunc("POST /api/copies", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Keys []string }
		if !decode(w, r, &b) {
			return
		}
		if err := c.copies.Make(b.Keys); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("POST /api/copies/cancel", func(w http.ResponseWriter, r *http.Request) {
		c.copies.Cancel()
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("DELETE /api/copies", func(w http.ResponseWriter, r *http.Request) {
		c.copies.Delete(r.URL.Query().Get("key"))
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	c.play.routes(mux)
	mux.HandleFunc("GET /api/update", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, c.upd.Status())
	})
	mux.HandleFunc("POST /api/update/check", func(w http.ResponseWriter, r *http.Request) {
		if err := c.upd.Check(); err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		writeJSON(w, 200, c.upd.Status())
	})
	mux.HandleFunc("POST /api/update/install", func(w http.ResponseWriter, r *http.Request) {
		if !c.upd.Status().Available {
			httpErr(w, 400, "already up to date")
			return
		}
		errc := make(chan error, 1)
		go func() { errc <- c.upd.Install() }()
		select {
		case err := <-errc:
			httpErr(w, 500, err.Error())
		case <-time.After(300 * time.Millisecond):
			writeJSON(w, 202, map[string]bool{"installing": true})
		}
	})
	mux.HandleFunc("POST /api/ffmpeg", func(w http.ResponseWriter, r *http.Request) {
		go func() {
			if err := c.ff.Download(); err != nil {
				c.logf("ffmpeg download: %v", err)
			} else {
				c.logf("ffmpeg is ready: %s", c.ff.Version())
				c.local.Scan()
				c.touch()
			}
		}()
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	return guard(mux)
}

func (c *Client) handleStatus(w http.ResponseWriter, r *http.Request) {
	st := c.Settings()
	c.mu.Lock()
	d := c.dlna
	onlineAt, logs := c.onlineAt, append([]string(nil), c.logs...)
	c.mu.Unlock()
	dl := map[string]any{"running": false}
	if d != nil && d.Running() {
		var tvs []map[string]any
		for ip, t := range d.Clients() {
			tvs = append(tvs, map[string]any{"ip": ip, "seen": t.Unix()})
		}
		sort.Slice(tvs, func(i, j int) bool { return tvs[i]["seen"].(int64) > tvs[j]["seen"].(int64) })
		dl = map[string]any{"running": true, "port": d.BoundPort(), "addresses": d.Addresses(), "tvs": tvs, "watching": d.Watching(), "converting": d.Converting()}
	}
	lib, onlineErr := c.onlineLib()
	var libs []map[string]any
	if lib != nil {
		counts := map[string]int{}
		for _, it := range lib.Items {
			counts[it.Lib]++
		}
		hidden := map[string]bool{}
		for _, h := range st.Hidden {
			hidden[h] = true
		}
		for _, l := range lib.Libraries {
			libs = append(libs, map[string]any{"id": l.ID, "name": l.Name, "type": l.Type, "items": counts[l.ID], "shown": !hidden[l.ID]})
		}
	}
	scanning, progress, last, n := c.local.status()
	folders := []map[string]any{}
	per := map[string]int{}
	for _, it := range c.local.list() {
		for _, f := range st.Folders {
			if strings.HasPrefix(it.File, f.Path) {
				per[f.Path]++
				break
			}
		}
	}
	for _, f := range st.Folders {
		folders = append(folders, map[string]any{"path": f.Path, "type": f.Type, "items": per[f.Path]})
	}
	convert := 0
	for _, e := range c.build(false) {
		if e.Convert {
			convert++
		}
	}
	ffp, _ := c.ff.Paths()
	ffDl, ffErr := c.ff.State()
	if len(logs) > 30 {
		logs = logs[len(logs)-30:]
	}
	writeJSON(w, 200, map[string]any{
		"version": c.cfg.Version, "name": c.name(), "dlna": dl,
		"server": map[string]any{"url": st.Server, "user": st.User, "connected": st.Token != "", "error": onlineErr, "at": ago(onlineAt), "libraries": libs,
			"kind": firstNon(st.Kind, "delos-dlna"), "version": st.ServerVersion, "offline": !(st.Kind == kindDelos && st.NoOffline)},
		"local": map[string]any{"folders": folders, "scanning": scanning, "progress": progress, "last": ago(last), "items": n},
		"offline": func() map[string]any {
			done, queued := 0, 0
			for _, o := range c.offline.list() {
				if o.Done {
					done++
				} else if o.Queued || o.Active {
					queued++
				}
			}
			return map[string]any{"done": done, "queued": queued, "dir": c.downloadDir()}
		}(),
		"convert": convert,
		"ffmpeg":  map[string]any{"path": ffp, "version": c.ff.Version(), "downloading": ffDl, "error": ffErr, "canDownload": len(media.DownloadURLs()) > 0},
		"settings": map[string]any{"convertAt": firstNon(st.ConvertAt, "server"), "fix": !st.NoFix, "badAudio": st.badAudio(), "autoCopy": st.AutoCopy,
			"awake": !st.NoAwake, "online": !st.OnlineOff, "on": !st.Off, "name": st.Name, "downloadDir": st.DownloadDir, "autoUpdate": !st.NoAutoUpdate},
		"logs": logs,
	})
}
