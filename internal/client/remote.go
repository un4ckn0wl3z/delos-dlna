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
		return errors.New("the server signed this computer out — sign in again")
	}
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		var e struct{ Error string }
		json.Unmarshal(b, &e)
		return fmt.Errorf("server: %s %s", resp.Status, e.Error)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Login signs this computer in on the server.
func (c *Client) Login(server, name, password string) error {
	srv, err := normalizeServer(server)
	if err != nil {
		return err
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
			out.Error = resp.Status + " — is this a delos-dlna server?"
		}
		return errors.New(out.Error)
	}
	c.update(func(s *Settings) { s.Server, s.Token, s.User = srv, out.Token, out.Name })
	go c.refreshOnline()
	return nil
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
	c.update(func(s *Settings) { s.Token, s.User = "", "" })
	c.mu.Lock()
	c.online = nil
	c.mu.Unlock()
	os.Remove(c.path("online.json"))
	c.touch()
}

// refreshOnline reads the server's library (every 15 minutes, and on demand).
func (c *Client) refreshOnline() error {
	var lib library
	err := c.get("library", &lib)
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

// streamURL / convertURL / artURL: where the server's file can be read.
func (c *Client) streamURL(it *Item) string {
	return c.apiURL("stream/" + it.ID + "." + it.Ext)
}

func (c *Client) convertURL(it *Item, start float64, idx, ch int) string {
	q := url.Values{}
	if start > 0 {
		q.Set("ss", strconv.FormatFloat(start, 'f', 3, 64))
	}
	q.Set("a", strconv.Itoa(idx))
	q.Set("ch", strconv.Itoa(ch))
	return c.apiURL("convert/" + it.ID + ".mkv?" + q.Encode())
}

func (c *Client) artURL(id string) string { return c.apiURL("art/" + id) }
