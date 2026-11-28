package client

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeServer(t *testing.T) {
	for in, want := range map[string]string{
		"seedbox:8220":                "http://seedbox:8220",
		"https://box.example.com/dd/": "https://box.example.com/dd",
		" http://1.2.3.4:8220 ":       "http://1.2.3.4:8220",
	} {
		if got, err := normalizeServer(in); err != nil || got != want {
			t.Errorf("%q → %q %v, want %q", in, got, err, want)
		}
	}
	if _, err := normalizeServer("ftp://x"); err == nil {
		t.Error("ftp accepted")
	}
}

func TestGuard(t *testing.T) {
	h := guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	try := func(method, remote, host, xd string) int {
		r := httptest.NewRequest(method, "/api/x", nil)
		r.RemoteAddr, r.Host = remote, host
		if xd != "" {
			r.Header.Set("X-Delos", xd)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if c := try("GET", "127.0.0.1:5000", "localhost:8210", ""); c != 204 {
		t.Errorf("local GET: %d", c)
	}
	if c := try("POST", "127.0.0.1:5000", "localhost:8210", ""); c != 403 {
		t.Errorf("POST without X-Delos: %d", c)
	}
	if c := try("POST", "127.0.0.1:5000", "localhost:8210", "1"); c != 204 {
		t.Errorf("POST with X-Delos: %d", c)
	}
	if c := try("GET", "127.0.0.1:5000", "evil.example:8210", ""); c != 403 {
		t.Errorf("rebinding host: %d", c)
	}
	if c := try("GET", "192.168.1.9:5000", "192.168.1.2:8210", ""); c != 403 {
		t.Errorf("other device without a password: %d", c)
	}
}
