package client

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/un4ckn0wl3z/delos-dlna/internal/dlna"
	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
)

// TV copies: files whose audio the TV can't play, converted ahead of time (video copied,
// audio → AC3) and kept here — they then play like any file, with instant seeking.

type copyInfo struct {
	File string `json:"file"`
	Sig  string `json:"sig"` // the original's size: a new version needs a new copy
	Size int64  `json:"size"`
}

type copyStore struct {
	c        *Client
	mu       sync.Mutex
	copies   map[string]copyInfo // by entry key
	queue    []string
	active   string
	title    string
	progress float64
	err      string
	proc     *exec.Cmd
	cancel   bool
}

func newCopyStore(c *Client) *copyStore {
	s := &copyStore{c: c, copies: map[string]copyInfo{}}
	if b, err := os.ReadFile(c.path("copies.json")); err == nil {
		json.Unmarshal(b, &s.copies)
	}
	return s
}

func (s *copyStore) saveLocked() {
	b, _ := json.MarshalIndent(s.copies, "", " ")
	os.WriteFile(s.c.path("copies.json"), b, 0o600)
}

func (s *copyStore) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active != ""
}

// lookup: the ready copy for an entry (or nothing).
func (s *copyStore) lookup(key string, size int64) (copyInfo, bool) {
	s.mu.Lock()
	ci, ok := s.copies[key]
	s.mu.Unlock()
	if !ok || ci.Sig != strconv.FormatInt(size, 10) {
		return copyInfo{}, false
	}
	if _, err := os.Stat(ci.File); err != nil {
		return copyInfo{}, false
	}
	return ci, true
}

type copyRow struct {
	Key     string `json:"key"`
	Title   string `json:"title"`
	Where   string `json:"where"` // online · library / this computer / offline
	HasCopy bool   `json:"hasCopy"`
	Size    int64  `json:"size,omitempty"`
	Queued  bool   `json:"queued"`
	Active  bool   `json:"active"`
}

// rows: every file the TV would get converted, and whether it has a copy.
func (s *copyStore) rows() ([]copyRow, map[string]any) {
	var out []copyRow
	s.mu.Lock()
	q := map[string]bool{}
	for _, k := range s.queue {
		q[k] = true
	}
	active := s.active
	s.mu.Unlock()
	var total int64
	for _, e := range s.c.build(false) {
		if !e.Convert {
			continue
		}
		ci, ok := s.lookup(e.Key, e.Size)
		where := "this computer"
		if e.Section != "" {
			where = "online · " + e.Section
		} else if strings.HasPrefix(e.Key, "o:") {
			where = "offline"
		}
		r := copyRow{Key: e.Key, Title: dlna.Label(&e), Where: where, HasCopy: ok, Queued: q[e.Key], Active: active == e.Key}
		if ok {
			r.Size = ci.Size
			total += ci.Size
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title) })
	s.mu.Lock()
	act := s.active
	if act == "-" {
		act = ""
	}
	st := map[string]any{"active": act, "title": s.title, "progress": s.progress, "error": s.err, "queue": len(s.queue), "total": total}
	s.mu.Unlock()
	return out, st
}

// Make queues entries for converting ahead.
func (s *copyStore) Make(keys []string) error {
	if p, _ := s.c.ff.Paths(); p == "" {
		return fmt.Errorf("TV copies need ffmpeg on this computer — download it in Settings")
	}
	s.mu.Lock()
	for _, k := range keys {
		if k != s.active && !contains(s.queue, k) {
			s.queue = append(s.queue, k)
		}
	}
	s.err = ""
	s.mu.Unlock()
	go s.run()
	return nil
}

// auto: Settings → "make TV copies of new files on this computer by itself".
func (s *copyStore) auto() {
	st := s.c.Settings()
	if !st.AutoCopy {
		return
	}
	if p, _ := s.c.ff.Paths(); p == "" {
		return
	}
	var keys []string
	for _, e := range s.c.build(false) {
		if e.Convert && e.Section == "" {
			if _, ok := s.lookup(e.Key, e.Size); !ok {
				keys = append(keys, e.Key)
			}
		}
	}
	if len(keys) > 0 {
		s.Make(keys)
	}
}

func (s *copyStore) Cancel() {
	s.mu.Lock()
	s.queue = nil
	s.cancel = true
	if s.proc != nil && s.proc.Process != nil {
		s.proc.Process.Kill()
	}
	s.mu.Unlock()
}

func (s *copyStore) Delete(key string) {
	s.mu.Lock()
	ci, ok := s.copies[key]
	delete(s.copies, key)
	s.saveLocked()
	s.mu.Unlock()
	if ok {
		os.Remove(ci.File)
	}
	s.c.touch()
}

func (s *copyStore) run() {
	s.mu.Lock()
	if s.active != "" {
		s.mu.Unlock()
		return
	}
	s.active = "-" // reserved: one runner at a time
	s.mu.Unlock()
	for {
		s.mu.Lock()
		if len(s.queue) == 0 {
			s.active = ""
			s.mu.Unlock()
			return
		}
		key := s.queue[0]
		s.queue = s.queue[1:]
		s.mu.Unlock()
		var e *dlna.Entry
		for _, x := range s.c.build(false) { // (takes locks of its own: not under s.mu)
			if x.Key == key {
				x := x
				e = &x
				break
			}
		}
		if e == nil || !e.Convert {
			continue
		}
		s.mu.Lock()
		s.active, s.title, s.progress, s.cancel = key, dlna.Label(e), 0, false
		s.mu.Unlock()
		err := s.convert(e)
		s.mu.Lock()
		if err != nil && !s.cancel {
			s.err = s.title + ": " + err.Error()
		}
		msg := s.err
		s.active, s.proc = "-", nil
		s.mu.Unlock()
		if err != nil && msg != "" {
			s.c.logf("TV copy %s", msg)
		}
		s.c.touch()
	}
}

func (s *copyStore) convert(e *dlna.Entry) error {
	ff, _ := s.c.ff.Paths()
	dir := s.c.path("tv")
	os.MkdirAll(dir, 0o755)
	out := filepath.Join(dir, dlna.ID(e.Key)+".mkv")
	part := out + ".part"
	input, headers := e.File, map[string]string(nil)
	if e.Remote() {
		input, headers = e.URL, e.Headers
	} else if e.Origin != "" {
		input = e.Origin
	}
	srcExt := media.Ext(input)
	if e.Remote() {
		srcExt = e.SrcExt
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}
	if e.Remote() {
		args = append(args, "-reconnect", "1", "-reconnect_on_network_error", "1")
		if len(headers) > 0 {
			var b strings.Builder
			for k, v := range headers {
				b.WriteString(k + ": " + v + "\r\n")
			}
			args = append(args, "-headers", b.String())
		}
	}
	args = append(args, "-i", input)
	args = append(args, media.ConvertArgs(e.AudioIndex, e.AudioChannels, srcExt == "mkv")...)
	args = append(args, "-progress", "pipe:1", "-nostats", "-f", "matroska", part)
	cmd := exec.Command(ff, args...)
	stdout, _ := cmd.StdoutPipe()
	var stderr strings.Builder
	cmd.Stderr = &stderr
	s.mu.Lock()
	s.proc = cmd
	s.mu.Unlock()
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "out_time_us="); ok && e.Duration > 0 {
			us, _ := strconv.ParseFloat(v, 64)
			p := us / 1e6 / e.Duration
			if p > 1 {
				p = 1
			}
			s.mu.Lock()
			s.progress = p
			s.mu.Unlock()
		}
	}
	err := cmd.Wait()
	s.mu.Lock()
	cancelled := s.cancel
	s.mu.Unlock()
	if err != nil || cancelled {
		os.Remove(part)
		if cancelled {
			return fmt.Errorf("cancelled")
		}
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndex(msg, "\n"); i >= 0 {
			msg = msg[i+1:]
		}
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s", msg)
	}
	if err := os.Rename(part, out); err != nil {
		return err
	}
	st, _ := os.Stat(out)
	s.mu.Lock()
	s.copies[e.Key] = copyInfo{File: out, Sig: strconv.FormatInt(e.Size, 10), Size: st.Size()}
	s.saveLocked()
	s.mu.Unlock()
	return nil
}
