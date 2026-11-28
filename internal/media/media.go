// Package media: what both halves of delos-dlna need to know about media files —
// their kind and MIME type, what ffprobe says about them, where ffmpeg is, and how
// to turn audio a TV can't play (DTS, TrueHD…) into AC3 while copying the video.
package media

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var mimes = map[string]string{
	"mkv": "video/x-matroska", "mp4": "video/mp4", "m4v": "video/mp4", "mov": "video/quicktime", "avi": "video/x-msvideo",
	"webm": "video/webm", "ts": "video/mp2t", "m2ts": "video/mp2t", "mts": "video/mp2t", "mpg": "video/mpeg", "mpeg": "video/mpeg",
	"wmv": "video/x-ms-wmv", "flv": "video/x-flv", "3gp": "video/3gpp",
	"mp3": "audio/mpeg", "flac": "audio/flac", "m4a": "audio/mp4", "aac": "audio/aac", "ogg": "audio/ogg", "opus": "audio/ogg",
	"wav": "audio/wav", "wma": "audio/x-ms-wma", "alac": "audio/mp4", "aiff": "audio/aiff", "aif": "audio/aiff",
	"jpg": "image/jpeg", "jpeg": "image/jpeg", "png": "image/png", "webp": "image/webp", "srt": "text/srt",
}

// Ext: "Movie.MKV" → "mkv".
func Ext(p string) string { return strings.ToLower(strings.TrimPrefix(filepath.Ext(p), ".")) }

// Mime of a file by its extension.
func Mime(p string) string {
	if m, ok := mimes[Ext(p)]; ok {
		return m
	}
	return "application/octet-stream"
}

// AllMimes: every type we may send (for ConnectionManager's protocol list).
func AllMimes() []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range mimes {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// IsVideo / IsAudio by extension.
func IsVideo(p string) bool { return strings.HasPrefix(Mime(p), "video/") }
func IsAudio(p string) bool { return strings.HasPrefix(Mime(p), "audio/") }

// ---------------------------------------------------------------- ffprobe

type Stream struct {
	Index    int    `json:"index"` // among streams of its type (0:a:N)
	Codec    string `json:"codec"`
	Channels int    `json:"channels,omitempty"`
	Lang     string `json:"lang,omitempty"`
	Title    string `json:"title,omitempty"`
	Default  bool   `json:"default,omitempty"`
}

type Info struct {
	Duration float64           `json:"duration,omitempty"`
	Video    string            `json:"video,omitempty"` // codec of the first real video stream
	Width    int               `json:"width,omitempty"`
	Height   int               `json:"height,omitempty"`
	Audio    []Stream          `json:"audio,omitempty"`
	Subs     []Stream          `json:"subs,omitempty"`
	Tags     map[string]string `json:"tags,omitempty"`  // lower-case keys (title, artist, album, track…)
	Cover    bool              `json:"cover,omitempty"` // has an embedded picture
}

type probeOut struct {
	Format struct {
		Duration string            `json:"duration"`
		Tags     map[string]string `json:"tags"`
	} `json:"format"`
	Streams []struct {
		CodecType   string            `json:"codec_type"`
		CodecName   string            `json:"codec_name"`
		Width       int               `json:"width"`
		Height      int               `json:"height"`
		Channels    int               `json:"channels"`
		Tags        map[string]string `json:"tags"`
		Disposition map[string]int    `json:"disposition"`
	} `json:"streams"`
}

// Probe runs ffprobe on a file or URL (headers: extra HTTP headers for a URL).
func Probe(ctx context.Context, ffprobe, input string, headers map[string]string) (*Info, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	args := []string{"-v", "error", "-print_format", "json", "-show_format", "-show_streams"}
	if len(headers) > 0 {
		args = append(args, "-headers", headerArg(headers))
	}
	args = append(args, input)
	out, err := exec.CommandContext(ctx, ffprobe, args...).Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			return nil, fmt.Errorf("ffprobe: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, err
	}
	var p probeOut
	if err := json.Unmarshal(out, &p); err != nil {
		return nil, err
	}
	in := &Info{Tags: map[string]string{}}
	in.Duration, _ = strconv.ParseFloat(p.Format.Duration, 64)
	for k, v := range p.Format.Tags {
		in.Tags[strings.ToLower(k)] = v
	}
	na, ns := 0, 0
	for _, s := range p.Streams {
		lang, title := "", ""
		for k, v := range s.Tags {
			switch strings.ToLower(k) {
			case "language":
				lang = v
			case "title":
				title = v
			}
		}
		switch s.CodecType {
		case "video":
			if s.Disposition["attached_pic"] == 1 {
				in.Cover = true
				continue
			}
			if in.Video == "" {
				in.Video, in.Width, in.Height = s.CodecName, s.Width, s.Height
			}
		case "audio":
			in.Audio = append(in.Audio, Stream{Index: na, Codec: strings.ToLower(s.CodecName), Channels: s.Channels, Lang: lang, Title: title, Default: s.Disposition["default"] == 1})
			na++
		case "subtitle":
			in.Subs = append(in.Subs, Stream{Index: ns, Codec: s.CodecName, Lang: lang, Title: title, Default: s.Disposition["default"] == 1})
			ns++
		}
	}
	return in, nil
}

// MainAudio: the track a TV plays — the default one, else the first.
func (in *Info) MainAudio() (Stream, bool) {
	if in == nil || len(in.Audio) == 0 {
		return Stream{}, false
	}
	for _, a := range in.Audio {
		if a.Default {
			return a, true
		}
	}
	return in.Audio[0], true
}

// ---------------------------------------------------------------- conversion

// DefaultBadAudio: codecs most TVs can't decode over DLNA.
var DefaultBadAudio = []string{"dts", "truehd"}

// NeedsConvert: is codec one of bad (DTS also comes as "dca", TrueHD as "mlp")?
func NeedsConvert(codec string, bad []string) bool {
	c := strings.ToLower(codec)
	for _, b := range bad {
		b = strings.ToLower(strings.TrimSpace(b))
		if c == b || (b == "dts" && c == "dca") || (b == "truehd" && c == "mlp") {
			return true
		}
	}
	return false
}

// ConvertArgs: keep the video (and Matroska subtitles), audio track idx → AC3.
func ConvertArgs(idx, channels int, subs bool) []string {
	ch := channels
	if ch < 1 {
		ch = 2
	}
	if ch > 6 {
		ch = 6
	}
	br := "224k"
	if ch > 2 {
		br = "640k"
	}
	a := []string{"-map", "0:V:0", "-map", fmt.Sprintf("0:a:%d?", idx)}
	if subs {
		a = append(a, "-map", "0:s?", "-c:s", "copy")
	} else {
		a = append(a, "-sn")
	}
	return append(a, "-c:v", "copy", "-c:a", "ac3", "-ac", strconv.Itoa(ch), "-b:a", br,
		"-dn", "-avoid_negative_ts", "make_zero", "-max_muxing_queue_size", "4096")
}

// LiveArgs: the full ffmpeg command line for a converted live stream to stdout.
// input may be a file or an http URL (headers are sent with it); start in seconds.
func LiveArgs(input string, headers map[string]string, start float64, idx, channels int, mkvSubs bool) []string {
	a := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	if strings.HasPrefix(input, "http") {
		a = append(a, "-reconnect", "1", "-reconnect_on_network_error", "1")
		if len(headers) > 0 {
			a = append(a, "-headers", headerArg(headers))
		}
	}
	if start > 0 {
		a = append(a, "-ss", strconv.FormatFloat(start, 'f', 3, 64))
	}
	a = append(a, "-i", input)
	a = append(a, ConvertArgs(idx, channels, mkvSubs)...)
	return append(a, "-map_chapters", "-1", "-f", "matroska", "-live", "1", "pipe:1")
}

func headerArg(h map[string]string) string {
	var b strings.Builder
	for k, v := range h {
		b.WriteString(k + ": " + v + "\r\n")
	}
	return b.String()
}
