package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/config"
	"github.com/Franselbaer/MineNewPeon/internal/miner"
	"github.com/Franselbaer/MineNewPeon/internal/stats"
)

type fakeBackend struct{}

func (fakeBackend) Name() string                                    { return "fake" }
func (fakeBackend) Prepare(config.Config) ([]string, error)         { return nil, nil }
func (fakeBackend) Version(context.Context) (string, error)         { return "fake 1.0", nil }
func (fakeBackend) Summary(context.Context) (miner.Summary, error)  { return miner.Summary{MHS: 5}, nil }
func (fakeBackend) Devices(context.Context) ([]miner.Device, error) { return nil, nil }
func (fakeBackend) Pools(context.Context) ([]miner.PoolStatus, error) {
	return []miner.PoolStatus{{URL: "x", Status: "Alive"}}, nil
}

type fakeRT struct{ applied int }

func (r *fakeRT) Backend() miner.Backend     { return fakeBackend{} }
func (r *fakeRT) Apply() error               { r.applied++; return nil }
func (r *fakeRT) Restart()                   {}
func (r *fakeRT) MinerUptime() time.Duration { return time.Minute }
func (r *fakeRT) MinerOutput(n int) string   { return "pool 0 alive" }

func setup(t *testing.T) (*Server, *fakeRT, http.Handler) {
	st, err := config.Load(filepath.Join(t.TempDir(), "c.json"))
	if err != nil {
		t.Fatal(err)
	}
	h, _ := HashPassword("geheimgeheim")
	_ = st.Update(func(c *config.Config) { c.PasswordHash = h })
	rt := &fakeRT{}
	s := &Server{Cfg: st, RT: rt, Stats: stats.New(), Version: "test"}
	return s, rt, s.Handler()
}

func do(h http.Handler, method, path, body, pw string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if pw != "" {
		r.SetBasicAuth("admin", pw)
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAuthRequired(t *testing.T) {
	_, _, h := setup(t)
	if c := do(h, "GET", "/api/status", "", "", nil).Code; c != 401 {
		t.Fatalf("ohne Login: %d", c)
	}
	if c := do(h, "GET", "/api/status", "", "falsch", nil).Code; c != 401 {
		t.Fatalf("falsches Passwort: %d", c)
	}
	if c := do(h, "GET", "/api/status", "", "geheimgeheim", nil).Code; c != 200 {
		t.Fatalf("richtiges Passwort: %d", c)
	}
}

func TestSetPools(t *testing.T) {
	s, rt, h := setup(t)
	body := `[{"url":"stratum+tcp://pool.example:3333","user":"u","pass":"x","enabled":true},{"url":"","user":"","pass":""}]`
	if w := do(h, "POST", "/api/pools", body, "geheimgeheim", nil); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if rt.applied != 1 || len(s.Cfg.Get().Pools) != 2 {
		t.Fatalf("applied=%d pools=%d", rt.applied, len(s.Cfg.Get().Pools))
	}
	bad := `[{"url":"ftp://x","user":"u","enabled":true}]`
	if w := do(h, "POST", "/api/pools", bad, "geheimgeheim", nil); w.Code != 400 {
		t.Fatalf("ungültige URL: %d", w.Code)
	}
}

func TestSetPoolsKeepsPasswordWhenReordered(t *testing.T) {
	s, _, h := setup(t)
	_ = s.Cfg.Update(func(c *config.Config) {
		c.Pools = []config.Pool{
			{URL: "stratum+tcp://a.example:1", User: "ua", Pass: "pa", Enabled: true},
			{URL: "stratum+tcp://b.example:1", User: "ub", Pass: "pb", Enabled: true},
		}
	})
	// swapped order, second one switched off, password fields empty
	body := `[{"url":"stratum+tcp://b.example:1","user":"ub","pass":"","enabled":true},{"url":"stratum+tcp://a.example:1","user":"ua","pass":"","enabled":false}]`
	if w := do(h, "POST", "/api/pools", body, "geheimgeheim", nil); w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	got := s.Cfg.Get().Pools
	if len(got) != 2 || got[0].Pass != "pb" || got[1].Pass != "pa" || got[0].Enabled != true || got[1].Enabled != false {
		t.Fatalf("pools after reorder: %+v", got)
	}
}

func TestConfigHidesSecrets(t *testing.T) {
	s, _, h := setup(t)
	_ = s.Cfg.Update(func(c *config.Config) { c.Pools = []config.Pool{{URL: "stratum+tcp://a:1", Pass: "topsecret"}} })
	w := do(h, "GET", "/api/config", "", "geheimgeheim", nil)
	if strings.Contains(w.Body.String(), "topsecret") || strings.Contains(w.Body.String(), "pbkdf2") {
		t.Fatalf("Geheimnis in Antwort: %s", w.Body)
	}
}

func TestCSRFOrigin(t *testing.T) {
	_, _, h := setup(t)
	w := do(h, "POST", "/api/action/restart-miner", "", "geheimgeheim", map[string]string{"Origin": "http://evil.example"})
	if w.Code != 403 {
		t.Fatalf("fremder Origin: %d", w.Code)
	}
}

func TestPowerActionsOffByDefault(t *testing.T) {
	_, _, h := setup(t)
	if c := do(h, "POST", "/api/action/reboot", "", "geheimgeheim", nil).Code; c != 403 {
		t.Fatalf("reboot ohne Freigabe: %d", c)
	}
}

func TestGraph(t *testing.T) {
	_, _, h := setup(t)
	w := do(h, "GET", "/graph/day.svg", "", "geheimgeheim", nil)
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "<svg") {
		t.Fatalf("%d", w.Code)
	}
	if c := do(h, "GET", "/graph/evil.svg", "", "geheimgeheim", nil).Code; c != 404 {
		t.Fatalf("%d", c)
	}
}

func TestPasswordHash(t *testing.T) {
	h, _ := HashPassword("abc12345")
	if !checkPassword(h, "abc12345") || checkPassword(h, "abc12346") || checkPassword("müll", "x") {
		t.Fatal("Passwortprüfung falsch")
	}
}

func TestDefaultGate(t *testing.T) {
	cases := []struct {
		method, path string
		want         int
	}{
		{"POST", "/api/password", gateAllow},
		{"GET", "/api/config", gateAllow},
		{"GET", "/settings.html", gateAllow},
		{"GET", "/style.css", gateAllow},
		{"GET", "/app.js", gateAllow},
		{"GET", "/", gateRedirect},
		{"GET", "/index.html", gateRedirect},
		{"GET", "/pools.html", gateRedirect},
		{"GET", "/api/status", gateDeny},
		{"POST", "/api/action/reboot", gateDeny},
		{"POST", "/api/config", gateDeny},
		{"GET", "/graph/hour.svg", gateDeny},
		{"GET", "/api/password", gateDeny},
	}
	for _, c := range cases {
		r := httptest.NewRequest(c.method, c.path, nil)
		if got := defaultGate(r); got != c.want {
			t.Errorf("%s %s: %d, erwartet %d", c.method, c.path, got, c.want)
		}
	}
}
