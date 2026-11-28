package server

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
)

// Item: one playable file in a library, as clients see it.
type Item struct {
	ID           string         `json:"id"`
	Lib          string         `json:"lib"`
	Path         string         `json:"path"` // inside the library, with "/"
	Kind         string         `json:"kind"` // movie | episode | video | music
	Title        string         `json:"title"`
	Year         int            `json:"year,omitempty"`
	Show         string         `json:"show,omitempty"`
	ShowKey      string         `json:"showKey,omitempty"`
	Season       int            `json:"season,omitempty"`
	Episode      int            `json:"episode,omitempty"`
	EpisodeTitle string         `json:"episodeTitle,omitempty"`
	Artist       string         `json:"artist,omitempty"`
	Album        string         `json:"album,omitempty"`
	Track        int            `json:"track,omitempty"`
	Overview     string         `json:"overview,omitempty"`
	Genres       []string       `json:"genres,omitempty"`
	Size         int64          `json:"size"`
	MTime        int64          `json:"mtime"`
	Added        int64          `json:"added"`
	Duration     float64        `json:"duration,omitempty"`
	Ext          string         `json:"ext"`
	Video        string         `json:"video,omitempty"`
	Audio        []media.Stream `json:"audio,omitempty"`
	Subs         []media.Stream `json:"subs,omitempty"`
	Art          bool           `json:"art,omitempty"` // GET /api/art/<id>

	// server-side only
	ArtFile string `json:"artFile,omitempty"`
	Probed  bool   `json:"probed,omitempty"`
	Cover   bool   `json:"cover,omitempty"`   // embedded picture (music)
	Matched string `json:"matched,omitempty"` // meta key it was matched with
}

func itemID(lib, rel string) string {
	h := sha1.Sum([]byte(lib + "/" + rel))
	return hex.EncodeToString(h[:8])
}

type index struct {
	srv   *Server
	mu    sync.RWMutex
	items map[string]*Item // by id
	meta  map[string]*Meta // TMDB cache: "movie|title|year", "tv|show|year"

	scanMu   sync.Mutex
	scanning bool
	progress string
	lastScan time.Time
	lastErr  string
	again    bool
}

func (x *index) file() string     { return filepath.Join(x.srv.dataDir, "index.json") }
func (x *index) metaFile() string { return filepath.Join(x.srv.dataDir, "meta.json") }

func newIndex(s *Server) *index {
	x := &index{srv: s, items: map[string]*Item{}, meta: map[string]*Meta{}}
	var items []*Item
	loadJSON(x.file(), &items)
	for _, it := range items {
		x.items[it.ID] = it
	}
	loadJSON(x.metaFile(), &x.meta)
	return x
}

func (x *index) saveLocked() {
	items := make([]*Item, 0, len(x.items))
	for _, it := range x.items {
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	saveJSON(x.file(), items)
	saveJSON(x.metaFile(), x.meta)
}

func (x *index) get(id string) *Item {
	x.mu.RLock()
	defer x.mu.RUnlock()
	if it := x.items[id]; it != nil {
		c := *it
		return &c
	}
	return nil
}

// list: the items of the given libraries (all when libs is nil), sorted by library and path.
func (x *index) list(libs map[string]bool) []Item {
	x.mu.RLock()
	defer x.mu.RUnlock()
	out := make([]Item, 0, len(x.items))
	for _, it := range x.items {
		if libs == nil || libs[it.Lib] {
			c := *it
			c.ArtFile, c.Matched = "", ""
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Lib != out[j].Lib {
			return out[i].Lib < out[j].Lib
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func (x *index) counts() map[string]int {
	x.mu.RLock()
	defer x.mu.RUnlock()
	out := map[string]int{}
	for _, it := range x.items {
		out[it.Lib]++
	}
	return out
}

func (x *index) status() (scanning bool, progress string, last time.Time, lastErr string) {
	x.scanMu.Lock()
	defer x.scanMu.Unlock()
	return x.scanning, x.progress, x.lastScan, x.lastErr
}

func (x *index) setProgress(p string) {
	x.scanMu.Lock()
	x.progress = p
	x.scanMu.Unlock()
}

// Scan runs a full scan in the background (one at a time; a request during one runs another after).
func (x *index) Scan() {
	x.scanMu.Lock()
	if x.scanning {
		x.again = true
		x.scanMu.Unlock()
		return
	}
	x.scanning, x.again = true, false
	x.scanMu.Unlock()
	go func() {
		for {
			err := x.scan()
			x.scanMu.Lock()
			x.lastScan, x.progress = time.Now(), ""
			x.lastErr = ""
			if err != nil {
				x.lastErr = err.Error()
			}
			if !x.again {
				x.scanning = false
				x.scanMu.Unlock()
				return
			}
			x.again = false
			x.scanMu.Unlock()
		}
	}()
}

var skipDirs = map[string]bool{"@eadir": true, "$recycle.bin": true, "system volume information": true, "lost+found": true, ".trash": true}

func (x *index) scan() error {
	t0 := time.Now()
	libs := x.srv.store.Settings().Libraries
	x.mu.RLock()
	old := make(map[string]*Item, len(x.items))
	for k, v := range x.items {
		old[k] = v
	}
	x.mu.RUnlock()

	found := map[string]*Item{}
	var problems []string
	for _, lib := range libs {
		x.setProgress("Looking through " + lib.Name)
		root := lib.Path
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			problems = append(problems, lib.Name+": the folder can't be read")
			continue
		}
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			name := d.Name()
			if p != root && x.srv.tor != nil && x.srv.tor.skip(p) { // a torrent still downloading
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				if p != root && (strings.HasPrefix(name, ".") || skipDirs[strings.ToLower(name)]) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(name, ".") || !(media.IsVideo(name) || media.IsAudio(name)) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			// samples that come with releases
			if media.IsVideo(name) && info.Size() < 300<<20 && strings.Contains(strings.ToLower(name), "sample") {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			id := itemID(lib.ID, rel)
			if o := old[id]; o != nil && o.Size == info.Size() && o.MTime == info.ModTime().Unix() && o.Kind == kindFor(lib.Type, rel) {
				found[id] = o
				return nil
			}
			it := &Item{ID: id, Lib: lib.ID, Path: rel, Size: info.Size(), MTime: info.ModTime().Unix(), Added: time.Now().Unix(), Ext: media.Ext(name)}
			if o := old[id]; o != nil {
				it.Added = o.Added
			}
			x.parse(it, lib)
			found[id] = it
			return nil
		})
	}

	// what's new or changed gets probed (two at a time)
	var todo []*Item
	for _, it := range found {
		if !it.Probed {
			todo = append(todo, it)
		}
	}
	_, ffprobe := x.srv.ff.Paths()
	if ffprobe != "" && len(todo) > 0 {
		var wg sync.WaitGroup
		var mu sync.Mutex
		n := 0
		sem := make(chan struct{}, 2)
		for _, it := range todo {
			wg.Add(1)
			sem <- struct{}{}
			go func(it *Item) {
				defer wg.Done()
				defer func() { <-sem }()
				x.probe(ffprobe, it)
				mu.Lock()
				n++
				if n%10 == 0 {
					x.setProgress(fmt.Sprintf("Reading files: %d of %d", n, len(todo)))
				}
				mu.Unlock()
			}(it)
		}
		wg.Wait()
	}
	// what clients see gets copies: art and metadata below change found's items
	publish := func() {
		pub := make(map[string]*Item, len(found))
		for k, v := range found {
			c := *v
			pub[k] = &c
		}
		x.mu.Lock()
		x.items = pub
		x.saveLocked()
		x.mu.Unlock()
	}
	publish()
	x.art(found)
	x.metadata(found)
	publish()
	x.srv.logf("scan: %d files in %d libraries (%d new or changed) in %s", len(found), len(libs), len(todo), time.Since(t0).Round(time.Millisecond))
	if len(problems) > 0 {
		return fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return nil
}

// kindFor: what a file is, by the library type and the name.
func kindFor(libType, rel string) string {
	name := path.Base(rel)
	if media.IsAudio(name) {
		return "music"
	}
	switch libType {
	case "music":
		return "video"
	case "movies":
		return "movie"
	case "tv":
		if _, ok := media.ParseEpisode(name, dirsOf(rel)); ok {
			return "episode"
		}
		return "video"
	}
	if ep, ok := media.ParseEpisode(name, dirsOf(rel)); ok && ep.Strong {
		return "episode"
	}
	return "movie"
}

func dirsOf(rel string) []string {
	d := path.Dir(rel)
	if d == "." || d == "" {
		return nil
	}
	return strings.Split(d, "/")
}

func (x *index) parse(it *Item, lib Library) {
	name := path.Base(it.Path)
	dirs := dirsOf(it.Path)
	parent := ""
	if len(dirs) > 0 {
		parent = dirs[len(dirs)-1]
	}
	it.Kind = kindFor(lib.Type, it.Path)
	switch it.Kind {
	case "movie":
		it.Title, it.Year = media.ParseMovie(name, parent)
	case "episode":
		ep, _ := media.ParseEpisode(name, dirs)
		it.Show, it.Season, it.Episode, it.Year = ep.Show, ep.Season, ep.Episode, ep.Year
		it.ShowKey = media.ShowKey(ep.Show, ep.Year)
		it.Title = fmt.Sprintf("%s S%02dE%02d", ep.Show, ep.Season, ep.Episode)
	case "music":
		ar, ti, tr := media.ParseArtistTitle(name)
		it.Artist, it.Title, it.Track = ar, ti, tr
		if parent != "" {
			it.Album = parent
		}
		if it.Artist == "" && len(dirs) >= 2 {
			it.Artist = dirs[len(dirs)-2]
		}
	default:
		it.Title = media.CleanName(name)
	}
	if it.Title == "" {
		it.Title = strings.TrimSuffix(name, path.Ext(name))
	}
}

func (x *index) probe(ffprobe string, it *Item) {
	lib := x.srv.libPath(it.Lib)
	in, err := media.Probe(context.Background(), ffprobe, filepath.Join(lib, filepath.FromSlash(it.Path)), nil)
	if err != nil {
		return
	}
	it.Probed = true
	it.Duration, it.Video, it.Audio, it.Subs, it.Cover = in.Duration, in.Video, in.Audio, in.Subs, in.Cover
	if it.Kind == "music" {
		t := in.Tags
		if v := t["title"]; v != "" {
			it.Title = v
		}
		if v := firstNon(t["album_artist"], t["artist"]); v != "" {
			it.Artist = v
		}
		if v := t["album"]; v != "" {
			it.Album = v
		}
		if v := t["track"]; v != "" {
			n, _ := strconv.Atoi(strings.SplitN(v, "/", 2)[0])
			if n > 0 {
				it.Track = n
			}
		}
		if y := yearOf(t["date"]); y > 0 {
			it.Year = y
		}
	}
}

func firstNon(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// art: posters next to the files (poster.jpg, folder.jpg, cover.jpg, "<file>.jpg") and music covers.
func (x *index) art(items map[string]*Item) {
	ff, _ := x.srv.ff.Paths()
	covers := map[string]string{} // album folder → extracted cover
	for _, it := range items {
		if it.ArtFile != "" {
			if _, err := os.Stat(it.ArtFile); err == nil {
				it.Art = true
				continue
			}
			it.ArtFile, it.Art = "", false
		}
		root := x.srv.libPath(it.Lib)
		abs := filepath.Join(root, filepath.FromSlash(it.Path))
		dir := filepath.Dir(abs)
		stem := strings.TrimSuffix(abs, filepath.Ext(abs))
		cands := []string{stem + ".jpg", stem + ".png", filepath.Join(dir, "poster.jpg"), filepath.Join(dir, "folder.jpg"), filepath.Join(dir, "cover.jpg"), filepath.Join(dir, "front.jpg")}
		if it.Kind == "episode" { // the show's folder, above "Season 1"
			if ds := dirsOf(it.Path); len(ds) > 0 {
				top := filepath.Join(root, ds[0])
				cands = append(cands, filepath.Join(top, "poster.jpg"), filepath.Join(top, "folder.jpg"))
			}
		}
		for _, c := range cands {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				it.ArtFile, it.Art = c, true
				break
			}
		}
		if !it.Art && it.Kind == "music" && it.Cover && ff != "" {
			if c, ok := covers[dir]; ok {
				it.ArtFile, it.Art = c, c != ""
				continue
			}
			out := filepath.Join(x.srv.dataDir, "art", "cover-"+itemID(it.Lib, path.Dir(it.Path))+".jpg")
			if _, err := os.Stat(out); err != nil {
				os.MkdirAll(filepath.Dir(out), 0o755)
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				exec.CommandContext(ctx, ff, "-v", "error", "-y", "-i", abs, "-map", "0:v:0", "-frames:v", "1", "-vf", "scale='min(500,iw)':-2", out).Run()
				cancel()
			}
			if _, err := os.Stat(out); err == nil {
				covers[dir] = out
				it.ArtFile, it.Art = out, true
			} else {
				covers[dir] = ""
			}
		}
	}
}

// metadata: titles, years, overviews, genres, posters and episode names from TMDB.
func (x *index) metadata(items map[string]*Item) {
	st := x.srv.store.Settings()
	if st.TMDBKey == "" {
		return
	}
	tm := NewTMDB(st.TMDBKey, st.TMDBLang)
	type want struct {
		kind, title string
		year        int
		seasons     map[int]bool
	}
	wants := map[string]*want{}
	for _, it := range items {
		var k string
		switch it.Kind {
		case "movie":
			mt, my := media.ParseMovie(path.Base(it.Path), func() string {
				if d := dirsOf(it.Path); len(d) > 0 {
					return d[len(d)-1]
				}
				return ""
			}())
			k = fmt.Sprintf("movie|%s|%d", strings.ToLower(mt), my)
			if wants[k] == nil {
				wants[k] = &want{kind: "movie", title: mt, year: my}
			}
		case "episode":
			ep, _ := media.ParseEpisode(path.Base(it.Path), dirsOf(it.Path))
			k = fmt.Sprintf("tv|%s|%d", strings.ToLower(ep.Show), ep.Year)
			if wants[k] == nil {
				wants[k] = &want{kind: "tv", title: ep.Show, year: ep.Year, seasons: map[int]bool{}}
			}
			wants[k].seasons[it.Season] = true
		default:
			continue
		}
		it.Matched = k
	}
	n := 0
	for k, w := range wants {
		x.mu.RLock()
		m := x.meta[k]
		x.mu.RUnlock()
		fresh := m != nil && (m.ID > 0 || time.Since(time.Unix(m.Fetched, 0)) < 7*24*time.Hour)
		if fresh && w.kind == "tv" && m.ID > 0 { // new seasons need their episode names
			for se := range w.seasons {
				if _, ok := m.Episodes[fmt.Sprintf("S%d", se)]; !ok {
					fresh = false
				}
			}
		}
		if fresh {
			continue
		}
		n++
		if n%5 == 0 {
			x.setProgress(fmt.Sprintf("Fetching posters and titles: %d of %d", n, len(wants)))
		}
		id, err := tm.Search(w.kind, w.title, w.year)
		if err != nil {
			x.srv.logf("tmdb: %v", err)
			if strings.Contains(err.Error(), "API key") {
				break
			}
			continue
		}
		nm := &Meta{Fetched: time.Now().Unix()}
		if id > 0 {
			if d, err := tm.Details(w.kind, id); err == nil {
				nm = d
			}
			if w.kind == "tv" {
				nm.Episodes = map[string]string{}
				for se := range w.seasons {
					nm.Episodes[fmt.Sprintf("S%d", se)] = "" // asked
					if eps, err := tm.Season(id, se); err == nil {
						for e, t := range eps {
							nm.Episodes[fmt.Sprintf("S%dE%d", se, e)] = t
						}
					}
				}
			}
			if nm.Poster != "" {
				x.fetchPoster(w.kind, nm)
			}
		}
		x.mu.Lock()
		x.meta[k] = nm
		x.mu.Unlock()
	}
	// apply
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, it := range items {
		m := x.meta[it.Matched]
		if m == nil || m.ID == 0 {
			continue
		}
		poster := filepath.Join(x.srv.dataDir, "art", fmt.Sprintf("%s-%d.jpg", strings.SplitN(it.Matched, "|", 2)[0], m.ID))
		if _, err := os.Stat(poster); err == nil {
			it.ArtFile, it.Art = poster, true
		}
		it.Genres = m.Genres
		switch it.Kind {
		case "movie":
			it.Title, it.Year, it.Overview = firstNon(m.Title, it.Title), m.Year, m.Overview
		case "episode":
			it.Show = firstNon(m.Title, it.Show)
			if t := m.Episodes[fmt.Sprintf("S%dE%d", it.Season, it.Episode)]; t != "" {
				it.EpisodeTitle = t
			}
			it.Title = fmt.Sprintf("%s S%02dE%02d", it.Show, it.Season, it.Episode)
		}
	}
}

func (x *index) fetchPoster(kind string, m *Meta) {
	dst := filepath.Join(x.srv.dataDir, "art", fmt.Sprintf("%s-%d.jpg", kind, m.ID))
	if _, err := os.Stat(dst); err == nil {
		return
	}
	os.MkdirAll(filepath.Dir(dst), 0o755)
	resp, err := http.Get(imageBase() + m.Poster)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return
	}
	f, err := os.Create(dst + ".tmp")
	if err != nil {
		return
	}
	_, err = io.Copy(f, resp.Body)
	f.Close()
	if err == nil {
		os.Rename(dst+".tmp", dst)
	} else {
		os.Remove(dst + ".tmp")
	}
}
