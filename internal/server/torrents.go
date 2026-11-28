package server

// Torrents through rtorrent, like Delos: the admin adds a magnet link or a .torrent file and
// picks a library; rtorrent downloads it into that library's folder. Files of a torrent that
// isn't finished are left out of the library, which is scanned again when it finishes.
// Seeding rules (ratio / hours) stop or remove torrents added from here once they're met.

import (
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type torrents struct {
	s          *Server
	mu         sync.Mutex
	detected   string // endpoint found by itself
	detectedAt time.Time
	version    string
	err        string
	complete   map[string]bool // hash → finished (seen by the last poll)
	partial    []string        // data paths of unfinished torrents
	polled     bool
	manual     map[string]bool // started again by hand: the seeding rules leave them alone
}

func newTorrents(s *Server) *torrents {
	return &torrents{s: s, complete: map[string]bool{}, manual: map[string]bool{}}
}

// rt: the rtorrent to talk to — the address in Settings, or one found on this machine.
func (t *torrents) rt() (*RTorrent, error) {
	st := t.s.store.Settings()
	if st.RTorrentOff {
		return nil, errors.New("rtorrent is switched off (Settings)")
	}
	if ep := strings.TrimSpace(st.RTorrent); ep != "" {
		return &RTorrent{Endpoint: ep}, nil
	}
	if ep := os.Getenv("DELOS_RTORRENT"); ep != "" { // the rtorrent the installer set up
		return &RTorrent{Endpoint: ep}, nil
	}
	t.mu.Lock()
	ep, at := t.detected, t.detectedAt
	t.mu.Unlock()
	if ep == "" && time.Since(at) > 2*time.Minute {
		ep = DetectRTorrent()
		t.mu.Lock()
		t.detected, t.detectedAt = ep, time.Now()
		t.mu.Unlock()
	}
	if ep == "" {
		return nil, errors.New("no rtorrent found on this machine — enter its address in Settings (socket path, host:port or http(s)://…/RPC2)")
	}
	return &RTorrent{Endpoint: ep}, nil
}

// reset: the address changed — find and ask it again.
func (t *torrents) reset() {
	t.mu.Lock()
	t.detected, t.detectedAt, t.version, t.err, t.polled = "", time.Time{}, "", "", false
	t.mu.Unlock()
	go t.poll()
}

// skip: files of an unfinished torrent (the scanner leaves them out).
func (t *torrents) skip(p string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, x := range t.partial {
		if p == x {
			return true
		}
	}
	return false
}

// loop polls rtorrent every 20 s: rescan when a torrent into a library finishes, apply the seeding rules.
func (t *torrents) loop(done <-chan struct{}) {
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		t.poll()
		select {
		case <-done:
			return
		case <-tick.C:
		}
	}
}

func (t *torrents) poll() {
	rt, err := t.rt()
	var items []rtItem
	if err == nil {
		items, err = rt.List()
	}
	t.mu.Lock()
	if err != nil {
		t.err, t.version, t.partial = err.Error(), "", nil
		if t.s.store.Settings().RTorrent == "" {
			t.detected = "" // look again later
		}
		t.mu.Unlock()
		return
	}
	t.err = ""
	if t.version == "" {
		t.mu.Unlock()
		v, _ := rt.Version()
		t.mu.Lock()
		t.version = v
	}
	finished := false
	var partial []string
	now := map[string]bool{}
	for _, it := range items {
		now[it.Hash] = it.Complete
		if !it.Complete {
			if p := it.dataPath(); p != "" {
				partial = append(partial, filepath.Clean(p))
			}
		} else if t.polled && !t.complete[it.Hash] && t.s.libraryOf(it.dataPath()) != "" {
			finished = true
		}
	}
	t.complete, t.partial, t.polled = now, partial, true
	t.mu.Unlock()
	if finished {
		t.s.logf("a torrent finished: reading the library again")
		t.s.idx.Scan()
	}
	t.seedRules(rt, items)
}

func (t *torrents) seedRules(rt *RTorrent, items []rtItem) {
	st := t.s.store.Settings()
	if st.SeedRatio <= 0 && st.SeedHours <= 0 {
		return
	}
	for _, it := range items {
		t.mu.Lock()
		manual := t.manual[it.Hash]
		t.mu.Unlock()
		if it.Label != rtLabel || !it.Complete || !it.Started || manual {
			continue
		}
		byRatio := st.SeedRatio > 0 && it.Ratio >= st.SeedRatio
		byTime := st.SeedHours > 0 && it.FinishedAt > 0 && time.Since(time.Unix(it.FinishedAt, 0)) >= time.Duration(st.SeedHours*float64(time.Hour))
		if !byRatio && !byTime {
			continue
		}
		var err error
		if st.SeedAction == "remove" {
			err = rt.Erase(it.Hash) // the files stay
		} else {
			err = rt.Do(it.Hash, "stop")
		}
		if err == nil {
			t.s.logf("seeding rule met for %q (ratio %.2f): %s", it.Name, it.Ratio, firstNonEmpty(st.SeedAction, "stop"))
		}
	}
}

func firstNonEmpty(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}

// libraryOf: the library a path lies in ("" = none).
func (s *Server) libraryOf(p string) string {
	if p == "" {
		return ""
	}
	for _, l := range s.store.Settings().Libraries {
		if rel, err := filepath.Rel(l.Path, p); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return l.ID
		}
	}
	return ""
}

// dataPath: where a torrent's files are. rtorrent clears d.base_path while a
// torrent is closed, so fall back to d.directory (+ name for single files).
func (it rtItem) dataPath() string {
	if it.BasePath != "" {
		return it.BasePath
	}
	if it.Dir == "" {
		return ""
	}
	if it.Multi {
		return it.Dir
	}
	return filepath.Join(it.Dir, it.Name)
}

// deletablePath refuses anything that isn't clearly this torrent's own data.
func (s *Server) deletablePath(p, name string) (string, error) {
	if p == "" || name == "" {
		return "", errors.New("rtorrent doesn't say where this torrent's files are")
	}
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) || filepath.Base(p) != name {
		return "", errors.New("refusing to delete " + p + ": it doesn't look like this torrent's own folder or file")
	}
	home, _ := os.UserHomeDir()
	protected := []string{"/", home, filepath.Dir(home), s.dataDir}
	for _, l := range s.store.Settings().Libraries {
		protected = append(protected, l.Path)
	}
	for _, x := range protected {
		if x != "" && filepath.Clean(x) == p {
			return "", errors.New("refusing to delete " + p)
		}
	}
	if strings.Count(p, string(filepath.Separator)) < 2 {
		return "", errors.New("refusing to delete " + p)
	}
	return p, nil
}

type torrentView struct {
	Hash     string  `json:"hash"`
	Name     string  `json:"name"`
	Status   string  `json:"status"`
	Size     int64   `json:"size"`
	Done     int64   `json:"done"`
	Ratio    float64 `json:"ratio"`
	Up       int64   `json:"up"`
	Down     int64   `json:"down"`
	Peers    int     `json:"peers"`
	Seeds    int     `json:"seeds"`
	Path     string  `json:"path"`
	Lib      string  `json:"lib,omitempty"`
	Ours     bool    `json:"ours"`
	Message  string  `json:"message,omitempty"`
	Added    int64   `json:"added"`
	Finished int64   `json:"finished"`
}

var torrentActions = map[string]bool{"start": true, "stop": true, "pause": true, "resume": true, "recheck": true}

func (s *Server) torrentRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/torrents", s.admin(func(w http.ResponseWriter, r *http.Request) {
		st := s.store.Settings()
		rt, err := s.tor.rt()
		var items []rtItem
		if err == nil {
			items, err = rt.List()
		}
		s.tor.mu.Lock()
		info := map[string]any{"off": st.RTorrentOff, "address": st.RTorrent, "found": firstNonEmpty(os.Getenv("DELOS_RTORRENT"), s.tor.detected), "version": s.tor.version}
		s.tor.mu.Unlock()
		out := map[string]any{"rtorrent": info, "torrents": []torrentView{},
			"seed": map[string]any{"ratio": st.SeedRatio, "hours": st.SeedHours, "action": firstNonEmpty(st.SeedAction, "stop")}}
		if err != nil {
			out["error"] = err.Error()
			writeJSON(w, 200, out)
			return
		}
		names := map[string]string{}
		for _, l := range st.Libraries {
			names[l.ID] = l.Name
		}
		list := make([]torrentView, 0, len(items))
		for _, it := range items {
			list = append(list, torrentView{Hash: it.Hash, Name: it.Name, Status: it.Status(), Size: it.Size, Done: it.Done, Ratio: it.Ratio,
				Up: it.UpRate, Down: it.DownRate, Peers: it.Peers, Seeds: it.Seeds, Path: it.dataPath(), Lib: names[s.libraryOf(it.dataPath())],
				Ours: it.Label == rtLabel, Message: it.Message, Added: it.StartedAt, Finished: it.FinishedAt})
		}
		sort.Slice(list, func(a, b int) bool { return list[a].Added > list[b].Added })
		out["torrents"] = list
		if th, err := rt.Throttle(); err == nil {
			out["throttle"] = th
		}
		writeJSON(w, 200, out)
	}))
	// {magnet} or {file: base64 of a .torrent, name}, and the library to download into
	mux.HandleFunc("POST /api/admin/torrents", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Magnet, File, Lib string }
		if !decode(w, r, &b) {
			return
		}
		var lib *Library
		for _, l := range s.store.Settings().Libraries {
			if l.ID == b.Lib {
				l := l
				lib = &l
			}
		}
		if lib == nil {
			httpErr(w, 400, "pick the library to download into")
			return
		}
		rt, err := s.tor.rt()
		if err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		var src any
		switch m := strings.TrimSpace(b.Magnet); {
		case b.File != "":
			raw, err := base64.StdEncoding.DecodeString(b.File)
			if err != nil || len(raw) == 0 || raw[0] != 'd' {
				httpErr(w, 400, "that isn't a .torrent file")
				return
			}
			src = raw
		case strings.HasPrefix(m, "magnet:?"), strings.HasPrefix(m, "http://"), strings.HasPrefix(m, "https://"):
			src = m
		default:
			httpErr(w, 400, "paste a magnet link (magnet:?…) or a link to a .torrent file, or pick a .torrent file")
			return
		}
		if err := rt.Add(src, lib.Path, "lib:"+lib.ID); err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		s.logf("torrent added into %s by %s", lib.Name, userOf(r).Name)
		go func() { time.Sleep(2 * time.Second); s.tor.poll() }()
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	// {action: start | stop | pause | resume | recheck | remove (keep the files) | remove_data}
	mux.HandleFunc("POST /api/admin/torrents/{hash}", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Action string }
		if !decode(w, r, &b) {
			return
		}
		rt, err := s.tor.rt()
		var items []rtItem
		if err == nil {
			items, err = rt.List()
		}
		if err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		var it *rtItem
		for i := range items {
			if strings.EqualFold(items[i].Hash, r.PathValue("hash")) {
				it = &items[i]
			}
		}
		if it == nil {
			httpErr(w, 404, "rtorrent doesn't have this torrent any more")
			return
		}
		switch {
		case torrentActions[b.Action]:
			if err := rt.Do(it.Hash, b.Action); err != nil {
				httpErr(w, 502, err.Error())
				return
			}
			if b.Action == "start" || b.Action == "resume" {
				s.tor.mu.Lock()
				s.tor.manual[it.Hash] = true
				s.tor.mu.Unlock()
			}
		case b.Action == "remove" || b.Action == "remove_data":
			path := ""
			if b.Action == "remove_data" {
				if path, err = s.deletablePath(it.dataPath(), it.Name); err != nil {
					httpErr(w, 400, err.Error())
					return
				}
			}
			if err := rt.Erase(it.Hash); err != nil {
				httpErr(w, 502, err.Error())
				return
			}
			if path != "" {
				time.Sleep(200 * time.Millisecond) // let rtorrent close the files
				if err := os.RemoveAll(path); err != nil {
					httpErr(w, 500, "removed from rtorrent, but deleting the files failed: "+err.Error())
					return
				}
				if s.libraryOf(path) != "" {
					s.idx.Scan()
				}
			}
		default:
			httpErr(w, 400, "unknown action")
			return
		}
		go s.tor.poll()
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	// {up, down} in bytes/s, 0 = unlimited
	mux.HandleFunc("POST /api/admin/torrents-throttle", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Up, Down int64 }
		if !decode(w, r, &b) {
			return
		}
		if b.Up < 0 || b.Down < 0 {
			httpErr(w, 400, "limits can't be negative")
			return
		}
		rt, err := s.tor.rt()
		if err == nil {
			err = rt.SetThrottle(b.Up, b.Down)
		}
		if err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		th, _ := rt.Throttle()
		writeJSON(w, 200, th)
	}))
}
