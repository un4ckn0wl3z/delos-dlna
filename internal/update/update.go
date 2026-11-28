// Package update keeps delos-dlna up to date from its GitHub releases, the way Delos does:
// check every 6 hours, download this platform's archive, check it against SHA256SUMS, put the
// new binary in place of the running one (the old one is kept as .old) and restart — on Linux
// and macOS in the same process (exec, same PID, so run.sh and systemd keep tracking it), on
// Windows as a new process.
package update

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Repo: where releases come from (DELOS_DLNA_UPDATE_REPO for forks).
func Repo() string {
	if r := os.Getenv("DELOS_DLNA_UPDATE_REPO"); r != "" {
		return r
	}
	return "un4ckn0wl3z/delos-dlna"
}

func latestURL() string {
	if u := os.Getenv("DELOS_DLNA_UPDATE_URL"); u != "" { // tests
		return u
	}
	return "https://api.github.com/repos/" + Repo() + "/releases/latest"
}

// Restarted: this process was started by an update (don't open the browser again).
func Restarted() bool { return os.Getenv("DELOS_DLNA_RESTARTED") != "" }

type Release struct {
	Tag     string `json:"tag"`
	Version string `json:"version"`
	Notes   string `json:"notes,omitempty"`
	URL     string `json:"url"`
	Date    string `json:"date"`
	assets  map[string]string
}

type Status struct {
	Current    string   `json:"current"`
	Latest     *Release `json:"latest"`
	Available  bool     `json:"available"`
	Auto       bool     `json:"auto"`
	LastCheck  int64    `json:"lastCheck"`
	Error      string   `json:"error,omitempty"`
	Installing bool     `json:"installing"`
	Supported  bool     `json:"supported"`
	Why        string   `json:"why,omitempty"` // why it can't update itself
}

type Updater struct {
	Version string      // running version, "v0.2.0" ("dev" = never updates)
	Auto    func() bool // install by itself
	Busy    func() bool // something is playing: wait
	Logf    func(string, ...any)
	Before  func()             // just before the restart (flush state)
	Restart func(string) error // tests; nil = restart for real
	Exe     string             // tests: the binary to replace ("" = this program)

	mu         sync.Mutex
	latest     *Release
	lastCheck  time.Time
	lastErr    string
	installing bool
}

func (u *Updater) logf(f string, a ...any) {
	if u.Logf != nil {
		u.Logf(f, a...)
	}
}

// Newer: a > b for "1.2.10" vs "v1.2.9".
func Newer(a, b string) bool {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < 3; i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(strings.SplitN(pa[i], "-", 2)[0])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(strings.SplitN(pb[i], "-", 2)[0])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// AssetName: this platform's archive in a release, e.g. delos-dlna-0.2.0-linux-amd64.tar.gz.
func AssetName(version string) string {
	arch := runtime.GOARCH
	if arch == "arm" {
		arch = "armv7"
	}
	ext := ".tar.gz"
	if runtime.GOOS == "windows" {
		ext = ".zip"
	}
	return fmt.Sprintf("delos-dlna-%s-%s-%s%s", strings.TrimPrefix(version, "v"), runtime.GOOS, arch, ext)
}

func exeName() string {
	if runtime.GOOS == "windows" {
		return "delos-dlna.exe"
	}
	return "delos-dlna"
}

// supported: can this copy replace itself?
func (u *Updater) exe() (string, error) {
	if u.Exe != "" {
		return u.Exe, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

func (u *Updater) supported() (bool, string) {
	if u.Version == "" || u.Version == "dev" {
		return false, "a development build doesn't update itself"
	}
	if os.Getenv("DELOS_DOCKER") != "" {
		return false, "in Docker, update the image: docker compose pull && docker compose up -d"
	}
	exe, err := u.exe()
	if err != nil {
		return false, err.Error()
	}
	f, err := os.CreateTemp(filepath.Dir(exe), ".delos-dlna-write-test-*")
	if err != nil {
		return false, "can't write to " + filepath.Dir(exe) + " (installed by a package manager? update it there)"
	}
	f.Close()
	os.Remove(f.Name())
	return true, ""
}

func (u *Updater) Check() error {
	req, _ := http.NewRequest("GET", latestURL(), nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "delos-dlna/"+u.Version)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.lastCheck = time.Now()
	if err != nil {
		u.lastErr = err.Error()
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		u.lastErr = "GitHub: " + resp.Status
		return errors.New(u.lastErr)
	}
	var r struct {
		TagName     string `json:"tag_name"`
		Body        string `json:"body"`
		HTMLURL     string `json:"html_url"`
		PublishedAt string `json:"published_at"`
		Assets      []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		u.lastErr = err.Error()
		return err
	}
	rel := &Release{Tag: r.TagName, Version: strings.TrimPrefix(r.TagName, "v"), Notes: r.Body, URL: r.HTMLURL, Date: r.PublishedAt, assets: map[string]string{}}
	for _, a := range r.Assets {
		rel.assets[a.Name] = a.URL
	}
	u.latest, u.lastErr = rel, ""
	return nil
}

func (u *Updater) Status() Status {
	ok, why := u.supported()
	u.mu.Lock()
	defer u.mu.Unlock()
	st := Status{Current: u.Version, Latest: u.latest, Error: u.lastErr, Installing: u.installing, Supported: ok, Why: why}
	if u.Auto != nil {
		st.Auto = u.Auto()
	}
	if !u.lastCheck.IsZero() {
		st.LastCheck = u.lastCheck.Unix()
	}
	st.Available = u.latest != nil && u.Version != "dev" && Newer(u.latest.Version, u.Version)
	return st
}

func get(url string, max int64) ([]byte, error) {
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "delos-dlna")
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("download %s: %s", path.Base(url), resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err == nil && int64(len(b)) > max {
		err = fmt.Errorf("%s is too big", path.Base(url))
	}
	return b, err
}

// binaryFrom takes delos-dlna(.exe) out of a release archive.
func binaryFrom(name string, archive []byte) ([]byte, error) {
	want := exeName()
	if strings.HasSuffix(name, ".zip") {
		z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, err
		}
		for _, f := range z.File {
			if path.Base(f.Name) == want && !f.FileInfo().IsDir() {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(io.LimitReader(rc, 200<<20))
			}
		}
		return nil, fmt.Errorf("%s has no %s", name, want)
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			return nil, fmt.Errorf("%s has no %s", name, want)
		}
		if path.Base(h.Name) == want && h.Typeflag == tar.TypeReg {
			return io.ReadAll(io.LimitReader(tr, 200<<20))
		}
	}
}

// Install downloads, checks and swaps the binary, then restarts. It only returns on error.
func (u *Updater) Install() error {
	if ok, why := u.supported(); !ok {
		return errors.New(why)
	}
	u.mu.Lock()
	if u.installing {
		u.mu.Unlock()
		return errors.New("an update is already being installed")
	}
	rel := u.latest
	u.installing = true
	u.mu.Unlock()
	defer func() { u.mu.Lock(); u.installing = false; u.mu.Unlock() }()
	if rel == nil {
		return errors.New("check for updates first")
	}
	name := AssetName(rel.Version)
	aURL, sURL := rel.assets[name], rel.assets["SHA256SUMS"]
	if aURL == "" || sURL == "" {
		return fmt.Errorf("release %s has no %s or SHA256SUMS", rel.Tag, name)
	}
	sums, err := get(sURL, 1<<20)
	if err != nil {
		return err
	}
	want := ""
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = strings.ToLower(f[0])
		}
	}
	if want == "" {
		return fmt.Errorf("SHA256SUMS has no entry for %s", name)
	}
	archive, err := get(aURL, 300<<20)
	if err != nil {
		return err
	}
	if h := sha256.Sum256(archive); hex.EncodeToString(h[:]) != want {
		return fmt.Errorf("%s doesn't match its checksum — not installed", name)
	}
	bin, err := binaryFrom(name, archive)
	if err != nil {
		return err
	}
	exe, err := u.exe()
	if err != nil {
		return err
	}
	tmp := exe + ".new"
	if err := os.WriteFile(tmp, bin, 0o755); err != nil {
		return fmt.Errorf("can't write next to the program: %w", err)
	}
	old := exe + ".old"
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil { // Windows allows renaming the running .exe
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, exe); err != nil {
		os.Rename(old, exe)
		return err
	}
	u.logf("updated %s → v%s, restarting", u.Version, rel.Version)
	if u.Before != nil {
		u.Before()
	}
	time.Sleep(300 * time.Millisecond) // let the answer to the page go out
	if u.Restart != nil {
		return u.Restart(exe)
	}
	return restart(exe)
}

// Loop checks a minute after start, then every 6 hours, and installs when Auto says so and nothing plays.
func (u *Updater) Loop(ctx context.Context) {
	cleanup()
	if ok, _ := u.supported(); !ok {
		return
	}
	wait := time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if err := u.Check(); err != nil {
			u.logf("update check: %v", err)
		}
		st := u.Status()
		wait = 6 * time.Hour
		if st.Available && st.Auto {
			if u.Busy != nil && u.Busy() {
				u.logf("update v%s ready: waiting until nothing plays", st.Latest.Version)
				wait = 15 * time.Minute
			} else if err := u.Install(); err != nil {
				u.logf("update: %v", err)
				u.mu.Lock()
				u.lastErr = err.Error()
				u.mu.Unlock()
			}
		}
	}
}

// cleanup removes the previous binary kept by the last update (Windows can't delete it while it runs).
func cleanup() {
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			os.Remove(exe + ".old") // fails harmlessly while the old one is still exiting
		}
	}
}
