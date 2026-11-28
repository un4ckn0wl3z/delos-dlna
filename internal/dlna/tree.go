package dlna

import (
	"fmt"
	"html"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
)

// node: a folder or a file in the tree the TV browses.
type node struct {
	id, parent, title, cls, art string
	entry                       *Entry
	children                    []*node
}

func (n *node) isItem() bool { return n.entry != nil }

func x(s any) string { return html.EscapeString(fmt.Sprint(s)) }

func dur(secs float64) string {
	t := int(secs + 0.5)
	return fmt.Sprintf("%d:%02d:%02d.000", t/3600, t/60%60, t%60)
}

func movieTitle(e *Entry) string {
	if e.Year > 0 && e.Kind == "movie" {
		return fmt.Sprintf("%s (%d)", e.Title, e.Year)
	}
	return e.Title
}

func epTitle(e *Entry, withShow bool) string {
	t := fmt.Sprintf("S%02dE%02d", e.Season, e.Episode)
	if e.EpisodeTitle != "" {
		t += " · " + e.EpisodeTitle
	}
	if withShow && e.Show != "" {
		t = e.Show + " · " + t
	}
	return t
}

// Label: how a file is named in lists ("Show · S01E02 · Title", "Film (2020)").
func Label(e *Entry) string {
	if e.Kind == "episode" {
		return epTitle(e, true)
	}
	return movieTitle(e)
}

func lower(s string) string { return strings.ToLower(s) }

// artOf: the picture's path on this server ("" = none).
func artOf(e *Entry) string {
	if e.Poster == "" {
		return ""
	}
	if !strings.HasPrefix(e.Poster, "http") {
		if _, err := os.Stat(e.Poster); err != nil {
			return ""
		}
	}
	return "a/" + ID(e.Key)
}

func classOf(e *Entry) string {
	switch e.Kind {
	case "music":
		return "object.item.audioItem.musicTrack"
	case "movie":
		return "object.item.videoItem.movie"
	}
	return "object.item.videoItem"
}

// tree builds the whole browse tree from the current entries.
func (s *Server) tree() map[string]*node {
	all := map[string]*node{}
	add := func(n *node) *node {
		if n.cls == "" {
			n.cls = "object.container.storageFolder"
		}
		all[n.id] = n
		if p := all[n.parent]; p != nil {
			p.children = append(p.children, n)
		}
		return n
	}
	add(&node{id: "0", parent: "-1", title: s.Name})

	var list []*Entry
	for _, e := range s.Entries() {
		e := e
		if e.Remote() {
			list = append(list, &e)
		} else if e.File != "" {
			if _, err := os.Stat(e.File); err == nil {
				list = append(list, &e)
			}
		}
	}
	item := func(parent string, e *Entry, title string) {
		add(&node{id: parent + "/i" + ID(e.Key), parent: parent, title: title, entry: e, cls: classOf(e), art: artOf(e)})
	}
	byTitle := func(l []*Entry) {
		sort.SliceStable(l, func(i, j int) bool { return lower(l[i].Title) < lower(l[j].Title) })
	}

	// Movies / TV shows / Videos / Music under pid; with only one kind (and !folders), straight in pid
	kinds := func(pid string, list []*Entry, folders bool) {
		var movies, eps, vids, songs []*Entry
		for _, e := range list {
			switch e.Kind {
			case "movie":
				movies = append(movies, e)
			case "episode":
				eps = append(eps, e)
			case "music":
				songs = append(songs, e)
			default:
				vids = append(vids, e)
			}
		}
		nonEmpty := 0
		for _, l := range [][]*Entry{movies, eps, vids, songs} {
			if len(l) > 0 {
				nonEmpty++
			}
		}
		flat := !folders && nonEmpty == 1
		folder := func(id, title string) string {
			if flat {
				return pid
			}
			add(&node{id: pid + "/" + id, parent: pid, title: title})
			return pid + "/" + id
		}
		if len(movies) > 0 {
			byTitle(movies)
			f := folder("m", "Movies")
			for _, e := range movies {
				item(f, e, movieTitle(e))
			}
		}
		if len(eps) > 0 {
			f := folder("t", "TV shows")
			shows := map[string][]*Entry{}
			for _, e := range eps {
				sh := e.Show
				if sh == "" {
					sh = "Unknown show"
				}
				shows[sh] = append(shows[sh], e)
			}
			names := make([]string, 0, len(shows))
			for k := range shows {
				names = append(names, k)
			}
			sort.Slice(names, func(i, j int) bool { return lower(names[i]) < lower(names[j]) })
			for _, sh := range names {
				es := shows[sh]
				sid := f + "/" + ID(sh)
				poster := es[0]
				for _, e := range es {
					if artOf(e) != "" {
						poster = e
						break
					}
				}
				add(&node{id: sid, parent: f, title: sh, art: artOf(poster)})
				seasons := map[int]bool{}
				for _, e := range es {
					seasons[e.Season] = true
				}
				ss := make([]int, 0, len(seasons))
				for k := range seasons {
					ss = append(ss, k)
				}
				sort.Ints(ss)
				one := len(ss) == 1 // one season: episodes straight under the show
				for _, se := range ss {
					p := sid
					if !one {
						p = sid + "/s" + strconv.Itoa(se)
						t := "Season " + strconv.Itoa(se)
						if se == 0 {
							t = "Specials"
						}
						add(&node{id: p, parent: sid, title: t, art: artOf(poster)})
					}
					var l []*Entry
					for _, e := range es {
						if e.Season == se {
							l = append(l, e)
						}
					}
					sort.SliceStable(l, func(i, j int) bool { return l[i].Episode < l[j].Episode })
					for _, e := range l {
						item(p, e, epTitle(e, false))
					}
				}
			}
		}
		if len(vids) > 0 {
			byTitle(vids)
			f := folder("v", "Videos")
			for _, e := range vids {
				item(f, e, e.Title)
			}
		}
		if len(songs) > 0 {
			f := folder("a", "Music")
			add(&node{id: f + "/al", parent: f, title: "Albums"})
			add(&node{id: f + "/ar", parent: f, title: "Artists"})
			add(&node{id: f + "/all", parent: f, title: "All songs"})
			albums, artists := map[string][]*Entry{}, map[string][]*Entry{}
			for _, e := range songs {
				al, ar := e.Album, e.Artist
				if al == "" {
					al = "Unknown album"
				}
				if ar == "" {
					ar = "Unknown artist"
				}
				albums[al] = append(albums[al], e)
				artists[ar] = append(artists[ar], e)
			}
			byTrack := func(l []*Entry) func(i, j int) bool {
				return func(i, j int) bool {
					if l[i].Album != l[j].Album {
						return l[i].Album < l[j].Album
					}
					if l[i].Track != l[j].Track {
						return l[i].Track < l[j].Track
					}
					return l[i].Title < l[j].Title
				}
			}
			group := func(m map[string][]*Entry, under, cls string) {
				keys := make([]string, 0, len(m))
				for k := range m {
					keys = append(keys, k)
				}
				sort.Slice(keys, func(i, j int) bool { return lower(keys[i]) < lower(keys[j]) })
				for _, k := range keys {
					es := m[k]
					sort.SliceStable(es, byTrack(es))
					id := under + "/" + ID(k)
					add(&node{id: id, parent: under, title: k, cls: cls, art: artOf(es[0])})
					for _, e := range es {
						item(id, e, e.Title)
					}
				}
			}
			group(albums, f+"/al", "object.container.album.musicAlbum")
			group(artists, f+"/ar", "object.container.person.musicArtist")
			all := append([]*Entry(nil), songs...)
			byTitle(all)
			for _, e := range all {
				item(f+"/all", e, e.Title)
			}
		}
	}

	var local, online []*Entry
	for _, e := range list {
		if e.Section == "" {
			local = append(local, e)
		} else {
			online = append(online, e)
		}
	}
	var recent []*Entry
	for _, e := range local {
		if e.Kind != "music" {
			recent = append(recent, e)
		}
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].Added > recent[j].Added })
	if len(recent) > 0 {
		add(&node{id: "r", parent: "0", title: "Recently added"})
		for i, e := range recent {
			if i == 40 {
				break
			}
			t := movieTitle(e)
			if e.Kind == "episode" {
				t = epTitle(e, true)
			}
			item("r", e, t)
		}
	}
	// this computer's Movies, TV shows… sit in the root, next to Online
	kinds("0", local, true)
	if len(online) > 0 {
		add(&node{id: "o", parent: "0", title: "Online"})
		secs := map[string][]*Entry{}
		for _, e := range online {
			secs[e.Section] = append(secs[e.Section], e)
		}
		names := make([]string, 0, len(secs))
		for k := range secs {
			names = append(names, k)
		}
		sort.Slice(names, func(i, j int) bool { return lower(names[i]) < lower(names[j]) })
		for _, sec := range names {
			id := "o/" + ID(sec)
			add(&node{id: id, parent: "o", title: sec})
			kinds(id, secs[sec], false)
		}
	}
	return all
}

func (s *Server) didl(nodes []*node, base string) string {
	var b strings.Builder
	b.WriteString(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" ` +
		`xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:dlna="urn:schemas-dlna-org:metadata-1-0/" ` +
		`xmlns:sec="http://www.sec.co.kr/">`)
	for _, n := range nodes {
		artURI := ""
		if n.art != "" {
			artURI = `<upnp:albumArtURI dlna:profileID="JPEG_TN">` + base + "/" + n.art + `</upnp:albumArtURI>`
		}
		if !n.isItem() {
			fmt.Fprintf(&b, `<container id="%s" parentID="%s" restricted="1" searchable="0" childCount="%d"><dc:title>%s</dc:title><upnp:class>%s</upnp:class>%s</container>`,
				x(n.id), x(n.parent), len(n.children), x(n.title), n.cls, artURI)
			continue
		}
		e := n.entry
		id := ID(e.Key)
		conv := s.converts(e)
		ext := e.ext()
		if conv {
			ext = "mkv"
		}
		mime := media.Mime("x." + ext)
		var size int64
		if !conv {
			size = e.Size
			if size <= 0 && !e.Remote() {
				if st, err := os.Stat(e.File); err == nil {
					size = st.Size()
				}
			}
		}
		srt := ""
		if e.Kind != "music" && !e.Remote() {
			srt = srtOf(e.File)
		}
		fmt.Fprintf(&b, `<item id="%s" parentID="%s" restricted="1"><dc:title>%s</dc:title><upnp:class>%s</upnp:class>`, x(n.id), x(n.parent), x(n.title), n.cls)
		if e.Year > 0 {
			fmt.Fprintf(&b, "<dc:date>%d-01-01</dc:date>", e.Year)
		}
		if e.Overview != "" {
			b.WriteString("<dc:description>" + x(e.Overview) + "</dc:description>")
		}
		for _, g := range e.Genres {
			b.WriteString("<upnp:genre>" + x(g) + "</upnp:genre>")
		}
		if e.Kind == "music" {
			if e.Artist != "" {
				b.WriteString("<upnp:artist>" + x(e.Artist) + "</upnp:artist><dc:creator>" + x(e.Artist) + "</dc:creator>")
			}
			if e.Album != "" {
				b.WriteString("<upnp:album>" + x(e.Album) + "</upnp:album>")
			}
			if e.Track > 0 {
				fmt.Fprintf(&b, "<upnp:originalTrackNumber>%d</upnp:originalTrackNumber>", e.Track)
			}
		}
		if e.Kind == "episode" {
			if e.Show != "" {
				b.WriteString("<upnp:seriesTitle>" + x(e.Show) + "</upnp:seriesTitle>")
			}
			fmt.Fprintf(&b, "<upnp:episodeSeason>%d</upnp:episodeSeason><upnp:episodeNumber>%d</upnp:episodeNumber>", e.Season, e.Episode)
		}
		b.WriteString(artURI)
		if srt != "" {
			b.WriteString(`<sec:CaptionInfoEx sec:type="srt">` + base + "/s/" + id + `.srt</sec:CaptionInfoEx>`)
		}
		feat := dlnaFeatures(mime)
		if conv {
			feat = liveFeatures
		}
		attrs := ""
		if size > 0 {
			attrs += fmt.Sprintf(` size="%d"`, size)
		}
		if e.Duration > 0 {
			attrs += ` duration="` + dur(e.Duration) + `"`
		}
		fmt.Fprintf(&b, `<res protocolInfo="http-get:*:%s:%s"%s>%s/m/%s.%s</res>`, mime, feat, attrs, base, id, ext)
		if srt != "" {
			b.WriteString(`<res protocolInfo="http-get:*:text/srt:*">` + base + "/s/" + id + `.srt</res>`)
		}
		if n.art != "" {
			b.WriteString(`<res protocolInfo="http-get:*:image/jpeg:` + dlnaFeatures("image/jpeg") + `">` + base + "/" + n.art + `</res>`)
		}
		b.WriteString("</item>")
	}
	b.WriteString("</DIDL-Lite>")
	return b.String()
}
