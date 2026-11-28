// Package server is the delos-dlna server: it keeps the online library (folders on
// a seedbox or NAS), reads what's in the files, fetches posters and titles from TMDB,
// signs users and their clients in, and streams the files — as they are (with byte
// ranges) or with the audio converted to AC3 for TVs that can't play DTS / TrueHD.
package server

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
	"github.com/un4ckn0wl3z/delos-dlna/internal/update"
)

//go:embed web/index.html
var indexHTML []byte

type Config struct {
	Addr    string // e.g. ":8220"
	DataDir string
	Version string
}

type Server struct {
	cfg     Config
	dataDir string
	store   *store
	idx     *index
	ff      *media.FFmpeg
	setup   string // one-time code to create the first admin (printed in the log)

	mu      sync.Mutex
	streams map[int64]*activeStream
	upd     *update.Updater
	tor     *torrents
	nextID  int64
	convSem chan struct{}
}

type activeStream struct {
	ID      int64  `json:"id"`
	User    string `json:"user"`
	Device  string `json:"device,omitempty"`
	Title   string `json:"title"`
	Convert bool   `json:"convert"`
	Started int64  `json:"started"`
	IP      string `json:"ip"`
}

func (s *Server) logf(f string, a ...any) { log.Printf(f, a...) }

func (s *Server) libPath(id string) string {
	for _, l := range s.store.Settings().Libraries {
		if l.ID == id {
			return l.Path
		}
	}
	return ""
}

func New(cfg Config) (*Server, error) {
	st, err := openStore(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, dataDir: cfg.DataDir, store: st, streams: map[int64]*activeStream{}}
	s.tor = newTorrents(s)
	s.upd = &update.Updater{Version: cfg.Version, Logf: s.logf,
		Auto: func() bool { return !s.store.Settings().NoAutoUpdate },
		Busy: func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.streams) > 0 }}
	s.ff = media.NewFFmpeg(filepath.Join(cfg.DataDir, "ffmpeg"))
	s.idx = newIndex(s)
	max := st.Settings().MaxConversions
	if max <= 0 {
		max = 3
	}
	s.convSem = make(chan struct{}, max)
	return s, nil
}

// AddUser for the command line ("delos-dlna server useradd").
// AddLibrary adds a folder of the server as a library (auto | movies | tv | music).
func (s *Server) AddLibrary(name, path, typ string) (Library, error) {
	b := Library{Name: strings.TrimSpace(name), Path: strings.TrimSpace(path), Type: typ}
	if b.Name == "" || b.Path == "" {
		return b, errors.New("a library needs a name and a folder")
	}
	if st, err := os.Stat(b.Path); err != nil || !st.IsDir() {
		return b, errors.New("that folder doesn't exist on the server (or can't be read)")
	}
	b.Path, _ = filepath.Abs(b.Path)
	switch b.Type {
	case "auto", "movies", "tv", "music":
	default:
		b.Type = "auto"
	}
	dup := false
	err := s.store.UpdateSettings(func(st *Settings) {
		for _, l := range st.Libraries {
			dup = dup || l.Path == b.Path
		}
		if dup {
			return
		}
		base := strings.Trim(reLibID.ReplaceAllString(strings.ToLower(b.Name), "-"), "-")
		if base == "" {
			base = "lib"
		}
		id := base
		for n := 2; ; n++ {
			taken := false
			for _, l := range st.Libraries {
				taken = taken || l.ID == id
			}
			if !taken {
				break
			}
			id = base + "-" + strconv.Itoa(n)
		}
		b.ID = id
		st.Libraries = append(st.Libraries, b)
	})
	if err == nil && dup {
		err = errors.New("that folder is already a library")
	}
	return b, err
}

func (s *Server) AddUser(name, pw string, admin bool) error { return s.store.AddUser(name, pw, admin) }

func (s *Server) Run(ctx context.Context) error {
	if !s.store.HasUsers() {
		b := make([]byte, 4)
		rand.Read(b)
		s.setup = strings.ToUpper(hex.EncodeToString(b))
		s.logf("first start: open this server in a browser and create the admin account with the setup code %s", s.setup)
	}
	if p, _ := s.ff.Paths(); p == "" {
		s.logf("ffmpeg not found: install it (or press \"Download ffmpeg\" in the web page) — needed to read files and convert audio")
	}
	s.idx.Scan()
	go func() {
		t := time.NewTicker(30 * time.Minute)
		defer t.Stop()
		reload := time.NewTicker(5 * time.Second)
		defer reload.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.idx.Scan()
			case <-reload.C:
				if s.store.Reload() { // a library added with `libadd`
					s.idx.Scan()
				}
			}
		}
	}()
	srv := &http.Server{Addr: s.cfg.Addr, Handler: s.routes(), ReadHeaderTimeout: 20 * time.Second}
	ln, err := update.Listen("tcp", s.cfg.Addr)
	if err != nil {
		return err
	}
	go s.upd.Loop(ctx)
	go s.tor.loop(ctx.Done())
	s.logf("delos-dlna server %s on %s (data in %s)", s.cfg.Version, ln.Addr(), s.dataDir)
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		srv.Shutdown(c)
		cancel()
	}()
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// ------------------------------------------------------------------ helpers

type ctxKey struct{}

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
		httpErr(w, 400, "bad request: "+err.Error())
		return false
	}
	return true
}

func clientIP(r *http.Request) string {
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	return h
}

func tokenOf(r *http.Request) string {
	if a := r.Header.Get("Authorization"); strings.HasPrefix(a, "Bearer ") {
		return strings.TrimSpace(a[7:])
	}
	if c, err := r.Cookie("dd_token"); err == nil {
		return c.Value
	}
	return r.URL.Query().Get("t")
}

func userOf(r *http.Request) *User {
	u, _ := r.Context().Value(ctxKey{}).(*User)
	return u
}

func (s *Server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.store.Check(tokenOf(r), clientIP(r))
		if u == nil {
			httpErr(w, 401, "sign in first")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
	}
}

func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return s.auth(func(w http.ResponseWriter, r *http.Request) {
		if !userOf(r).Admin {
			httpErr(w, 403, "admins only")
			return
		}
		h(w, r)
	})
}

// allowed: the libraries u may see (nil = all).
func allowed(u *User) map[string]bool {
	if u.Admin || len(u.Libraries) == 0 {
		return nil
	}
	m := map[string]bool{}
	for _, l := range u.Libraries {
		m[l] = true
	}
	return m
}

func (s *Server) itemFor(w http.ResponseWriter, r *http.Request) (*Item, string) {
	id := r.PathValue("file")
	if i := strings.IndexByte(id, '.'); i >= 0 {
		id = id[:i]
	}
	it := s.idx.get(id)
	if it != nil {
		if a := allowed(userOf(r)); a != nil && !a[it.Lib] {
			it = nil
		}
	}
	if it == nil {
		httpErr(w, 404, "no such file")
		return nil, ""
	}
	root := s.libPath(it.Lib)
	if root == "" {
		httpErr(w, 404, "no such file")
		return nil, ""
	}
	return it, filepath.Join(root, filepath.FromSlash(it.Path))
}

func (s *Server) track(r *http.Request, it *Item, convert bool) func() {
	u := userOf(r)
	s.mu.Lock()
	s.nextID++
	id := s.nextID
	title := it.Title
	if it.Kind == "episode" && it.EpisodeTitle != "" {
		title += " · " + it.EpisodeTitle
	}
	s.streams[id] = &activeStream{ID: id, User: u.Name, Device: r.Header.Get("X-Device"), Title: title, Convert: convert, Started: time.Now().Unix(), IP: clientIP(r)}
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.streams, id)
		s.mu.Unlock()
	}
}

// ------------------------------------------------------------------ routes

var reLibID = regexp.MustCompile(`[^a-z0-9]+`)

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(indexHTML)
	})
	mux.HandleFunc("GET /api/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"app": "delos-dlna", "version": s.cfg.Version, "setup": !s.store.HasUsers()})
	})
	mux.HandleFunc("POST /api/setup", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Code, Name, Password string }
		if !decode(w, r, &b) {
			return
		}
		if s.store.HasUsers() {
			httpErr(w, 409, "this server is already set up")
			return
		}
		if s.setup == "" || !strings.EqualFold(strings.TrimSpace(b.Code), s.setup) {
			httpErr(w, 403, "wrong setup code — it's in the server's log")
			return
		}
		if err := s.store.AddUser(b.Name, b.Password, true); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		s.setup = ""
		s.login(w, r, b.Name, b.Password, "browser", true)
	})
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name, Password, Device string
			Web                    bool
		}
		if !decode(w, r, &b) {
			return
		}
		s.login(w, r, b.Name, b.Password, b.Device, b.Web)
	})
	mux.HandleFunc("POST /api/logout", s.auth(func(w http.ResponseWriter, r *http.Request) {
		s.store.RevokeToken(tokenOf(r))
		http.SetCookie(w, &http.Cookie{Name: "dd_token", Value: "", Path: "/", MaxAge: -1})
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("GET /api/me", s.auth(func(w http.ResponseWriter, r *http.Request) {
		u := userOf(r)
		writeJSON(w, 200, map[string]any{"name": u.Name, "admin": u.Admin, "version": s.cfg.Version})
	}))
	mux.HandleFunc("POST /api/password", s.auth(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Old, New string }
		if !decode(w, r, &b) {
			return
		}
		u := s.store.User(userOf(r).Name)
		if u == nil || !checkPassword(u.Hash, b.Old) {
			httpErr(w, 403, "the current password is wrong")
			return
		}
		if len(b.New) < 6 {
			httpErr(w, 400, "passwords need at least 6 characters")
			return
		}
		s.store.UpdateUser(u.Name, func(x *User) error { x.Hash = hashPassword(b.New); return nil })
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))

	// the library, as a client sees it
	mux.HandleFunc("GET /api/library", s.auth(func(w http.ResponseWriter, r *http.Request) {
		a := allowed(userOf(r))
		var libs []map[string]string
		for _, l := range s.store.Settings().Libraries {
			if a == nil || a[l.ID] {
				libs = append(libs, map[string]string{"id": l.ID, "name": l.Name, "type": l.Type})
			}
		}
		_, _, last, _ := s.idx.status()
		writeJSON(w, 200, map[string]any{"libraries": libs, "items": s.idx.list(a), "scanned": last.Unix()})
	}))
	mux.HandleFunc("GET /api/art/{file}", s.auth(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("file")
		if i := strings.IndexByte(id, '.'); i >= 0 {
			id = id[:i]
		}
		s.idx.mu.RLock()
		it := s.idx.items[id]
		f := ""
		if it != nil {
			if a := allowed(userOf(r)); a == nil || a[it.Lib] {
				f = it.ArtFile
			}
		}
		s.idx.mu.RUnlock()
		if f == "" {
			httpErr(w, 404, "no picture")
			return
		}
		w.Header().Set("Cache-Control", "private, max-age=86400")
		http.ServeFile(w, r, f)
	}))
	mux.HandleFunc("GET /api/stream/{file}", s.auth(s.handleStream))
	mux.HandleFunc("HEAD /api/stream/{file}", s.auth(s.handleStream))
	mux.HandleFunc("GET /api/convert/{file}", s.auth(s.handleConvert))

	// admin
	mux.HandleFunc("GET /api/admin/status", s.admin(s.handleStatus))
	mux.HandleFunc("POST /api/admin/scan", s.admin(func(w http.ResponseWriter, r *http.Request) {
		s.idx.Scan()
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/admin/libraries", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var b Library
		if !decode(w, r, &b) {
			return
		}
		l, err := s.AddLibrary(b.Name, b.Path, b.Type)
		if err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		s.idx.Scan()
		writeJSON(w, 200, l)
	}))
	mux.HandleFunc("POST /api/admin/libraries/{id}", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name *string `json:"name"`
			Type *string `json:"type"`
		}
		if !decode(w, r, &b) {
			return
		}
		s.store.UpdateSettings(func(st *Settings) {
			for i := range st.Libraries {
				if st.Libraries[i].ID == r.PathValue("id") {
					if b.Name != nil && strings.TrimSpace(*b.Name) != "" {
						st.Libraries[i].Name = strings.TrimSpace(*b.Name)
					}
					if b.Type != nil {
						st.Libraries[i].Type = *b.Type
					}
				}
			}
		})
		s.idx.Scan()
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("DELETE /api/admin/libraries/{id}", s.admin(func(w http.ResponseWriter, r *http.Request) {
		s.store.UpdateSettings(func(st *Settings) {
			out := st.Libraries[:0]
			for _, l := range st.Libraries {
				if l.ID != r.PathValue("id") {
					out = append(out, l)
				}
			}
			st.Libraries = out
		})
		s.idx.Scan()
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	// folders on the server, to pick a library's folder
	mux.HandleFunc("GET /api/admin/browse", s.admin(func(w http.ResponseWriter, r *http.Request) {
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
		writeJSON(w, 200, map[string]any{"path": p, "parent": filepath.Dir(p), "dirs": dirs, "sep": string(filepath.Separator)})
	}))
	mux.HandleFunc("POST /api/admin/settings", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			TMDBKey        *string  `json:"tmdbKey"`
			TMDBLang       *string  `json:"tmdbLang"`
			MaxConversions *int     `json:"maxConversions"`
			AutoUpdate     *bool    `json:"autoUpdate"`
			RTorrent       *string  `json:"rtorrent"`
			RTorrentOn     *bool    `json:"rtorrentOn"`
			SeedRatio      *float64 `json:"seedRatio"`
			SeedHours      *float64 `json:"seedHours"`
			SeedAction     *string  `json:"seedAction"`
		}
		if !decode(w, r, &b) {
			return
		}
		rescan := false
		s.store.UpdateSettings(func(st *Settings) {
			if b.TMDBKey != nil && *b.TMDBKey != st.TMDBKey {
				st.TMDBKey, rescan = strings.TrimSpace(*b.TMDBKey), true
			}
			if b.TMDBLang != nil && *b.TMDBLang != st.TMDBLang {
				st.TMDBLang, rescan = strings.TrimSpace(*b.TMDBLang), true
			}
			if b.MaxConversions != nil && *b.MaxConversions >= 1 && *b.MaxConversions <= 20 {
				st.MaxConversions = *b.MaxConversions
			}
			if b.AutoUpdate != nil {
				st.NoAutoUpdate = !*b.AutoUpdate
			}
			if b.RTorrent != nil {
				st.RTorrent = strings.TrimSpace(*b.RTorrent)
			}
			if b.RTorrentOn != nil {
				st.RTorrentOff = !*b.RTorrentOn
			}
			if b.SeedRatio != nil && *b.SeedRatio >= 0 {
				st.SeedRatio = *b.SeedRatio
			}
			if b.SeedHours != nil && *b.SeedHours >= 0 {
				st.SeedHours = *b.SeedHours
			}
			if b.SeedAction != nil && (*b.SeedAction == "stop" || *b.SeedAction == "remove") {
				st.SeedAction = *b.SeedAction
			}
		})
		if b.RTorrent != nil || b.RTorrentOn != nil {
			s.tor.reset()
		}
		if rescan {
			s.idx.mu.Lock()
			s.idx.meta = map[string]*Meta{} // new key or language: fetch titles again
			s.idx.mu.Unlock()
			s.idx.Scan()
		}
		s.handleStatus(w, r)
	}))
	s.torrentRoutes(mux)
	mux.HandleFunc("GET /api/admin/update", s.admin(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, s.upd.Status())
	}))
	mux.HandleFunc("POST /api/admin/update/check", s.admin(func(w http.ResponseWriter, r *http.Request) {
		if err := s.upd.Check(); err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		writeJSON(w, 200, s.upd.Status())
	}))
	mux.HandleFunc("POST /api/admin/update/install", s.admin(func(w http.ResponseWriter, r *http.Request) {
		installUpdate(w, s.upd)
	}))
	mux.HandleFunc("POST /api/admin/ffmpeg", s.admin(func(w http.ResponseWriter, r *http.Request) {
		go func() {
			if err := s.ff.Download(); err != nil {
				s.logf("ffmpeg download: %v", err)
			} else {
				s.idx.Scan()
			}
		}()
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("GET /api/admin/users", s.admin(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"users": s.store.Users(), "tokens": s.store.Tokens()})
	}))
	mux.HandleFunc("POST /api/admin/users", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Name, Password string
			Admin          bool
		}
		if !decode(w, r, &b) {
			return
		}
		if err := s.store.AddUser(strings.TrimSpace(b.Name), b.Password, b.Admin); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("POST /api/admin/users/{name}", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Password  *string   `json:"password"`
			Admin     *bool     `json:"admin"`
			Libraries *[]string `json:"libraries"`
		}
		if !decode(w, r, &b) {
			return
		}
		err := s.store.UpdateUser(r.PathValue("name"), func(u *User) error {
			if b.Password != nil {
				if len(*b.Password) < 6 {
					return errors.New("passwords need at least 6 characters")
				}
				u.Hash = hashPassword(*b.Password)
			}
			if b.Admin != nil {
				u.Admin = *b.Admin
			}
			if b.Libraries != nil {
				u.Libraries = *b.Libraries
			}
			return nil
		})
		if err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("DELETE /api/admin/users/{name}", s.admin(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.PathValue("name"), userOf(r).Name) {
			httpErr(w, 400, "you can't delete yourself")
			return
		}
		if err := s.store.DeleteUser(r.PathValue("name")); err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	mux.HandleFunc("DELETE /api/admin/tokens/{hash}", s.admin(func(w http.ResponseWriter, r *http.Request) {
		s.store.Revoke(r.PathValue("hash"))
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	return mux
}

// installUpdate starts the install; the page then waits for the new version to answer.
func installUpdate(w http.ResponseWriter, u *update.Updater) {
	if !u.Status().Available {
		httpErr(w, 400, "already up to date")
		return
	}
	errc := make(chan error, 1)
	go func() { errc <- u.Install() }()
	select {
	case err := <-errc:
		httpErr(w, 500, err.Error())
	case <-time.After(300 * time.Millisecond):
		writeJSON(w, 202, map[string]bool{"installing": true})
	}
}

func (s *Server) login(w http.ResponseWriter, r *http.Request, name, pw, device string, web bool) {
	tok, u, err := s.store.Login(strings.TrimSpace(name), pw, device, clientIP(r))
	if err != nil {
		httpErr(w, 401, err.Error())
		return
	}
	if web {
		http.SetCookie(w, &http.Cookie{Name: "dd_token", Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 365 * 86400})
	}
	writeJSON(w, 200, map[string]any{"token": tok, "name": u.Name, "admin": u.Admin})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	st := s.store.Settings()
	counts := s.idx.counts()
	var libs []map[string]any
	for _, l := range st.Libraries {
		libs = append(libs, map[string]any{"id": l.ID, "name": l.Name, "path": l.Path, "type": l.Type, "items": counts[l.ID]})
	}
	scanning, progress, last, lastErr := s.idx.status()
	s.mu.Lock()
	streams := make([]*activeStream, 0, len(s.streams))
	for _, a := range s.streams {
		streams = append(streams, a)
	}
	s.mu.Unlock()
	sort.Slice(streams, func(i, j int) bool { return streams[i].ID < streams[j].ID })
	ffp, _ := s.ff.Paths()
	ffDl, ffErr := s.ff.State()
	maxc := st.MaxConversions
	if maxc <= 0 {
		maxc = 3
	}
	writeJSON(w, 200, map[string]any{
		"version": s.cfg.Version, "libraries": libs, "scanning": scanning, "progress": progress, "lastScan": last.Unix(), "scanError": lastErr,
		"tmdbKey": st.TMDBKey != "", "tmdbLang": st.TMDBLang, "maxConversions": maxc, "update": s.upd.Status(),
		"ffmpeg":  map[string]any{"path": ffp, "version": s.ff.Version(), "downloading": ffDl, "error": ffErr, "canDownload": len(media.DownloadURLs()) > 0},
		"streams": streams,
	})
}

// ------------------------------------------------------------------ streaming

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	it, abs := s.itemFor(w, r)
	if it == nil {
		return
	}
	f, err := os.Open(abs)
	if err != nil {
		httpErr(w, 404, "the file is gone")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	if r.Method == "GET" && r.Header.Get("X-Probe") == "" {
		defer s.track(r, it, false)()
	}
	w.Header().Set("Content-Type", media.Mime(abs))
	w.Header().Set("Accept-Ranges", "bytes")
	http.ServeContent(w, r, "", st.ModTime(), f)
}

// handleConvert: the file with its audio as AC3 (video copied), live Matroska from ?ss= seconds.
// ?a= audio track (default: the main one), ?ch= channels.
func (s *Server) handleConvert(w http.ResponseWriter, r *http.Request) {
	it, abs := s.itemFor(w, r)
	if it == nil {
		return
	}
	ff, _ := s.ff.Paths()
	if ff == "" {
		httpErr(w, 503, "ffmpeg isn't installed on the server")
		return
	}
	q := r.URL.Query()
	start, _ := strconv.ParseFloat(q.Get("ss"), 64)
	if start < 0 || (it.Duration > 0 && start > it.Duration) {
		start = 0
	}
	a := media.Info{Audio: it.Audio}
	main, _ := a.MainAudio()
	idx, ch := main.Index, main.Channels
	if v, err := strconv.Atoi(q.Get("a")); err == nil && v >= 0 {
		idx = v
		for _, x := range it.Audio {
			if x.Index == v {
				ch = x.Channels
			}
		}
	}
	if v, err := strconv.Atoi(q.Get("ch")); err == nil && v > 0 {
		ch = v
	}
	select {
	case s.convSem <- struct{}{}:
		defer func() { <-s.convSem }()
	default:
		httpErr(w, 503, "the server is converting as many files as it may right now")
		return
	}
	defer s.track(r, it, true)()
	cmd := exec.CommandContext(r.Context(), ff, media.LiveArgs(abs, nil, start, idx, ch, it.Ext == "mkv")...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	var stderr strings.Builder
	cmd.Stderr = &capped{b: &stderr, n: 4000}
	if err := cmd.Start(); err != nil {
		httpErr(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "video/x-matroska")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	fl, _ := w.(http.Flusher)
	buf := make([]byte, 128<<10)
	for {
		n, rerr := out.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				break
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if rerr != nil {
			break
		}
	}
	cmd.Process.Kill()
	if err := cmd.Wait(); err != nil && r.Context().Err() == nil && stderr.Len() > 0 {
		s.logf("convert %s: %s", it.Path, strings.TrimSpace(stderr.String()))
	}
}

type capped struct {
	b *strings.Builder
	n int
}

func (c *capped) Write(p []byte) (int, error) {
	if c.n > 0 {
		k := len(p)
		if k > c.n {
			k = c.n
		}
		c.b.Write(p[:k])
		c.n -= k
	}
	return len(p), nil
}
