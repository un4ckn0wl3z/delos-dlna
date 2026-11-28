package client

// Delos as the server: the client signs in to a Delos server (github.com/un4ckn0wl3z/delos)
// with a Delos account and shows its libraries to the TVs, the same way it does for a
// delos-dlna server. Files play from /api/raw (byte ranges), DTS / TrueHD is converted by
// Delos's /api/stream (video copied, AC3, Matroska) or by ffmpeg here, and the audio of each
// film is read once with /api/probe and remembered.
//
// Delos tokens last 30 days, so the password is kept (in client.json, readable only by this
// user) to sign in again before the token runs out.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/un4ckn0wl3z/delos-dlna/internal/dlna"
	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
)

const kindDelos = "delos"

// serverKind asks /api/info who answers at srv: "delos-dlna", or "" for anything else.
func serverKind(srv string) string {
	cl := &http.Client{Timeout: 15 * time.Second}
	resp, err := cl.Get(srv + "/api/info")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var info struct{ App string }
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&info) != nil {
		return ""
	}
	return info.App
}

// delosLogin signs in to a Delos server: token, its expiry (unix), and whether a Delos server answered at all.
func delosLogin(srv, name, password string) (token string, expires int64, isDelos bool, err error) {
	body, _ := json.Marshal(map[string]string{"username": name, "password": password})
	resp, err := httpc.Post(srv+"/api/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", 0, false, fmt.Errorf("the server can't be reached: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		Token   string
		Expires int64
		Error   string
	}
	jerr := json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode == 200 && out.Token != "" {
		return out.Token, out.Expires, true, nil
	}
	if jerr == nil && out.Error != "" { // a Delos-shaped answer: wrong name or password
		return "", 0, true, errors.New(out.Error)
	}
	return "", 0, false, nil
}

// delosRenew signs in again with the kept password (the token is old, or the server forgot it).
func (c *Client) delosRenew() error {
	s := c.Settings()
	if s.Kind != kindDelos || s.Pass == "" || s.User == "" {
		return errors.New("the server signed this computer out — sign in again")
	}
	tok, exp, _, err := delosLogin(s.Server, s.User, s.Pass)
	if err != nil {
		return err
	}
	if tok == "" {
		return errors.New("the Delos server didn't accept the sign-in")
	}
	c.update(func(s *Settings) { s.Token, s.Expires = tok, exp })
	c.logf("signed in to Delos again (token renewed)")
	return nil
}

// delosMe reads the account: may it save files for offline use?
func (c *Client) delosMe() {
	var me struct {
		Offline bool   `json:"offline"`
		Version string `json:"version"`
	}
	if c.get("me", &me) == nil {
		c.update(func(s *Settings) { s.NoOffline, s.ServerVersion = !me.Offline, me.Version })
	}
}

// ------------------------------------------------------------------ library

type delosLib struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type delosItem struct {
	Path         string   `json:"path"`
	Name         string   `json:"name"`
	Size         int64    `json:"size"`
	MTime        int64    `json:"mtime"`
	Added        int64    `json:"added"`
	Duration     float64  `json:"duration"`
	Title        string   `json:"title"`
	Year         int      `json:"year"`
	MovieID      int      `json:"movieId"`
	Show         string   `json:"show"`
	Season       int      `json:"season"`
	Episode      int      `json:"episode"`
	EpisodeTitle string   `json:"episodeTitle"`
	Artist       string   `json:"artist"`
	AlbumArtist  string   `json:"albumArtist"`
	Album        string   `json:"album"`
	Genres       []string `json:"genres"`
	Track        int      `json:"track"`
	Cover        string   `json:"cover"`
}

type delosMeta struct {
	Title    string   `json:"title"`
	Year     int      `json:"year"`
	Overview string   `json:"overview"`
	Genres   []string `json:"genres"`
	Poster   string   `json:"poster"`
}

type delosLibData struct {
	Items  []delosItem           `json:"items"`
	Movies map[string]*delosMeta `json:"movies"`
	Shows  map[string]*delosMeta `json:"shows"`
}

// delosLibrary reads every library the account can see, in the same shape a delos-dlna server sends.
func (c *Client) delosLibrary() (*library, error) {
	var ls struct{ Libraries []delosLib }
	if err := c.get("libraries", &ls); err != nil {
		return nil, err
	}
	lib := &library{Libraries: []Library{}, Items: []Item{}, Scanned: time.Now().Unix()}
	for _, l := range ls.Libraries {
		var d delosLibData
		if err := c.get("lib/"+url.PathEscape(l.ID), &d); err != nil {
			return nil, fmt.Errorf("library %s: %w", l.Name, err)
		}
		lib.Libraries = append(lib.Libraries, Library{ID: l.ID, Name: l.Name, Type: l.Type})
		for _, x := range d.Items {
			lib.Items = append(lib.Items, delosToItem(l, x, d))
		}
	}
	c.probes.apply(lib)
	return lib, nil
}

func delosToItem(l delosLib, x delosItem, d delosLibData) Item {
	kind := "movie"
	switch {
	case l.Type == "music":
		kind = "music"
	case x.Episode > 0 && x.Show != "":
		kind = "episode"
	case l.Type == "videos":
		kind = "video"
	}
	var m, sh *delosMeta
	if x.MovieID != 0 {
		m = d.Movies[strconv.Itoa(x.MovieID)]
	}
	if x.Show != "" {
		sh = d.Shows[x.Show]
	}
	name := strings.TrimSuffix(x.Name, path.Ext(x.Name))
	it := Item{
		ID: dlna.ID("delos:" + x.Path), Lib: l.ID, Path: strings.TrimPrefix(x.Path, l.ID+"/"), Src: x.Path, Kind: kind,
		Title: firstNon(x.Title, name), Year: x.Year, Show: x.Show, Season: x.Season, Episode: x.Episode, EpisodeTitle: x.EpisodeTitle,
		Artist: firstNon(x.AlbumArtist, x.Artist), Album: x.Album, Track: x.Track, Genres: x.Genres,
		Size: x.Size, MTime: x.MTime, Added: x.Added, Duration: x.Duration,
		Ext: strings.ToLower(strings.TrimPrefix(path.Ext(x.Name), ".")),
	}
	if it.Path == x.Path { // no "<library>/" in front: keep the name
		it.Path = x.Name
	}
	poster := ""
	switch {
	case kind == "movie" && m != nil:
		it.Title = firstNon(m.Title, it.Title)
		if m.Year != 0 {
			it.Year = m.Year
		}
		it.Overview, poster = m.Overview, m.Poster
		if len(m.Genres) > 0 {
			it.Genres = m.Genres
		}
	case kind == "episode" && sh != nil:
		it.Show = firstNon(sh.Title, x.Show)
		it.Overview, poster = sh.Overview, sh.Poster
		if len(sh.Genres) > 0 {
			it.Genres = sh.Genres
		}
	case kind == "music":
		it.Cover = x.Cover
	}
	if strings.HasPrefix(poster, "https://") || strings.HasPrefix(poster, "http://") {
		it.Poster = poster
	}
	it.Art = it.Poster != "" || it.Cover != ""
	return it
}

// ------------------------------------------------------------------ audio of each file

// probeStore remembers the audio tracks of the server's files (Delos lists files without them).
type probeStore struct {
	c       *Client
	mu      sync.Mutex
	m       map[string]probeEntry // src → audio
	running bool
}

type probeEntry struct {
	Sig   string         `json:"sig"`
	Audio []media.Stream `json:"audio,omitempty"`
	Err   bool           `json:"err,omitempty"`
}

func newProbeStore(c *Client) *probeStore {
	p := &probeStore{c: c, m: map[string]probeEntry{}}
	if b, err := os.ReadFile(c.path("probes.json")); err == nil {
		json.Unmarshal(b, &p.m)
	}
	return p
}

func sigOf(it *Item) string {
	return strconv.FormatInt(it.Size, 10) + ":" + strconv.FormatInt(it.MTime, 10)
}

// apply fills in the audio tracks already known.
func (p *probeStore) apply(lib *library) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range lib.Items {
		it := &lib.Items[i]
		if it.Src == "" {
			continue
		}
		if e, ok := p.m[it.Src]; ok && e.Sig == sigOf(it) {
			it.Audio = e.Audio
		}
	}
}

func (p *probeStore) save() {
	p.mu.Lock()
	b, _ := json.Marshal(p.m)
	p.mu.Unlock()
	tmp := p.c.path("probes.json.tmp")
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, p.c.path("probes.json"))
	}
}

// pending: the films and episodes whose audio isn't known yet.
func (p *probeStore) pending(lib *library) []Item {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []Item
	for _, it := range lib.Items {
		if it.Src == "" || it.Kind == "music" {
			continue
		}
		if e, ok := p.m[it.Src]; !ok || e.Sig != sigOf(&it) {
			out = append(out, it)
		}
	}
	return out
}

// run asks the server for the audio of each new file (two at a time) and updates the library as it goes.
func (p *probeStore) run() {
	p.mu.Lock()
	if p.running {
		p.mu.Unlock()
		return
	}
	p.running = true
	p.mu.Unlock()
	defer func() { p.mu.Lock(); p.running = false; p.mu.Unlock() }()

	lib, _ := p.c.onlineLib()
	if lib == nil {
		return
	}
	todo := p.pending(lib)
	if len(todo) == 0 {
		return
	}
	p.c.logf("reading the audio tracks of %d files on the server", len(todo))
	publish := func() {
		p.c.mu.Lock()
		if p.c.online != nil {
			cp := *p.c.online
			cp.Items = append([]Item(nil), p.c.online.Items...)
			p.apply(&cp)
			p.c.online = &cp
		}
		p.c.mu.Unlock()
		p.save()
		p.c.touch()
	}
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for i, it := range todo {
		if s := p.c.Settings(); s.Kind != kindDelos || s.Token == "" {
			break // signed out or another server meanwhile
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(it Item) {
			defer func() { <-sem; wg.Done() }()
			var info struct {
				Audio []struct {
					Index    int    `json:"index"`
					Codec    string `json:"codec"`
					Channels int    `json:"channels"`
					Language string `json:"language"`
					Title    string `json:"title"`
					Default  bool   `json:"default"`
				} `json:"audio"`
			}
			err := p.c.get("probe?"+url.Values{"path": {it.Src}}.Encode(), &info)
			e := probeEntry{Sig: sigOf(&it), Err: err != nil}
			for _, a := range info.Audio {
				e.Audio = append(e.Audio, media.Stream{Index: a.Index, Codec: a.Codec, Channels: a.Channels, Lang: a.Language, Title: a.Title, Default: a.Default})
			}
			p.mu.Lock()
			p.m[it.Src] = e
			p.mu.Unlock()
		}(it)
		if (i+1)%20 == 0 {
			wg.Wait()
			publish()
		}
	}
	wg.Wait()
	publish()
}
