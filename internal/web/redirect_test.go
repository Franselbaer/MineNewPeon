package web

import (
	"net/http"
	"net/http/httptest"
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

type fakeTLS struct{}

func (fakeTLS) CertPEM() []byte { return []byte("-----BEGIN CERTIFICATE-----\n") }

func (fakeTLS) Info() (string, time.Time, []string) {
	return "AA:BB", time.Date(2027, 3, 4, 0, 0, 0, 0, time.UTC), []string{"pi.local", "192.168.1.5"}
}

func TestTLSInfo(t *testing.T) {
	s, _, h := setup(t)
	if w := do(h, "GET", "/api/tls/info", "", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("without sign-in: %d", w.Code)
	}
	if w := do(h, "GET", "/api/tls/info", "", "geheimgeheim", nil); !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatalf("without TLS: %s", w.Body.String())
	}
	s.TLS = fakeTLS{}
	w := do(h, "GET", "/api/tls/info", "", "geheimgeheim", nil)
	for _, want := range []string{`"fingerprint":"AA:BB"`, "2027-03-04", `"pi.local"`, `"192.168.1.5"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("Info without %s: %s", want, w.Body.String())
		}
	}
}
