package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TMDB v3 client (titles, years, overviews, genres, posters, episode names).
// The key can be a v3 API key or a v4 read access token ("eyJ…").
type TMDB struct {
	key, lang, base string
	client          *http.Client
	mu              sync.Mutex
	last            time.Time
}

func NewTMDB(key, lang string) *TMDB {
	base := os.Getenv("DELOS_TMDB_URL") // tests
	if base == "" {
		base = "https://api.themoviedb.org/3"
	}
	if lang == "" {
		lang = "en-US"
	}
	return &TMDB{key: strings.TrimSpace(key), lang: lang, base: strings.TrimRight(base, "/"), client: &http.Client{Timeout: 20 * time.Second}}
}

// ImageBase: where posters are fetched from (DELOS_TMDB_IMG for tests).
func imageBase() string {
	if b := os.Getenv("DELOS_TMDB_IMG"); b != "" {
		return strings.TrimRight(b, "/") + "/"
	}
	return "https://image.tmdb.org/t/p/w342"
}

// Meta: what we keep about a film or a show.
type Meta struct {
	ID       int               `json:"id"`
	Title    string            `json:"title"`
	Year     int               `json:"year,omitempty"`
	Overview string            `json:"overview,omitempty"`
	Genres   []string          `json:"genres,omitempty"`
	Poster   string            `json:"poster,omitempty"`   // TMDB path ("/abc.jpg")
	Episodes map[string]string `json:"episodes,omitempty"` // "S1E2" → title (shows)
	Fetched  int64             `json:"fetched"`
}

func (t *TMDB) get(path string, q url.Values, out any) error {
	if t.key == "" {
		return errors.New("no TMDB API key")
	}
	t.mu.Lock()
	if d := time.Since(t.last); d < 60*time.Millisecond {
		time.Sleep(60*time.Millisecond - d)
	}
	t.last = time.Now()
	t.mu.Unlock()
	if q == nil {
		q = url.Values{}
	}
	q.Set("language", t.lang)
	req, _ := http.NewRequest("GET", t.base+path, nil)
	if strings.HasPrefix(t.key, "eyJ") {
		req.Header.Set("Authorization", "Bearer "+t.key)
	} else {
		q.Set("api_key", t.key)
	}
	req.URL.RawQuery = q.Encode()
	req.Header.Set("Accept", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 {
		return errors.New("TMDB rejected the API key")
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("TMDB %s: %s", path, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func yearOf(date string) int {
	if len(date) >= 4 {
		y, _ := strconv.Atoi(date[:4])
		return y
	}
	return 0
}

var (
	reSequelNum = regexp.MustCompile(`(\S)\s+\d{1,2}(\s|$)`)
	reSpaces    = regexp.MustCompile(`\s+`)
)

// titleVariants: the parsed title, then looser forms TMDB is likelier to find.
func titleVariants(t string) []string {
	out := []string{t}
	add := func(v string) {
		v = strings.TrimSpace(reSpaces.ReplaceAllString(v, " "))
		if len(v) < 2 {
			return
		}
		for _, x := range out {
			if strings.EqualFold(x, v) {
				return
			}
		}
		out = append(out, v)
	}
	add(reSequelNum.ReplaceAllString(t, "$1$2"))
	for _, sep := range []string{" - ", ": "} {
		if i := strings.Index(t, sep); i > 0 {
			add(t[:i])
		}
	}
	return out
}

// Search: the TMDB id of the best match (0 = none). kind: movie | tv.
func (t *TMDB) Search(kind, title string, yr int) (int, error) {
	try := func(title string, withYear bool) (int, error) {
		q := url.Values{"query": {title}, "include_adult": {"false"}}
		if withYear && yr > 0 {
			if kind == "movie" {
				q.Set("year", strconv.Itoa(yr))
			} else {
				q.Set("first_air_date_year", strconv.Itoa(yr))
			}
		}
		var r struct {
			Results []struct {
				ID int `json:"id"`
			} `json:"results"`
		}
		if err := t.get("/search/"+kind, q, &r); err != nil {
			return 0, err
		}
		if len(r.Results) == 0 {
			return 0, nil
		}
		return r.Results[0].ID, nil
	}
	for _, v := range titleVariants(title) {
		id, err := try(v, true)
		if err == nil && id == 0 && yr > 0 {
			id, err = try(v, false)
		}
		if err != nil || id != 0 {
			return id, err
		}
	}
	return 0, nil
}

// Details of a film or a show.
func (t *TMDB) Details(kind string, id int) (*Meta, error) {
	var r struct {
		Title        string `json:"title"`
		Name         string `json:"name"`
		ReleaseDate  string `json:"release_date"`
		FirstAirDate string `json:"first_air_date"`
		Overview     string `json:"overview"`
		PosterPath   string `json:"poster_path"`
		Genres       []struct {
			Name string `json:"name"`
		} `json:"genres"`
	}
	if err := t.get(fmt.Sprintf("/%s/%d", kind, id), nil, &r); err != nil {
		return nil, err
	}
	m := &Meta{ID: id, Title: r.Title, Year: yearOf(r.ReleaseDate), Overview: r.Overview, Poster: r.PosterPath, Fetched: time.Now().Unix()}
	if kind == "tv" {
		m.Title, m.Year = r.Name, yearOf(r.FirstAirDate)
	}
	for _, g := range r.Genres {
		m.Genres = append(m.Genres, g.Name)
	}
	return m, nil
}

// Season: episode number → title.
func (t *TMDB) Season(id, season int) (map[int]string, error) {
	var r struct {
		Episodes []struct {
			N    int    `json:"episode_number"`
			Name string `json:"name"`
		} `json:"episodes"`
	}
	if err := t.get(fmt.Sprintf("/tv/%d/season/%d", id, season), nil, &r); err != nil {
		return nil, err
	}
	out := map[int]string{}
	for _, e := range r.Episodes {
		out[e.N] = e.Name
	}
	return out, nil
}
