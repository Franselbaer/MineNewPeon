package web

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestRedirect(t *testing.T) {
	cases := []struct{ addr, host, path, want string }{
		{":443", "pi.local", "/", "https://pi.local/"},
		{":443", "pi.local:80", "/pools.html?a=1", "https://pi.local/pools.html?a=1"},
		{"0.0.0.0:8443", "192.168.1.5:8080", "/", "https://192.168.1.5:8443/"},
		{":8443", "[fe80::1]:80", "/", "https://[fe80::1]:8443/"},
		{":443", "[fe80::1]", "/", "https://[fe80::1]/"},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, c.path, nil)
		r.Host = c.host
		w := httptest.NewRecorder()
		RedirectHandler(c.addr).ServeHTTP(w, r)
		if w.Code != http.StatusPermanentRedirect {
			t.Fatalf("%v: Status %d", c, w.Code)
		}
		if got := w.Header().Get("Location"); got != c.want {
			t.Fatalf("%v: Location %q", c, got)
		}
	}
}

func TestCAPEM(t *testing.T) {
	s, _, h := setup(t)
	if w := do(h, "GET", "/ca.pem", "", "", nil); w.Code != http.StatusNotFound {
		t.Fatalf("ohne CAFile: %d", w.Code)
	}
	f := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(f, []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.CAFile = f
	w := do(h, "GET", "/ca.pem", "", "", nil)
	if w.Code != http.StatusOK || w.Body.Len() == 0 {
		t.Fatalf("ohne Anmeldung: %d", w.Code)
	}
	if w := do(h, "GET", "/api/status", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("andere Pfade bleiben geschützt: %d", w.Code)
	}
	if err := os.WriteFile(f, []byte("-----BEGIN EC PRIVATE KEY-----\nAAAA\n-----END EC PRIVATE KEY-----\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := do(h, "GET", "/ca.pem", "", "", nil); w.Code != http.StatusInternalServerError {
		t.Fatalf("Schlüssel darf nie ausgeliefert werden: %d", w.Code)
	}
}
