package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/config"
	"github.com/Franselbaer/MineNewPeon/internal/miner"
	"github.com/Franselbaer/MineNewPeon/internal/stats"
	"github.com/Franselbaer/MineNewPeon/internal/sv2"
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

type fakeRT struct {
	applied             int
	proxyOut, proxyNote string
	proxy               ProxyInfo
}

func (r *fakeRT) Backend() miner.Backend     { return fakeBackend{} }
func (r *fakeRT) Apply() error               { r.applied++; return nil }
func (r *fakeRT) Restart()                   {}
func (r *fakeRT) MinerUptime() time.Duration { return time.Minute }
func (r *fakeRT) MinerOutput(n int) string   { return "pool 0 alive" }
func (r *fakeRT) ProxyOutput(n int) string   { return r.proxyOut }
func (r *fakeRT) Proxy() ProxyInfo           { p := r.proxy; p.Note = r.proxyNote; return p }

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
		t.Fatalf("without login: %d", c)
	}
	if c := do(h, "GET", "/api/status", "", "wrong", nil).Code; c != 401 {
		t.Fatalf("wrong password: %d", c)
	}
	if c := do(h, "GET", "/api/status", "", "geheimgeheim", nil).Code; c != 200 {
		t.Fatalf("right password: %d", c)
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
		t.Fatalf("invalid URL: %d", w.Code)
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
		t.Fatalf("secret in the response: %s", w.Body)
	}
}

func TestCSRFOrigin(t *testing.T) {
	_, _, h := setup(t)
	w := do(h, "POST", "/api/action/restart-miner", "", "geheimgeheim", map[string]string{"Origin": "http://evil.example"})
	if w.Code != 403 {
		t.Fatalf("foreign origin: %d", w.Code)
	}
}

func TestPowerActionsOffByDefault(t *testing.T) {
	_, _, h := setup(t)
	if c := do(h, "POST", "/api/action/reboot", "", "geheimgeheim", nil).Code; c != 403 {
		t.Fatalf("reboot without enabling: %d", c)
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
	if !checkPassword(h, "abc12345") || checkPassword(h, "abc12346") || checkPassword("junk", "x") {
		t.Fatal("password check wrong")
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
			t.Errorf("%s %s: %d, expected %d", c.method, c.path, got, c.want)
		}
	}
}

func TestBackupExportAndRestore(t *testing.T) {
	s, rt, h := setup(t)
	_ = s.Cfg.Update(func(c *config.Config) {
		c.Pools = []config.Pool{{URL: "stratum+tcp://pool.example:3333", User: "u", Pass: "secret", Enabled: true}}
		c.Timezone = "Europe/Berlin"
	})
	if c := do(h, "GET", "/api/backup", "", "", nil).Code; c != 401 {
		t.Fatalf("export without login: %d", c)
	}
	w := do(h, "GET", "/api/backup", "", "geheimgeheim", nil)
	if w.Code != 200 {
		t.Fatalf("export: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Header().Get("Content-Disposition"), "minenewpeon-backup-") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("headers: %v", w.Header())
	}
	if !strings.Contains(w.Body.String(), `"pass": "secret"`) || !strings.Contains(w.Body.String(), "pbkdf2-sha256") {
		t.Fatal("the backup must carry pool password and password hash")
	}
	file := w.Body.String()

	// Restore into a fresh system: other pools, the old password hash comes along
	_ = s.Cfg.Update(func(c *config.Config) { c.Pools = nil; c.Timezone = "UTC" })
	w = do(h, "POST", "/api/backup", file, "geheimgeheim", nil)
	if w.Code != 200 || rt.applied != 1 {
		t.Fatalf("restore: %d %s applied=%d", w.Code, w.Body, rt.applied)
	}
	got := s.Cfg.Get()
	if len(got.Pools) != 1 || got.Pools[0].Pass != "secret" || got.Timezone != "Europe/Berlin" {
		t.Fatalf("not restored: %+v", got)
	}
	// Miner arguments from an upload are ignored
	_ = s.Cfg.Update(func(c *config.Config) { c.Miner.Args = []string{"-S", "noauto"} })
	evil := `{"format":"minenewpeon-backup","version":1,"settings":{"miner_args":["--api-listen"]}}`
	if w := do(h, "POST", "/api/backup", evil, "geheimgeheim", nil); w.Code != 200 {
		t.Fatalf("restore with miner arguments: %d", w.Code)
	}
	if a := s.Cfg.Get().Miner.Args; len(a) != 2 || a[0] != "-S" {
		t.Fatalf("miner arguments must not come from an upload: %v", a)
	}
	if w := do(h, "POST", "/api/backup", `{"format":"other"}`, "geheimgeheim", nil); w.Code != 400 {
		t.Fatalf("foreign file: %d", w.Code)
	}
	if w := do(h, "POST", "/api/backup", file, "geheimgeheim", map[string]string{"Origin": "http://evil.example"}); w.Code != 403 {
		t.Fatalf("foreign origin: %d", w.Code)
	}
}

func TestBackupRestoreAllowedWithDefaultPassword(t *testing.T) {
	s, _, h := setup(t)
	_ = s.Cfg.Update(func(c *config.Config) { c.PasswordDefault = true })
	if c := do(h, "GET", "/api/backup", "", "geheimgeheim", nil).Code; c != 403 {
		t.Fatalf("export must stay closed with the default password: %d", c)
	}
	file := `{"format":"minenewpeon-backup","version":1,"settings":{"timezone":"Europe/Berlin"}}`
	if c := do(h, "POST", "/api/backup", file, "geheimgeheim", nil).Code; c != 200 {
		t.Fatalf("restore must work on a fresh system: %d", c)
	}
}

const testKey = "9auqWEzQDVyd2oe1JVGFLMLHZtCo2FFqZwtKA5gd9xbuEu7PH72"

func TestSetPoolsStratumV2(t *testing.T) {
	s, rt, h := setup(t)
	ok := `[{"url":"stratum2+tcp://v2.example:3336/` + testKey + `","user":"u.w","pass":"","enabled":true}]`
	if w := do(h, "POST", "/api/pools", ok, "geheimgeheim", nil); w.Code != 200 {
		t.Fatalf("V2 pool with key: %d %s", w.Code, w.Body)
	}
	if rt.applied != 1 || s.Cfg.Get().Pools[0].URL != "stratum2+tcp://v2.example:3336/"+testKey {
		t.Fatalf("applied=%d pools=%+v", rt.applied, s.Cfg.Get().Pools)
	}
	noKey := `[{"url":"stratum2+tcp://v2.example:3336","user":"u","enabled":true}]`
	w := do(h, "POST", "/api/pools", noKey, "geheimgeheim", nil)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "<key of the pool>") {
		t.Fatalf("V2 pool without key: %d %s", w.Code, w.Body)
	}
}

func TestProxyNoteAndOutput(t *testing.T) {
	s, rt, h := setup(t)
	rt.proxyNote = "Stratum V2 pools are active, but this system has no Stratum V2 proxy: they are not used"
	rt.proxyOut = "tproxy connected"
	var st Status
	if err := json.Unmarshal(do(h, "GET", "/api/status", "", "geheimgeheim", nil).Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range st.Alerts {
		found = found || strings.Contains(a, "no Stratum V2 proxy")
	}
	if !found {
		t.Fatalf("alerts %v", st.Alerts)
	}
	has := func(title string) bool {
		for _, sec := range s.diagSections(false) {
			if strings.HasPrefix(sec.Title, title) {
				return true
			}
		}
		return false
	}
	if !has("Stratum V2 proxy output") {
		t.Fatal("no proxy section in the diagnostics")
	}
	rt.proxyOut = ""
	if has("Stratum V2 proxy output") {
		t.Fatal("proxy section without output")
	}
}

func TestProxyInfoEndpointAndAPI(t *testing.T) {
	s, rt, h := setup(t)
	// no V2 pool: configured is false and the API has no proxy block in the status
	var pi ProxyInfo
	if err := json.Unmarshal(do(h, "GET", "/api/proxy", "", "geheimgeheim", nil).Body.Bytes(), &pi); err != nil || pi.Configured {
		t.Fatalf("%+v %v", pi, err)
	}
	set := sv2.Plan{}.Settings(5600)
	rt.proxy = ProxyInfo{Configured: true, Available: true, Running: true, UptimeSecs: 42,
		Upstreams: []ProxyUpstream{{Host: "v2.example", Port: 3336, Priority: 1}}, Settings: &set}
	if err := json.Unmarshal(do(h, "GET", "/api/proxy", "", "geheimgeheim", nil).Body.Bytes(), &pi); err != nil || !pi.Running || len(pi.Upstreams) != 1 || pi.Settings == nil {
		t.Fatalf("%+v %v", pi, err)
	}
	// the API needs a token and the switch; reuse the helpers of the API tests
	_, rt2, h2, token := apiSetup(t)
	rt2.proxy = rt.proxy
	var out struct {
		APIVersion int       `json:"api_version"`
		Proxy      ProxyInfo `json:"proxy"`
	}
	w := apiGet(h2, "/api/v1/proxy", token, nil)
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || !out.Proxy.Running || out.Proxy.Upstreams[0].Host != "v2.example" || out.Proxy.Settings.SharesPerMinute != 6 {
		t.Fatalf("/api/v1/proxy: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "authority") || strings.Contains(w.Body.String(), "user") {
		t.Errorf("keys or user names in the proxy answer: %s", w.Body)
	}
	var st apiStatus
	if json.Unmarshal(apiGet(h2, "/api/v1/status", token, nil).Body.Bytes(), &st) != nil || st.Proxy == nil || !st.Proxy.Configured {
		t.Fatalf("status without proxy block: %+v", st)
	}
	m := apiGet(h2, "/metrics", token, nil).Body.String()
	for _, want := range []string{"minenewpeon_sv2_proxy_up 1", "minenewpeon_sv2_proxy_upstreams 1", "minenewpeon_sv2_proxy_shares_per_minute 6"} {
		if !strings.Contains(m, want) {
			t.Errorf("metrics lack %q", want)
		}
	}
	if c := apiGet(h2, "/api/v1/proxy", "", nil).Code; c != 401 {
		t.Errorf("without token: %d", c)
	}
	_ = s
}

func TestProxyStatusAlertNote(t *testing.T) {
	_, rt, h, token := apiSetup(t)
	rt.proxy = ProxyInfo{Configured: true, Upstreams: []ProxyUpstream{}}
	rt.proxyNote = "Stratum V2 pools are active, but this system has no Stratum V2 proxy: they are not used"
	var st apiStatus
	if json.Unmarshal(apiGet(h, "/api/v1/status", token, nil).Body.Bytes(), &st) != nil || st.Proxy == nil || len(st.Alerts) == 0 {
		t.Fatalf("%+v", st)
	}
}
