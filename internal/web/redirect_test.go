package web

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func doTLS(h http.Handler, method, path string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.TLS = &tls.ConnectionState{}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestCAPEM(t *testing.T) {
	s, _, h := setup(t)
	if w := doTLS(h, "GET", "/ca.pem"); w.Code != http.StatusNotFound {
		t.Fatalf("ohne CAFile: %d", w.Code)
	}
	f := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(f, []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.CAFile = f
	if w := doTLS(h, "GET", "/ca.pem"); w.Code != http.StatusOK || w.Body.Len() == 0 {
		t.Fatalf("über TLS ohne Anmeldung: %d", w.Code)
	}
	if w := do(h, "GET", "/ca.pem", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("über HTTP ohne Anmeldung muss geschützt sein: %d", w.Code)
	}
	if w := do(h, "GET", "/ca.pem", "", "geheimgeheim", nil); w.Code != http.StatusNotFound {
		t.Fatalf("über HTTP darf keine Datei kommen: %d", w.Code)
	}
	if w := do(h, "GET", "/api/status", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("andere Pfade bleiben geschützt: %d", w.Code)
	}
	if err := os.WriteFile(f, []byte("-----BEGIN EC PRIVATE KEY-----\nAAAA\n-----END EC PRIVATE KEY-----\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := doTLS(h, "GET", "/ca.pem"); w.Code != http.StatusInternalServerError {
		t.Fatalf("Schlüssel darf nie ausgeliefert werden: %d", w.Code)
	}
}

type fakeTLS struct{ regenerated int }

func (f *fakeTLS) Dropped() int        { return 2 }
func (f *fakeTLS) RegenerateCA() error { f.regenerated++; return nil }
func (f *fakeTLS) Info() (string, time.Time, time.Time) {
	return "AA:BB", time.Date(2031, 1, 2, 0, 0, 0, 0, time.UTC), time.Date(2027, 3, 4, 0, 0, 0, 0, time.UTC)
}

func TestTLSAPI(t *testing.T) {
	s, _, h := setup(t)
	if w := do(h, "GET", "/api/tls", "", "geheimgeheim", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatalf("ohne TLS: %d %s", w.Code, w.Body.String())
	}
	if w := do(h, "POST", "/api/tls/regenerate-ca", "", "geheimgeheim", nil); w.Code != http.StatusConflict {
		t.Fatalf("ohne TLS: %d", w.Code)
	}
	f := &fakeTLS{}
	s.TLS = f
	if w := do(h, "GET", "/api/tls", "", "geheimgeheim", nil); !strings.Contains(w.Body.String(), `"dropped":2`) {
		t.Fatalf("Status: %s", w.Body.String())
	}
	if w := do(h, "GET", "/api/tls/info", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("Info ohne Anmeldung: %d", w.Code)
	}
	if w := do(h, "GET", "/api/tls/info", "", "geheimgeheim", nil); !strings.Contains(w.Body.String(), `"fingerprint":"AA:BB"`) || !strings.Contains(w.Body.String(), "2031-01-02") {
		t.Fatalf("Info: %s", w.Body.String())
	}
	if w := do(h, "POST", "/api/tls/regenerate-ca", "", "", nil); w.Code != http.StatusUnauthorized || f.regenerated != 0 {
		t.Fatalf("ohne Anmeldung: %d", w.Code)
	}
	if w := do(h, "POST", "/api/tls/regenerate-ca", "", "geheimgeheim", nil); w.Code != http.StatusOK || f.regenerated != 1 {
		t.Fatalf("mit Anmeldung: %d", w.Code)
	}
}
