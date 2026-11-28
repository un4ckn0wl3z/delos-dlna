package client

// Play to TV: pick a file on the settings page and a TV; the TV is told to play it from this
// computer's DLNA server, and the page works as its remote (pause, seek, volume, stop).

import (
	"context"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/un4ckn0wl3z/delos-dlna/internal/dlna"
)

type playing struct {
	Key, Title, URI string
	Live            bool
	Duration        float64
	At              time.Time
}

type playTo struct {
	c   *Client
	f   *dlna.Finder
	mu  sync.Mutex
	now map[string]playing // TV id → what we sent it
}

func newPlayTo(c *Client) *playTo {
	return &playTo{c: c, f: dlna.NewFinder(), now: map[string]playing{}}
}

func (p *playTo) routes(mux *http.ServeMux) {
	c := p.c
	// the TVs on the network (searched again when the list is older than a minute)
	mux.HandleFunc("GET /api/tvs", func(w http.ResponseWriter, r *http.Request) {
		if time.Since(p.f.Searched()) > time.Minute || r.URL.Query().Get("search") == "1" {
			p.f.Search(3 * time.Second)
		}
		writeJSON(w, 200, map[string]any{"tvs": p.f.List(), "searched": ago(p.f.Searched())})
	})
	// everything that can be played: this computer, offline downloads and the server
	mux.HandleFunc("GET /api/playable", func(w http.ResponseWriter, r *http.Request) {
		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		type row struct {
			Key, Title, Kind, Where string
			Convert                 bool
		}
		out := []row{}
		for _, e := range c.entries() {
			t := dlna.Label(&e)
			if e.Kind == "music" && e.Artist != "" {
				t = e.Artist + " — " + e.Title
			}
			where := e.Section
			switch {
			case strings.HasPrefix(e.Key, "o:"):
				where = "Offline"
			case strings.HasPrefix(e.Key, "l:"):
				where = "This computer"
			}
			if q != "" && !strings.Contains(strings.ToLower(t+" "+e.Album+" "+where), q) {
				continue
			}
			out = append(out, row{e.Key, t, e.Kind, where, e.Convert})
		}
		sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title) })
		more := len(out) > 300
		if more {
			out = out[:300]
		}
		writeJSON(w, 200, map[string]any{"items": out, "more": more})
	})
	mux.HandleFunc("POST /api/play", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ TV, Key string }
		if !decode(w, r, &b) {
			return
		}
		tv, ok := p.f.Get(b.TV)
		if !ok {
			httpErr(w, 404, "that TV isn't on the network any more — search again")
			return
		}
		c.mu.Lock()
		d := c.dlna
		c.mu.Unlock()
		if d == nil || !d.Running() {
			httpErr(w, 400, "turn the DLNA server on first (📺 TV tab)")
			return
		}
		m, err := d.MediaFor(b.Key, net.ParseIP(tv.IP))
		if err != nil {
			httpErr(w, 400, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if err := p.f.Play(ctx, tv, m); err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		var dur float64
		for _, e := range c.entries() {
			if e.Key == b.Key {
				dur = e.Duration
			}
		}
		p.mu.Lock()
		p.now[tv.ID] = playing{Key: b.Key, Title: m.Title, URI: m.URI, Live: m.Live, Duration: dur, At: time.Now()}
		p.mu.Unlock()
		c.logf("playing %q on %s", m.Title, tv.Name)
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	mux.HandleFunc("GET /api/tv/{id}", func(w http.ResponseWriter, r *http.Request) {
		tv, ok := p.f.Get(r.PathValue("id"))
		if !ok {
			httpErr(w, 404, "that TV isn't on the network any more")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		st, err := p.f.State(ctx, tv)
		if err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		out := map[string]any{"state": st.State, "pos": st.Pos, "duration": st.Duration, "volume": st.Volume, "name": tv.Name}
		p.mu.Lock()
		pl, mine := p.now[tv.ID]
		p.mu.Unlock()
		if mine && (st.URI == "" || st.URI == pl.URI) {
			out["title"], out["live"] = pl.Title, pl.Live
			if st.Duration == 0 {
				out["duration"] = pl.Duration // converted streams have no length the TV can read
			}
		} else if st.State != "NO_MEDIA_PRESENT" && st.State != "STOPPED" {
			out["title"] = "something else"
		}
		writeJSON(w, 200, out)
	})
	// {action: pause | resume | stop | seek (value = seconds) | volume (value = 0–100)}
	mux.HandleFunc("POST /api/tv/{id}", func(w http.ResponseWriter, r *http.Request) {
		var b struct {
			Action string
			Value  float64
		}
		if !decode(w, r, &b) {
			return
		}
		tv, ok := p.f.Get(r.PathValue("id"))
		if !ok {
			httpErr(w, 404, "that TV isn't on the network any more")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		var err error
		switch b.Action {
		case "pause":
			err = p.f.Pause(ctx, tv)
		case "resume":
			err = p.f.Resume(ctx, tv)
		case "stop":
			err = p.f.Stop(ctx, tv)
			p.mu.Lock()
			delete(p.now, tv.ID)
			p.mu.Unlock()
		case "seek":
			err = p.f.Seek(ctx, tv, b.Value)
		case "volume":
			err = p.f.SetVolume(ctx, tv, int(b.Value))
		default:
			httpErr(w, 400, "unknown action "+strconv.Quote(b.Action))
			return
		}
		if err != nil {
			httpErr(w, 502, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
}
