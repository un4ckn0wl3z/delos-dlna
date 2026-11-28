package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// offline: files downloaded from the server so they play without it.

type offlineEntry struct {
	Item    Item   `json:"item"`    // as the server described it
	LibName string `json:"libName"` // its library's name
	File    string `json:"file"`
	Poster  string `json:"poster,omitempty"`
	Done    bool   `json:"done"`
	Got     int64  `json:"got"`
	Error   string `json:"error,omitempty"`
	Added   int64  `json:"added"`
}

type offlineStore struct {
	c       *Client
	mu      sync.Mutex
	entries map[string]*offlineEntry // by server item id
	queue   []string
	active  string
	cancel  func()
	speed   float64 // bytes/s
}

func newOfflineStore(c *Client) *offlineStore {
	o := &offlineStore{c: c, entries: map[string]*offlineEntry{}}
	if b, err := os.ReadFile(c.path("offline.json")); err == nil {
		json.Unmarshal(b, &o.entries)
	}
	return o
}

func (o *offlineStore) saveLocked() {
	b, _ := json.MarshalIndent(o.entries, "", " ")
	os.WriteFile(o.c.path("offline.json.tmp"), b, 0o600)
	os.Rename(o.c.path("offline.json.tmp"), o.c.path("offline.json"))
}

func (o *offlineStore) busy() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.active != ""
}

type offlineView struct {
	offlineEntry
	Queued bool    `json:"queued"`
	Active bool    `json:"active"`
	Speed  float64 `json:"speed,omitempty"`
}

func (o *offlineStore) list() []offlineView {
	o.mu.Lock()
	defer o.mu.Unlock()
	q := map[string]bool{}
	for _, id := range o.queue {
		q[id] = true
	}
	out := make([]offlineView, 0, len(o.entries))
	for id, e := range o.entries {
		v := offlineView{offlineEntry: *e, Queued: q[id], Active: o.active == id}
		if v.Active {
			v.Speed = o.speed
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Added > out[j].Added })
	return out
}

// ready: downloaded files (for the TVs).
func (o *offlineStore) ready() []offlineEntry {
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []offlineEntry
	for _, e := range o.entries {
		if e.Done {
			out = append(out, *e)
		}
	}
	return out
}

var reBad = regexp.MustCompile(`[<>:"\\|?*\x00-\x1f]`)

func safePart(s string) string {
	s = strings.TrimSpace(reBad.ReplaceAllString(s, "_"))
	s = strings.Trim(s, ". ")
	if s == "" {
		return "_"
	}
	return s
}

// Add queues server items for download.
func (o *offlineStore) Add(ids []string) error {
	lib, _ := o.c.onlineLib()
	if lib == nil {
		return errNotConnected
	}
	if st := o.c.Settings(); st.Kind == kindDelos && st.NoOffline {
		return errors.New("this Delos account may not save files for offline use — an admin can allow it (Users → Offline)")
	}
	byID := map[string]*Item{}
	for i := range lib.Items {
		byID[lib.Items[i].ID] = &lib.Items[i]
	}
	names := map[string]string{}
	for _, l := range lib.Libraries {
		names[l.ID] = l.Name
	}
	dir := o.c.downloadDir()
	o.mu.Lock()
	for _, id := range ids {
		it := byID[id]
		if it == nil {
			continue
		}
		if e := o.entries[id]; e != nil && (e.Done || o.active == id || contains(o.queue, id)) {
			continue
		}
		parts := []string{dir, safePart(names[it.Lib])}
		for _, p := range strings.Split(it.Path, "/") {
			parts = append(parts, safePart(p))
		}
		o.entries[id] = &offlineEntry{Item: *it, LibName: names[it.Lib], File: filepath.Join(parts...), Added: time.Now().Unix()}
		o.queue = append(o.queue, id)
	}
	o.saveLocked()
	o.mu.Unlock()
	go o.run()
	return nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// resume: downloads that were cut off restart (at start-up).
func (o *offlineStore) resume() {
	o.mu.Lock()
	for id, e := range o.entries {
		if !e.Done && e.Error == "" && !contains(o.queue, id) {
			o.queue = append(o.queue, id)
		}
	}
	n := len(o.queue)
	o.mu.Unlock()
	if n > 0 {
		go o.run()
	}
}

func (o *offlineStore) Remove(id string) {
	o.mu.Lock()
	e := o.entries[id]
	if o.active == id && o.cancel != nil {
		o.cancel()
	}
	out := o.queue[:0]
	for _, q := range o.queue {
		if q != id {
			out = append(out, q)
		}
	}
	o.queue = out
	delete(o.entries, id)
	o.saveLocked()
	o.mu.Unlock()
	if e != nil {
		os.Remove(e.File)
		os.Remove(e.File + ".part")
		if e.Poster != "" {
			os.Remove(e.Poster)
		}
		// tidy empty folders up to the download folder
		root := filepath.Clean(o.c.downloadDir())
		for d := filepath.Dir(e.File); strings.HasPrefix(d, root) && d != root; d = filepath.Dir(d) {
			if os.Remove(d) != nil {
				break
			}
		}
	}
	o.c.copies.Delete("o:" + id)
	o.c.touch()
}

// Retry: a failed download goes back in the queue.
func (o *offlineStore) Retry(id string) {
	o.mu.Lock()
	if e := o.entries[id]; e != nil && !e.Done {
		e.Error = ""
		if !contains(o.queue, id) && o.active != id {
			o.queue = append(o.queue, id)
		}
	}
	o.mu.Unlock()
	go o.run()
}

func (o *offlineStore) run() {
	o.mu.Lock()
	if o.active != "" {
		o.mu.Unlock()
		return
	}
	for len(o.queue) > 0 {
		id := o.queue[0]
		o.queue = o.queue[1:]
		e := o.entries[id]
		if e == nil {
			continue
		}
		o.active = id
		stop := make(chan struct{})
		o.cancel = sync.OnceFunc(func() { close(stop) })
		o.mu.Unlock()
		err := o.download(e, stop)
		o.mu.Lock()
		if cur := o.entries[id]; cur != nil {
			if err != nil {
				select {
				case <-stop: // removed
				default:
					cur.Error = err.Error()
					o.c.logf("download %s: %v", e.Item.Title, err)
				}
			} else {
				cur.Done, cur.Error = true, ""
				o.c.logf("downloaded %s", e.Item.Title)
			}
		}
		o.active, o.cancel, o.speed = "", nil, 0
		o.saveLocked()
		o.c.touch()
	}
	o.mu.Unlock()
	o.c.copies.auto()
}

func (o *offlineStore) download(e *offlineEntry, stop chan struct{}) error {
	if err := os.MkdirAll(filepath.Dir(e.File), 0o755); err != nil {
		return err
	}
	// the poster first (small)
	if art, auth := o.c.artFor(&e.Item); art != "" && e.Poster == "" {
		p := strings.TrimSuffix(e.File, filepath.Ext(e.File)) + ".poster.jpg"
		if o.fetchTo(art, auth, p, 0, nil, stop) == nil {
			o.mu.Lock()
			e.Poster = p
			o.mu.Unlock()
		}
	}
	part := e.File + ".part"
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
	}
	return o.fetchTo(o.c.streamURL(&e.Item), true, part, have, func(n int64) {
		o.mu.Lock()
		e.Got = n
		o.mu.Unlock()
	}, stop, func() error {
		st, err := os.Stat(part)
		if err != nil {
			return err
		}
		if e.Item.Size > 0 && st.Size() != e.Item.Size {
			return fmt.Errorf("got %d of %d bytes", st.Size(), e.Item.Size)
		}
		return os.Rename(part, e.File)
	})
}

// fetchTo downloads url into dst, resuming from have bytes.
func (o *offlineStore) fetchTo(url string, auth bool, dst string, have int64, progress func(int64), stop chan struct{}, done ...func() error) error {
	req, _ := http.NewRequest("GET", url, nil)
	if auth {
		for k, v := range o.c.authHeaders() {
			req.Header.Set(k, v)
		}
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	cl := &http.Client{} // no overall timeout: films are big
	resp, err := cl.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	go func() { <-stop; resp.Body.Close() }()
	flags := os.O_CREATE | os.O_WRONLY
	switch resp.StatusCode {
	case 206:
		flags |= os.O_APPEND
	case 200:
		flags |= os.O_TRUNC
		have = 0
	case 416:
		// already complete
	default:
		return fmt.Errorf("server: %s", resp.Status)
	}
	if resp.StatusCode != 416 {
		f, err := os.OpenFile(dst, flags, 0o644)
		if err != nil {
			return err
		}
		buf := make([]byte, 512<<10)
		n := have
		t0, n0 := time.Now(), have
		for {
			k, rerr := resp.Body.Read(buf)
			if k > 0 {
				if _, werr := f.Write(buf[:k]); werr != nil {
					f.Close()
					return werr
				}
				n += int64(k)
				if progress != nil {
					progress(n)
				}
				if dt := time.Since(t0).Seconds(); dt > 2 {
					o.mu.Lock()
					o.speed = float64(n-n0) / dt
					o.mu.Unlock()
					t0, n0 = time.Now(), n
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				f.Close()
				select {
				case <-stop:
					return errors.New("stopped")
				default:
				}
				return rerr
			}
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	for _, d := range done {
		if err := d(); err != nil {
			return err
		}
	}
	return nil
}
