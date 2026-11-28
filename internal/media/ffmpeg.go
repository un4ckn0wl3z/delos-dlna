package media

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// FFmpeg finds ffmpeg + ffprobe: the copy downloaded into dir, else the ones on PATH,
// and can download a static build for this computer.
type FFmpeg struct {
	Dir string // where a downloaded copy lives

	mu              sync.Mutex
	ffmpeg, ffprobe string
	Progress        float64 // 0..1 while downloading, -1 when idle
	Err             string
}

func exe(n string) string {
	if runtime.GOOS == "windows" {
		return n + ".exe"
	}
	return n
}

func NewFFmpeg(dir string) *FFmpeg {
	f := &FFmpeg{Dir: dir, Progress: -1}
	f.Find()
	return f
}

// State: download progress (0..1, -1 = not downloading) and the last error.
func (f *FFmpeg) State() (float64, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Progress, f.Err
}

// Paths: ffmpeg and ffprobe ("" when missing).
func (f *FFmpeg) Paths() (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ffmpeg, f.ffprobe
}

func (f *FFmpeg) Find() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if env := os.Getenv("DELOS_FFMPEG"); env != "" { // explicit
		f.ffmpeg = env
		f.ffprobe = filepath.Join(filepath.Dir(env), exe("ffprobe"))
		return
	}
	a, b := filepath.Join(f.Dir, exe("ffmpeg")), filepath.Join(f.Dir, exe("ffprobe"))
	if fileExists(a) && fileExists(b) {
		f.ffmpeg, f.ffprobe = a, b
		return
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		if q, err := exec.LookPath("ffprobe"); err == nil {
			f.ffmpeg, f.ffprobe = p, q
			return
		}
	}
	f.ffmpeg, f.ffprobe = "", ""
}

// Version: the first line of `ffmpeg -version` ("" when missing).
func (f *FFmpeg) Version() string {
	p, _ := f.Paths()
	if p == "" {
		return ""
	}
	out, err := exec.Command(p, "-version").Output()
	if err != nil {
		return ""
	}
	l := strings.SplitN(string(out), "\n", 2)[0]
	return strings.TrimPrefix(strings.TrimSpace(l), "ffmpeg version ")
}

// DownloadURLs: static builds for this OS / CPU.
func DownloadURLs() []string {
	const btbn = "https://github.com/BtbN/FFmpeg-Builds/releases/download/latest"
	arm := runtime.GOARCH == "arm64"
	switch runtime.GOOS {
	case "windows":
		if arm {
			return []string{btbn + "/ffmpeg-master-latest-winarm64-gpl.zip"}
		}
		return []string{btbn + "/ffmpeg-master-latest-win64-gpl.zip"}
	case "linux":
		if arm {
			return []string{btbn + "/ffmpeg-master-latest-linuxarm64-gpl.tar.xz"}
		}
		return []string{btbn + "/ffmpeg-master-latest-linux64-gpl.tar.xz"}
	case "darwin":
		a := "amd64"
		if arm {
			a = "arm64"
		}
		mr := "https://ffmpeg.martin-riedl.de/redirect/latest/macos/" + a + "/release/"
		return []string{mr + "ffmpeg.zip", mr + "ffprobe.zip"}
	}
	return nil
}

// Download fetches and unpacks ffmpeg + ffprobe into Dir (80–160 MB).
func (f *FFmpeg) Download() error {
	f.mu.Lock()
	if f.Progress >= 0 {
		f.mu.Unlock()
		return errors.New("already downloading")
	}
	f.Progress, f.Err = 0, ""
	f.mu.Unlock()
	err := f.download()
	f.mu.Lock()
	f.Progress = -1
	if err != nil {
		f.Err = err.Error()
	}
	f.mu.Unlock()
	if err == nil {
		f.Find()
	}
	return err
}

func (f *FFmpeg) setProgress(p float64) {
	f.mu.Lock()
	f.Progress = p
	f.mu.Unlock()
}

func (f *FFmpeg) download() error {
	urls := DownloadURLs()
	if len(urls) == 0 {
		return fmt.Errorf("no ready-made ffmpeg for %s/%s — install it and put it on PATH", runtime.GOOS, runtime.GOARCH)
	}
	tmp := filepath.Join(f.Dir, "tmp")
	os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for i, u := range urls {
		name := filepath.Join(tmp, fmt.Sprintf("dl%d%s", i, map[bool]string{true: ".tar.xz", false: ".zip"}[strings.HasSuffix(u, ".tar.xz")]))
		if err := fetch(u, name, func(got, total int64) {
			if total > 0 {
				f.setProgress((float64(i) + float64(got)/float64(total)) / float64(len(urls)) * 0.95)
			}
		}); err != nil {
			return err
		}
		if strings.HasSuffix(name, ".zip") {
			if err := unzip(name, tmp); err != nil {
				return fmt.Errorf("unpacking: %w", err)
			}
		} else if out, err := exec.Command("tar", "-xf", name, "-C", tmp).CombinedOutput(); err != nil {
			return fmt.Errorf("unpacking: %v %s", err, out)
		}
	}
	find := func(n string) string {
		var hit string
		filepath.WalkDir(tmp, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.EqualFold(d.Name(), n) && hit == "" {
				hit = p
			}
			return nil
		})
		return hit
	}
	a, b := find(exe("ffmpeg")), find(exe("ffprobe"))
	if a == "" || b == "" {
		return errors.New("ffmpeg wasn't in the download")
	}
	for _, x := range [][2]string{{a, exe("ffmpeg")}, {b, exe("ffprobe")}} {
		dst := filepath.Join(f.Dir, x[1])
		if err := copyFile(x[0], dst, 0o755); err != nil {
			return err
		}
		if runtime.GOOS == "darwin" {
			exec.Command("/usr/bin/xattr", "-d", "com.apple.quarantine", dst).Run()
		}
	}
	if out, err := exec.Command(filepath.Join(f.Dir, exe("ffmpeg")), "-version").CombinedOutput(); err != nil {
		return fmt.Errorf("the downloaded ffmpeg doesn't run here: %v %s", err, out)
	}
	f.setProgress(1)
	return nil
}

func fetch(u, dst string, progress func(got, total int64)) error {
	resp, err := http.Get(u)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("download %s: %s", u, resp.Status)
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	var got int64
	buf := make([]byte, 256<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				return err
			}
			got += int64(n)
			progress(got, resp.ContentLength)
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

func unzip(src, dst string) error {
	z, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		p := filepath.Join(dst, f.Name)
		if !strings.HasPrefix(p, filepath.Clean(dst)+string(os.PathSeparator)) {
			continue // zip slip
		}
		if f.FileInfo().IsDir() {
			os.MkdirAll(p, 0o755)
			continue
		}
		os.MkdirAll(filepath.Dir(p), 0o755)
		r, err := f.Open()
		if err != nil {
			return err
		}
		w, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			r.Close()
			return err
		}
		_, err = io.Copy(w, r)
		r.Close()
		w.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	out.Close()
	return os.Rename(tmp, dst)
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
