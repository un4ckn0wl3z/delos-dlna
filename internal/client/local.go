package client

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
)

// localItem: a file in one of this computer's folders.
type localItem struct {
	File     string         `json:"file"`
	Kind     string         `json:"kind"`
	Title    string         `json:"title"`
	Year     int            `json:"year,omitempty"`
	Show     string         `json:"show,omitempty"`
	Season   int            `json:"season,omitempty"`
	Episode  int            `json:"episode,omitempty"`
	Artist   string         `json:"artist,omitempty"`
	Album    string         `json:"album,omitempty"`
	Track    int            `json:"track,omitempty"`
	Size     int64          `json:"size"`
	MTime    int64          `json:"mtime"`
	Added    int64          `json:"added"`
	Duration float64        `json:"duration,omitempty"`
	Audio    []media.Stream `json:"audio,omitempty"`
	Probed   bool           `json:"probed,omitempty"`
	Poster   string         `json:"poster,omitempty"`
}

type localIndex struct {
	c        *Client
	mu       sync.Mutex
	items    map[string]*localItem // by file
	scanning bool
	again    bool
	progress string
	last     time.Time
}

func newLocalIndex(c *Client) *localIndex {
	x := &localIndex{c: c, items: map[string]*localItem{}}
	var l []*localItem
	if b, err := os.ReadFile(c.path("local.json")); err == nil && json.Unmarshal(b, &l) == nil {
		for _, it := range l {
			x.items[it.File] = it
		}
	}
	return x
}

func (x *localIndex) list() []localItem {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := make([]localItem, 0, len(x.items))
	for _, it := range x.items {
		out = append(out, *it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out
}

func (x *localIndex) status() (bool, string, time.Time, int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.scanning, x.progress, x.last, len(x.items)
}

func (x *localIndex) Scan() {
	x.mu.Lock()
	if x.scanning {
		x.again = true
		x.mu.Unlock()
		return
	}
	x.scanning, x.again = true, false
	x.mu.Unlock()
	go func() {
		for {
			x.scan()
			x.mu.Lock()
			x.last, x.progress = time.Now(), ""
			if !x.again {
				x.scanning = false
				x.mu.Unlock()
				x.c.copies.auto()
				return
			}
			x.again = false
			x.mu.Unlock()
		}
	}()
}

func kindOf(typ, rel string) string {
	name := path.Base(rel)
	if media.IsAudio(name) {
		return "music"
	}
	dirs := splitDirs(rel)
	switch typ {
	case "music":
		return "video"
	case "movies":
		return "movie"
	case "tv":
		if _, ok := media.ParseEpisode(name, dirs); ok {
			return "episode"
		}
		return "video"
	}
	if ep, ok := media.ParseEpisode(name, dirs); ok && ep.Strong {
		return "episode"
	}
	return "movie"
}

func splitDirs(rel string) []string {
	d := path.Dir(rel)
	if d == "." || d == "" {
		return nil
	}
	return strings.Split(d, "/")
}

func (x *localIndex) scan() {
	folders := x.c.Settings().Folders
	x.mu.Lock()
	old := x.items
	x.mu.Unlock()
	found := map[string]*localItem{}
	dl := filepath.Clean(x.c.downloadDir())
	for _, f := range folders {
		root := filepath.Clean(f.Path)
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			n := d.Name()
			if d.IsDir() {
				// hidden folders, and the offline downloads (they show up on their own)
				if p != root && (strings.HasPrefix(n, ".") || filepath.Clean(p) == dl) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(n, ".") || strings.HasSuffix(n, ".part") || !(media.IsVideo(n) || media.IsAudio(n)) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			if media.IsVideo(n) && info.Size() < 300<<20 && strings.Contains(strings.ToLower(n), "sample") {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			kind := kindOf(f.Type, rel)
			if o := old[p]; o != nil && o.Size == info.Size() && o.MTime == info.ModTime().Unix() && o.Kind == kind {
				found[p] = o
				return nil
			}
			it := &localItem{File: p, Kind: kind, Size: info.Size(), MTime: info.ModTime().Unix(), Added: info.ModTime().Unix()}
			dirs := splitDirs(rel)
			parent := ""
			if len(dirs) > 0 {
				parent = dirs[len(dirs)-1]
			}
			switch kind {
			case "movie":
				it.Title, it.Year = media.ParseMovie(n, parent)
			case "episode":
				ep, _ := media.ParseEpisode(n, dirs)
				it.Show, it.Season, it.Episode = ep.Show, ep.Season, ep.Episode
				it.Title = it.Show
			case "music":
				it.Artist, it.Title, it.Track = media.ParseArtistTitle(n)
				it.Album = parent
				if it.Artist == "" && len(dirs) >= 2 {
					it.Artist = dirs[len(dirs)-2]
				}
			default:
				it.Title = media.CleanName(n)
			}
			if it.Title == "" {
				it.Title = strings.TrimSuffix(n, filepath.Ext(n))
			}
			it.Poster = posterNear(p, kind, root, rel)
			found[p] = it
			return nil
		})
	}
	// read what's in the new files (two at a time)
	_, probe := x.c.ff.Paths()
	var todo []*localItem
	for _, it := range found {
		if !it.Probed {
			todo = append(todo, it)
		}
	}
	if probe != "" {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 2)
		for i, it := range todo {
			wg.Add(1)
			sem <- struct{}{}
			go func(it *localItem) {
				defer wg.Done()
				defer func() { <-sem }()
				in, err := media.Probe(context.Background(), probe, it.File, nil)
				if err != nil {
					return
				}
				it.Probed, it.Duration, it.Audio = true, in.Duration, in.Audio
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
					if v, _ := strconv.Atoi(strings.SplitN(t["track"], "/", 2)[0]); v > 0 {
						it.Track = v
					}
				}
			}(it)
			if i%10 == 0 {
				x.mu.Lock()
				x.progress = "Reading files: " + strconv.Itoa(i) + " of " + strconv.Itoa(len(todo))
				x.mu.Unlock()
			}
		}
		wg.Wait()
	}
	x.mu.Lock()
	x.items = found
	l := make([]*localItem, 0, len(found))
	for _, it := range found {
		l = append(l, it)
	}
	x.mu.Unlock()
	if b, err := json.Marshal(l); err == nil {
		os.WriteFile(x.c.path("local.json"), b, 0o600)
	}
	x.c.touch()
}

func firstNon(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// posterNear: "<file>.jpg", poster.jpg / folder.jpg / cover.jpg next to it (or in the show's folder).
func posterNear(file, kind, root, rel string) string {
	dir := filepath.Dir(file)
	stem := strings.TrimSuffix(file, filepath.Ext(file))
	c := []string{stem + ".jpg", stem + ".png", filepath.Join(dir, "poster.jpg"), filepath.Join(dir, "folder.jpg"), filepath.Join(dir, "cover.jpg"), filepath.Join(dir, "front.jpg")}
	if kind == "episode" {
		if ds := splitDirs(rel); len(ds) > 0 {
			c = append(c, filepath.Join(root, ds[0], "poster.jpg"), filepath.Join(root, ds[0], "folder.jpg"))
		}
	}
	for _, p := range c {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}
