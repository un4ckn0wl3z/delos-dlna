package client

import (
	"github.com/un4ckn0wl3z/delos-dlna/internal/dlna"
	"github.com/un4ckn0wl3z/delos-dlna/internal/media"
)

// entries: everything the TVs can browse right now (files with a TV copy play from it).
func (c *Client) entries() []dlna.Entry { return c.build(true) }

func mainAudio(a []media.Stream) (idx, ch int, codec string) {
	in := media.Info{Audio: a}
	m, ok := in.MainAudio()
	if !ok {
		return 0, 2, ""
	}
	return m.Index, m.Channels, m.Codec
}

// build lists the files: this computer's folders, the offline downloads and the server's libraries.
func (c *Client) build(useCopies bool) []dlna.Entry {
	st := c.Settings()
	bad := st.badAudio()
	needs := func(kind string, a []media.Stream) (bool, int, int) {
		idx, ch, codec := mainAudio(a)
		return !st.NoFix && kind != "music" && media.NeedsConvert(codec, bad), idx, ch
	}
	withCopy := func(e dlna.Entry) dlna.Entry {
		if !useCopies || !e.Convert {
			return e
		}
		ci, ok := c.copies.lookup(e.Key, e.Size)
		if !ok {
			return e
		}
		if !e.Remote() {
			e.Origin = e.File
		}
		e.File, e.URL, e.SrcExt, e.Size = ci.File, "", "", ci.Size
		e.Convert, e.ServerConvert = false, nil // the copy already has AC3
		return e
	}
	var out []dlna.Entry

	for _, it := range c.local.list() {
		conv, idx, ch := needs(it.Kind, it.Audio)
		out = append(out, withCopy(dlna.Entry{
			Key: "l:" + it.File, File: it.File, Kind: it.Kind, Title: it.Title, Year: it.Year, Show: it.Show, Season: it.Season,
			Episode: it.Episode, Artist: it.Artist, Album: it.Album, Track: it.Track, Size: it.Size, Added: it.Added, Duration: it.Duration,
			Poster: it.Poster, Convert: conv, AudioIndex: idx, AudioChannels: ch,
		}))
	}
	for _, o := range c.offline.ready() {
		it := o.Item
		conv, idx, ch := needs(it.Kind, it.Audio)
		out = append(out, withCopy(dlna.Entry{
			Key: "o:" + it.ID, File: o.File, Kind: it.Kind, Title: it.Title, Year: it.Year, Show: it.Show, Season: it.Season,
			Episode: it.Episode, EpisodeTitle: it.EpisodeTitle, Artist: it.Artist, Album: it.Album, Track: it.Track, Overview: it.Overview,
			Genres: it.Genres, Size: it.Size, Added: o.Added, Duration: it.Duration, Poster: o.Poster, Convert: conv, AudioIndex: idx, AudioChannels: ch,
		}))
	}
	lib, _ := c.onlineLib()
	if lib != nil && !st.OnlineOff && st.Token != "" {
		hidden := map[string]bool{}
		for _, h := range st.Hidden {
			hidden[h] = true
		}
		names := map[string]string{}
		for _, l := range lib.Libraries {
			names[l.ID] = l.Name
		}
		headers := c.authHeaders()
		atServer := st.ConvertAt != "here"
		for i := range lib.Items {
			it := &lib.Items[i]
			if hidden[it.Lib] || names[it.Lib] == "" {
				continue
			}
			conv, idx, ch := needs(it.Kind, it.Audio)
			e := dlna.Entry{
				Key: "s:" + it.ID, URL: c.streamURL(it), SrcExt: it.Ext, Section: names[it.Lib], Kind: it.Kind, Title: it.Title, Year: it.Year,
				Show: it.Show, Season: it.Season, Episode: it.Episode, EpisodeTitle: it.EpisodeTitle, Artist: it.Artist, Album: it.Album,
				Track: it.Track, Overview: it.Overview, Genres: it.Genres, Size: it.Size, Added: it.Added, Duration: it.Duration,
				Headers: headers, Convert: conv, AudioIndex: idx, AudioChannels: ch,
			}
			e.Poster, _ = c.artFor(it) // the DLNA server only sends the token to the server itself
			if conv && atServer {
				item := *it
				e.ServerConvert = func(start float64) string { return c.convertURL(&item, start, idx, ch) }
			}
			out = append(out, withCopy(e))
		}
	}
	return out
}
