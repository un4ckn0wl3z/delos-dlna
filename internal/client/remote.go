package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
)

// Item: a file on the server (as GET /api/library sends it).
type Item struct {
	ID           string         `json:"id"`
	Lib          string         `json:"lib"`
	Path         string         `json:"path"`
	Kind         string         `json:"kind"`
	Title        string         `json:"title"`
	Year         int            `json:"year,omitempty"`
	Show         string         `json:"show,omitempty"`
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
	Art          bool           `json:"art,omitempty"`

	// a Delos server's file (see delos.go)
	Src    string `json:"src,omitempty"`    // its path on the server
	Poster string `json:"poster,omitempty"` // poster on the web (TMDB)
	Cover  string `json:"cover,omitempty"`  // music cover key
}

type Library struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type library struct {
	Libraries []Library `json:"libraries"`
	Items     []Item    `json:"items"`
	Scanned   int64     `json:"scanned"`
}

var httpc = &http.Client{Timeout: 60 * time.Second}

// normalizeServer: "seedbox:8220" → "http://seedbox:8220".
func normalizeServer(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("enter the server's address")
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("that doesn't look like a server address")
	}
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), nil
}

func (c *Client) apiURL(p string) string { return c.Settings().Server + "/api/" + p }

func (c *Client) authHeaders() map[string]string {
	h, _ := os.Hostname()
	return map[string]string{"Authorization": "Bearer " + c.Settings().Token, "X-Device": "delos-dlna client " + h}
}

func (c *Client) get(p string, out any) error {
	err := c.get1(p, out)
	if errors.Is(err, errSignedOut) && c.Settings().Kind == kindDelos {
		if c.delosRenew() == nil {
			return c.get1(p, out)
		}
	}
	return err
}

var errSignedOut = errors.New("the server signed this computer out — sign in again")

func (c *Client) get1(p string, out any) error {
	s := c.Settings()
	if s.Server == "" || s.Token == "" {
		return errNotConnected
	}
	req, _ := http.NewRequest("GET", c.apiURL(p), nil)
	for k, v := range c.authHeaders() {
		req.Header.Set(k, v)
	}
	resp, err := httpc.Do(req)
	if err != nil {
		return fmt.Errorf("the server can't be reached: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 {
		return errSignedOut
	}
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		var e struct{ Error string }
		json.Unmarshal(b, &e)
		return fmt.Errorf("server: %s %s", resp.Status, e.Error)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Login signs this computer in on the server: a delos-dlna server, or Delos itself.
func (c *Client) Login(server, name, password string) error {
	srv, err := normalizeServer(server)
	if err != nil {
		return err
	}
	if serverKind(srv) != "delos-dlna" {
		tok, exp, isDelos, err := delosLogin(srv, name, password)
		if err != nil {
			return err
		}
		if !isDelos {
			return errors.New("no delos-dlna or Delos server answers at that address")
		}
		c.update(func(s *Settings) {
			s.Server, s.Token, s.User, s.Kind, s.Pass, s.Expires = srv, tok, name, kindDelos, password, exp
			s.NoOffline, s.ServerVersion = false, ""
		})
		c.logf("signed in to the Delos server %s as %s", srv, name)
		c.signedIn()
		return nil
	}
	h, _ := os.Hostname()
	body, _ := json.Marshal(map[string]string{"name": name, "password": password, "device": "delos-dlna client (" + h + ")"})
	resp, err := httpc.Post(srv+"/api/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("the server can't be reached: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		Token, Name, Error string
	}
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != 200 || out.Token == "" {
		if out.Error == "" {
			out.Error = resp.Status
		}
		return errors.New(out.Error)
	}
	c.update(func(s *Settings) {
		s.Server, s.Token, s.User = srv, out.Token, out.Name
		s.Kind, s.Pass, s.Expires, s.NoOffline, s.ServerVersion = "", "", 0, false, ""
	})
	c.signedIn()
	return nil
}

// signedIn: a new server (or account) — forget the old library and read the new one.
func (c *Client) signedIn() {
	c.mu.Lock()
	c.online, c.onlineErr = nil, ""
	c.mu.Unlock()
	os.Remove(c.path("online.json"))
	c.touch()
	go c.refreshOnline()
}

func (c *Client) Logout() {
	s := c.Settings()
	if s.Server != "" && s.Token != "" {
		req, _ := http.NewRequest("POST", s.Server+"/api/logout", nil)
		req.Header.Set("Authorization", "Bearer "+s.Token)
		if resp, err := httpc.Do(req); err == nil {
			resp.Body.Close()
		}
	}
	c.update(func(s *Settings) { s.Token, s.User, s.Pass, s.Expires = "", "", "", 0 })
	c.mu.Lock()
	c.online = nil
	c.mu.Unlock()
	os.Remove(c.path("online.json"))
	c.touch()
}

// refreshOnline reads the server's library (every 15 minutes, and on demand).
func (c *Client) refreshOnline() error {
	var lib library
	var err error
	if st := c.Settings(); st.Kind == kindDelos && st.Token != "" {
		if st.Expires != 0 && time.Until(time.Unix(st.Expires, 0)) < 7*24*time.Hour {
			c.delosRenew() // well before the 30 days run out
		}
		c.delosMe()
		var l *library
		if l, err = c.delosLibrary(); err == nil {
			lib = *l
		}
	} else {
		err = c.get("library", &lib)
	}
	c.mu.Lock()
	c.onlineAt = time.Now()
	if err != nil {
		c.onlineErr = err.Error()
	} else {
		c.onlineErr = ""
		c.online = &lib
	}
	c.mu.Unlock()
	if err == nil {
		if b, e := json.Marshal(lib); e == nil {
			os.WriteFile(c.path("online.json"), b, 0o600)
		}
		c.touch()
		if c.Settings().Kind == kindDelos {
			go c.probes.run()
		}
	} else if !errors.Is(err, errNotConnected) {
		c.logf("server: %v", err)
	}
	return err
}

func (c *Client) onlineLib() (*library, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.online, c.onlineErr
}

// streamURL / convertURL / artFor: where the server's file can be read.
func (c *Client) streamURL(it *Item) string {
	if it.Src != "" { // Delos
		return c.apiURL("raw?" + url.Values{"path": {it.Src}}.Encode())
	}
	return c.apiURL("stream/" + it.ID + "." + it.Ext)
}

func (c *Client) convertURL(it *Item, start float64, idx, ch int) string {
	if it.Src != "" { // Delos: video copied, audio → AC3, Matroska, from start
		return c.apiURL("stream?" + url.Values{"path": {it.Src}, "audio": {strconv.Itoa(idx)}, "start": {strconv.FormatFloat(start, 'f', 3, 64)},
			"v": {"copy"}, "fmt": {"mkv"}, "acodec": {"ac3"}}.Encode())
	}
	q := url.Values{}
	if start > 0 {
		q.Set("ss", strconv.FormatFloat(start, 'f', 3, 64))
	}
	q.Set("a", strconv.Itoa(idx))
	q.Set("ch", strconv.Itoa(ch))
	return c.apiURL("convert/" + it.ID + ".mkv?" + q.Encode())
}

// artFor: the item's picture, and whether the request needs the server's token
// (a poster on the web must not get it).
func (c *Client) artFor(it *Item) (string, bool) {
	switch {
	case it.Poster != "":
		return it.Poster, false
	case it.Cover != "":
		return c.apiURL("cover/" + url.PathEscape(it.Cover)), true
	case it.Art:
		return c.apiURL("art/" + it.ID), true
	}
	return "", false
}

// itemByID: a file of the server's library.
func (c *Client) itemByID(id string) *Item {
	lib, _ := c.onlineLib()
	if lib == nil {
		return nil
	}
	for i := range lib.Items {
		if lib.Items[i].ID == id {
			return &lib.Items[i]
		}
	}
	return nil
}
