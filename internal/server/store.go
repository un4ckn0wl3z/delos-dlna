package server

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Library: a folder on the server whose files are offered to clients.
type Library struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	Type string `json:"type"` // auto | movies | tv | music
}

type Settings struct {
	Libraries      []Library `json:"libraries"`
	TMDBKey        string    `json:"tmdbKey,omitempty"`
	TMDBLang       string    `json:"tmdbLang,omitempty"`
	MaxConversions int       `json:"maxConversions,omitempty"` // live AC3 conversions at once (default 3)
	NoAutoUpdate   bool      `json:"noAutoUpdate,omitempty"`   // don't install new releases by themselves
	// rtorrent: its XML-RPC address (socket path, host:port, http(s)://user:pass@host/RPC2); "" = find it
	RTorrent    string  `json:"rtorrent,omitempty"`
	RTorrentOff bool    `json:"rtorrentOff,omitempty"`
	SeedRatio   float64 `json:"seedRatio,omitempty"`  // stop seeding torrents added here at this ratio (0 = no limit)
	SeedHours   float64 `json:"seedHours,omitempty"`  // … or after this many hours of seeding
	SeedAction  string  `json:"seedAction,omitempty"` // "stop" (default) | "remove" (from rtorrent; the files stay)
}

type User struct {
	Name    string `json:"name"`
	Hash    string `json:"hash"` // pbkdf2-sha256$iter$salt$key
	Admin   bool   `json:"admin,omitempty"`
	Created int64  `json:"created"`
	// Libraries this user may see (empty = all).
	Libraries []string `json:"libraries,omitempty"`
}

// Token: a signed-in device (a client or a browser).
type Token struct {
	Hash    string `json:"hash"` // sha256 of the token
	User    string `json:"user"`
	Device  string `json:"device"`
	Created int64  `json:"created"`
	Used    int64  `json:"used"`
	IP      string `json:"ip,omitempty"`
}

type store struct {
	dir      string
	mu       sync.Mutex
	settings Settings
	users    map[string]*User
	tokens   map[string]*Token
	mtimes   map[string]time.Time // of the files as last read or written (to notice `useradd` / `libadd`)
}

func (s *store) stampLocked(name string) {
	if st, err := os.Stat(filepath.Join(s.dir, name)); err == nil {
		s.mtimes[name] = st.ModTime()
	}
}

func (s *store) changedLocked(name string) bool {
	st, err := os.Stat(filepath.Join(s.dir, name))
	return err == nil && !st.ModTime().Equal(s.mtimes[name])
}

// Reload reads users.json and settings.json again when something else changed them
// (delos-dlna server useradd / libadd while the server runs). true = the settings changed.
func (s *store) Reload() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changedLocked("users.json") {
		var us []*User
		loadJSON(filepath.Join(s.dir, "users.json"), &us)
		if len(us) > 0 {
			s.users = map[string]*User{}
			for _, u := range us {
				s.users[strings.ToLower(u.Name)] = u
			}
		}
		s.stampLocked("users.json")
	}
	if s.changedLocked("settings.json") {
		var st Settings
		loadJSON(filepath.Join(s.dir, "settings.json"), &st)
		s.settings = st
		s.stampLocked("settings.json")
		return true
	}
	return false
}

func loadJSON(p string, v any) {
	if b, err := os.ReadFile(p); err == nil {
		json.Unmarshal(b, v)
	}
}

func saveJSON(p string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func openStore(dir string) (*store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &store{dir: dir, users: map[string]*User{}, tokens: map[string]*Token{}, mtimes: map[string]time.Time{}}
	loadJSON(filepath.Join(dir, "settings.json"), &s.settings)
	var us []*User
	loadJSON(filepath.Join(dir, "users.json"), &us)
	for _, u := range us {
		s.users[strings.ToLower(u.Name)] = u
	}
	var ts []*Token
	loadJSON(filepath.Join(dir, "tokens.json"), &ts)
	for _, t := range ts {
		s.tokens[t.Hash] = t
	}
	s.stampLocked("users.json")
	s.stampLocked("settings.json")
	return s, nil
}

func (s *store) saveSettingsLocked() error {
	err := saveJSON(filepath.Join(s.dir, "settings.json"), s.settings)
	s.stampLocked("settings.json")
	return err
}

func (s *store) saveUsersLocked() error {
	us := make([]*User, 0, len(s.users))
	for _, u := range s.users {
		us = append(us, u)
	}
	sort.Slice(us, func(i, j int) bool { return us[i].Name < us[j].Name })
	err := saveJSON(filepath.Join(s.dir, "users.json"), us)
	s.stampLocked("users.json")
	return err
}

func (s *store) saveTokensLocked() error {
	ts := make([]*Token, 0, len(s.tokens))
	for _, t := range s.tokens {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].Created < ts[j].Created })
	return saveJSON(filepath.Join(s.dir, "tokens.json"), ts)
}

func (s *store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.settings
	c.Libraries = append([]Library(nil), s.settings.Libraries...)
	return c
}

func (s *store) UpdateSettings(f func(*Settings)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.settings)
	return s.saveSettingsLocked()
}

// ------------------------------------------------------------------ passwords

const pbkdfIter = 210000

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	key, _ := pbkdf2.Key(sha256.New, pw, salt, pbkdfIter, 32)
	return "pbkdf2-sha256$" + itoa(pbkdfIter) + "$" + hex.EncodeToString(salt) + "$" + hex.EncodeToString(key)
}

func checkPassword(hash, pw string) bool {
	p := strings.Split(hash, "$")
	if len(p) != 4 || p[0] != "pbkdf2-sha256" {
		return false
	}
	iter := atoi(p[1])
	salt, err1 := hex.DecodeString(p[2])
	want, err2 := hex.DecodeString(p[3])
	if err1 != nil || err2 != nil || iter < 1000 {
		return false
	}
	got, _ := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// ------------------------------------------------------------------ users

var errName = errors.New("names are 1–32 letters, digits, dots, dashes or underscores")

func validName(n string) bool {
	if n == "" || len(n) > 32 {
		return false
	}
	for _, c := range n {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func (s *store) HasUsers() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.users) > 0
}

func (s *store) AddUser(name, pw string, admin bool) error {
	if !validName(name) {
		return errName
	}
	if len(pw) < 6 {
		return errors.New("passwords need at least 6 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.users[strings.ToLower(name)] != nil {
		return errors.New("that name is taken")
	}
	s.users[strings.ToLower(name)] = &User{Name: name, Hash: hashPassword(pw), Admin: admin, Created: time.Now().Unix()}
	return s.saveUsersLocked()
}

func (s *store) User(name string) *User {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u := s.users[strings.ToLower(name)]; u != nil {
		c := *u
		return &c
	}
	return nil
}

func (s *store) Users() []User {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]User, 0, len(s.users))
	for _, u := range s.users {
		c := *u
		c.Hash = ""
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

func (s *store) UpdateUser(name string, f func(*User) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.users[strings.ToLower(name)]
	if u == nil {
		return errors.New("no such user")
	}
	c := *u
	if err := f(&c); err != nil {
		return err
	}
	// never leave the server without an admin
	if u.Admin && !c.Admin && s.adminCountLocked() == 1 {
		return errors.New("this is the last admin")
	}
	*u = c
	return s.saveUsersLocked()
}

func (s *store) adminCountLocked() int {
	n := 0
	for _, u := range s.users {
		if u.Admin {
			n++
		}
	}
	return n
}

func (s *store) DeleteUser(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.users[strings.ToLower(name)]
	if u == nil {
		return errors.New("no such user")
	}
	if u.Admin && s.adminCountLocked() == 1 {
		return errors.New("this is the last admin")
	}
	delete(s.users, strings.ToLower(name))
	for h, t := range s.tokens {
		if strings.EqualFold(t.User, name) {
			delete(s.tokens, h)
		}
	}
	s.saveTokensLocked()
	return s.saveUsersLocked()
}

// Login checks the password and makes a token for the device.
func (s *store) Login(name, pw, device, ip string) (string, *User, error) {
	s.Reload()
	u := s.User(name)
	if u == nil || !checkPassword(u.Hash, pw) {
		time.Sleep(400 * time.Millisecond) // slow down guessing
		return "", nil, errors.New("wrong name or password")
	}
	b := make([]byte, 24)
	rand.Read(b)
	tok := hex.EncodeToString(b)
	sum := sha256.Sum256([]byte(tok))
	if device == "" {
		device = "device"
	}
	if len(device) > 60 {
		device = device[:60]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[hex.EncodeToString(sum[:])] = &Token{Hash: hex.EncodeToString(sum[:]), User: u.Name, Device: device,
		Created: time.Now().Unix(), Used: time.Now().Unix(), IP: ip}
	s.saveTokensLocked()
	u.Hash = ""
	return tok, u, nil
}

// Check: the user a token belongs to (nil = not signed in).
func (s *store) Check(tok, ip string) *User {
	if tok == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(tok))
	h := hex.EncodeToString(sum[:])
	s.mu.Lock()
	t := s.tokens[h]
	var u *User
	if t != nil {
		if uu := s.users[strings.ToLower(t.User)]; uu != nil {
			c := *uu
			c.Hash = ""
			u = &c
		}
		now := time.Now().Unix()
		if now-t.Used > 300 || t.IP != ip {
			t.Used, t.IP = now, ip
			s.saveTokensLocked()
		}
	}
	s.mu.Unlock()
	return u
}

func (s *store) Tokens() []Token {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Token, 0, len(s.tokens))
	for _, t := range s.tokens {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Used > out[j].Used })
	return out
}

func (s *store) Revoke(hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tokens, hash)
	s.saveTokensLocked()
}

func (s *store) RevokeToken(tok string) {
	sum := sha256.Sum256([]byte(tok))
	s.Revoke(hex.EncodeToString(sum[:]))
}
