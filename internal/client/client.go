// Package client is the delos-dlna client: it runs on a computer at home and is the
// DLNA server your TVs see. It shows the server's libraries ("Online", passed through
// this computer), folders on this computer, and files downloaded from the server for
// offline use; audio a TV can't play is converted to AC3 — on the server or here.
package client

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/un4ckn0wl3z/delos-dlna/internal/dlna"
	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
	"github.com/un4ckn0wl3z/delos-dlna/internal/update"
)

type Config struct {
	UI          string // address of the settings page
	DataDir     string
	Version     string
	OpenBrowser bool
}

// Folder: a folder on this computer shown to the TVs.
type Folder struct {
	Path string `json:"path"`
	Type string `json:"type"` // auto | movies | tv | music
}

type Settings struct {
	Server string `json:"server,omitempty"` // e.g. https://seedbox.example:8220
	Token  string `json:"token,omitempty"`
	User   string `json:"user,omitempty"`
	// Kind: "" = a delos-dlna server, "delos" = a Delos server
	Kind          string `json:"kind,omitempty"`
	Pass          string `json:"pass,omitempty"`    // Delos only: to sign in again before the token (30 days) runs out
	Expires       int64  `json:"expires,omitempty"` // Delos token expiry (unix)
	NoOffline     bool   `json:"noOffline,omitempty"`
	ServerVersion string `json:"serverVersion,omitempty"`

	Name string `json:"name,omitempty"` // shown on the TV
	UUID string `json:"uuid"`
	Port int    `json:"port,omitempty"`
	Off  bool   `json:"off,omitempty"` // DLNA server stopped

	OnlineOff bool     `json:"onlineOff,omitempty"` // hide the server's libraries
	Hidden    []string `json:"hidden,omitempty"`    // server libraries not shown

	ConvertAt string   `json:"convertAt,omitempty"` // "server" (default) | "here"
	NoFix     bool     `json:"noFix,omitempty"`     // don't convert audio at all
	BadAudio  []string `json:"badAudio,omitempty"`  // default dts, truehd

	Folders     []Folder `json:"folders,omitempty"`
	DownloadDir string   `json:"downloadDir,omitempty"`
	AutoCopy    bool     `json:"autoCopy,omitempty"` // make TV copies of new local files by itself
	NoAwake     bool     `json:"noAwake,omitempty"`  // let the computer sleep even while a TV watches

	NoAutoUpdate bool `json:"noAutoUpdate,omitempty"` // don't install new releases by themselves
}

func (s *Settings) badAudio() []string {
	if len(s.BadAudio) == 0 {
		return media.DefaultBadAudio
	}
	return s.BadAudio
}

type Client struct {
	cfg  Config
	ff   *media.FFmpeg
	dlna *dlna.Server

	mu        sync.Mutex
	settings  Settings
	online    *library // last library from the server
	onlineAt  time.Time
	onlineErr string
	local     *localIndex
	offline   *offlineStore
	copies    *copyStore
	probes    *probeStore
	play      *playTo
	upd       *update.Updater
	awake     *keepAwake
	logs      []string
}

func (c *Client) path(n string) string { return filepath.Join(c.cfg.DataDir, n) }

func (c *Client) logf(f string, a ...any) {
	m := fmt.Sprintf(f, a...)
	log.Print(m)
	c.mu.Lock()
	c.logs = append(c.logs, time.Now().Format("15:04:05")+" "+m)
	if len(c.logs) > 200 {
		c.logs = c.logs[len(c.logs)-200:]
	}
	c.mu.Unlock()
}

func New(cfg Config) (*Client, error) {
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, err
	}
	c := &Client{cfg: cfg}
	if b, err := os.ReadFile(c.path("client.json")); err == nil {
		json.Unmarshal(b, &c.settings)
	}
	if c.settings.UUID == "" {
		b := make([]byte, 16)
		rand.Read(b)
		b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
		h := hex.EncodeToString(b)
		c.settings.UUID = h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
		c.save()
	}
	c.ff = media.NewFFmpeg(c.path("ffmpeg"))
	c.local = newLocalIndex(c)
	c.offline = newOfflineStore(c)
	c.copies = newCopyStore(c)
	c.probes = newProbeStore(c)
	c.play = newPlayTo(c)
	c.upd = &update.Updater{Version: cfg.Version, Logf: c.logf, Before: c.save,
		Auto: func() bool { return !c.Settings().NoAutoUpdate },
		Busy: func() bool {
			c.mu.Lock()
			d := c.dlna
			c.mu.Unlock()
			return (d != nil && (d.Watching() || d.Converting() > 0)) || c.copies.busy() || c.offline.busy()
		}}
	c.awake = &keepAwake{}
	var lib library
	if b, err := os.ReadFile(c.path("online.json")); err == nil && json.Unmarshal(b, &lib) == nil {
		c.online = &lib
	}
	return c, nil
}

func (c *Client) Settings() Settings {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.settings
	s.Folders = append([]Folder(nil), c.settings.Folders...)
	s.Hidden = append([]string(nil), c.settings.Hidden...)
	return s
}

func (c *Client) update(f func(*Settings)) {
	c.mu.Lock()
	f(&c.settings)
	c.mu.Unlock()
	c.save()
	if c.dlna != nil {
		c.dlna.Touch()
	}
}

func (c *Client) save() {
	c.mu.Lock()
	b, _ := json.MarshalIndent(c.settings, "", " ")
	c.mu.Unlock()
	tmp := c.path("client.json.tmp")
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, c.path("client.json"))
	}
}

func (c *Client) name() string {
	s := c.Settings()
	if s.Name != "" {
		return s.Name
	}
	h, _ := os.Hostname()
	if h == "" {
		return "delos-dlna"
	}
	return "delos-dlna (" + h + ")"
}

func (c *Client) downloadDir() string {
	if d := c.Settings().DownloadDir; d != "" {
		return d
	}
	return c.path("offline")
}

func (c *Client) Run(ctx context.Context) error {
	// the settings page: this computer only, unless a password is set for other devices
	ln, err := update.Listen("tcp", c.cfg.UI)
	if err != nil {
		return fmt.Errorf("settings page on %s: %w", c.cfg.UI, err)
	}
	ui := &http.Server{Handler: c.routes(), ReadHeaderTimeout: 20 * time.Second}
	go ui.Serve(ln)
	url := "http://" + strings.Replace(ln.Addr().String(), "0.0.0.0", "localhost", 1)
	url = strings.Replace(url, "127.0.0.1", "localhost", 1)
	c.logf("delos-dlna client %s — settings: %s", c.cfg.Version, url)
	if p, _ := c.ff.Paths(); p == "" {
		c.logf("ffmpeg not found: download it on the settings page to convert audio here and read local files")
	}
	if c.cfg.OpenBrowser && !update.Restarted() {
		openBrowser(url)
	}
	go c.upd.Loop(ctx)
	if !c.Settings().Off {
		if err := c.startDLNA(); err != nil {
			c.logf("DLNA: %v", err)
		}
	}
	go c.refreshOnline()
	c.local.Scan()
	c.offline.resume()

	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			c.awake.Set(false)
			c.stopDLNA()
			sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			ui.Shutdown(sctx)
			cancel()
			return nil
		case <-tick.C:
			n++
			// no sleep while a TV watches (or paused within a few minutes), converting or downloading
			busy := (c.dlna != nil && c.dlna.Watching()) || c.copies.busy() || c.offline.busy()
			c.awake.Set(busy && !c.Settings().NoAwake)
			if n%180 == 0 { // 15 min
				go c.refreshOnline()
			}
			if n%360 == 0 { // 30 min
				c.local.Scan()
			}
		}
	}
}

func (c *Client) startDLNA() error {
	c.mu.Lock()
	if c.dlna != nil && c.dlna.Running() {
		c.mu.Unlock()
		return nil
	}
	port := c.settings.Port
	c.mu.Unlock()
	d := &dlna.Server{Name: c.name(), UUID: c.Settings().UUID, Port: port, Entries: c.entries,
		FFmpeg: func() string { p, _ := c.ff.Paths(); return p }, Icon: iconPNG, Logf: c.logf}
	if err := d.Start(); err != nil {
		return err
	}
	c.mu.Lock()
	c.dlna = d
	c.mu.Unlock()
	return nil
}

func (c *Client) stopDLNA() {
	c.mu.Lock()
	d := c.dlna
	c.dlna = nil
	c.mu.Unlock()
	if d != nil {
		d.Stop()
	}
}

func (c *Client) touch() {
	c.mu.Lock()
	d := c.dlna
	c.mu.Unlock()
	if d != nil {
		d.Touch()
	}
}

var errNotConnected = errors.New("not connected to a server")
