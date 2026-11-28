package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func archive(t *testing.T, name string, bin []byte) []byte {
	var buf bytes.Buffer
	dir := strings.TrimSuffix(strings.TrimSuffix(name, ".zip"), ".tar.gz") + "/"
	if strings.HasSuffix(name, ".zip") {
		z := zip.NewWriter(&buf)
		w, _ := z.Create(dir + "README.md")
		w.Write([]byte("readme"))
		w, _ = z.Create(dir + exeName())
		w.Write(bin)
		z.Close()
		return buf.Bytes()
	}
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		n string
		b []byte
	}{{dir + "README.md", []byte("readme")}, {dir + exeName(), bin}} {
		tw.WriteHeader(&tar.Header{Name: f.n, Mode: 0o755, Size: int64(len(f.b)), Typeflag: tar.TypeReg})
		tw.Write(f.b)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.2.0", "v0.1.0", true}, {"v0.1.10", "0.1.9", true}, {"0.1.0", "v0.1.0", false}, {"0.1.0", "0.2.0", false}} {
		if Newer(c.a, c.b) != c.want {
			t.Errorf("Newer(%s, %s) != %v", c.a, c.b, c.want)
		}
	}
}

func TestInstall(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho new\n")
	name := AssetName("0.9.0")
	arch := archive(t, name, newBin)
	sum := sha256.Sum256(arch)
	bad := false
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"tag_name": "v0.9.0", "html_url": "x", "assets": []map[string]string{
			{"name": name, "browser_download_url": srv.URL + "/a"}, {"name": "SHA256SUMS", "browser_download_url": srv.URL + "/sums"}}})
	})
	mux.HandleFunc("/a", func(w http.ResponseWriter, r *http.Request) {
		if bad {
			w.Write(append(arch[:len(arch):len(arch)], 0))
			return
		}
		w.Write(arch)
	})
	mux.HandleFunc("/sums", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(hex.EncodeToString(sum[:]) + "  " + name + "\nffff  other.zip\n"))
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv("DELOS_DLNA_UPDATE_URL", srv.URL+"/latest")

	exe := filepath.Join(t.TempDir(), exeName())
	os.WriteFile(exe, []byte("old"), 0o755)
	restarted := ""
	u := &Updater{Version: "v0.1.0", Exe: exe, Restart: func(p string) error { restarted = p; return nil }}
	if err := u.Check(); err != nil {
		t.Fatal(err)
	}
	if st := u.Status(); !st.Available || !st.Supported {
		t.Fatalf("status: %+v", st)
	}
	bad = true
	if err := u.Install(); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("a tampered archive must be refused: %v", err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old" {
		t.Fatal("the binary changed after a refused update")
	}
	bad = false
	if err := u.Install(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); !bytes.Equal(b, newBin) {
		t.Fatalf("binary not replaced: %q", b)
	}
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "old" {
		t.Fatal("the old binary wasn't kept")
	}
	if restarted != exe {
		t.Fatalf("restart %q", restarted)
	}
	if (&Updater{Version: "dev", Exe: exe}).Status().Supported {
		t.Fatal("dev builds must not update")
	}
}
