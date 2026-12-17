package web

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/config"
	"github.com/Franselbaer/MineNewPeon/internal/logs"
	"github.com/Franselbaer/MineNewPeon/internal/miner"
	"github.com/Franselbaer/MineNewPeon/internal/stats"
)

type countBackend struct {
	fakeBackend
	calls *atomic.Int32
}

func (b countBackend) Version(ctx context.Context) (string, error) {
	b.calls.Add(1)
	return b.fakeBackend.Version(ctx)
}

type countRT struct {
	fakeRT
	calls atomic.Int32
}

func (r *countRT) Backend() miner.Backend { return countBackend{calls: &r.calls} }

// apiSetup returns a server with the interface switched on and one token.
func apiSetup(t *testing.T) (*Server, *countRT, http.Handler, string) {
	t.Helper()
	st, err := config.Load(filepath.Join(t.TempDir(), "c.json"))
	if err != nil {
		t.Fatal(err)
	}
	h, _ := HashPassword("geheimgeheim")
	token := "mnp_testtoken1234567890"
	_ = st.Update(func(c *config.Config) {
		c.PasswordHash = h
		c.API.Enabled, c.API.MetricsEnabled = true, true
		c.API.Tokens = []config.APIToken{{ID: "t1", Name: "test", Scope: "read", Hash: hashToken(token), Hint: "7890"}}
	})
	rt := &countRT{}
	s := &Server{Cfg: st, RT: rt, Stats: stats.New(), Version: "test"}
	return s, rt, s.Handler(), token
}

func apiGet(h http.Handler, path, token string, hdr map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	r.TLS = &tls.ConnectionState{}
	r.RemoteAddr = "192.0.2.7:5555"
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAPIRequiresToken(t *testing.T) {
	_, _, h, token := apiSetup(t)
	for _, tc := range []struct {
		tok  string
		want int
	}{{"", 401}, {"wrong", 401}, {token + "x", 401}, {token, 200}} {
		w := apiGet(h, "/api/v1/status", tc.tok, nil)
		if w.Code != tc.want {
			t.Fatalf("token %q: %d, want %d", tc.tok, w.Code, tc.want)
		}
		if tc.want == 401 && strings.Contains(w.Body.String(), "test") {
			t.Fatalf("a refused request leaks information: %s", w.Body)
		}
	}
	// The browser password is no token.
	r := httptest.NewRequest("GET", "/api/v1/status", nil)
	r.TLS = &tls.ConnectionState{}
	r.SetBasicAuth("admin", "geheimgeheim")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("password instead of token: %d", w.Code)
	}
}

func TestAPIOffOverHTTPAndDefaultPassword(t *testing.T) {
	s, _, h, token := apiSetup(t)
	// Plain HTTP while HTTPS is on: not found, even with a valid token.
	r := httptest.NewRequest("GET", "/api/v1/status", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatalf("plain HTTP: %d", w.Code)
	}
	_ = s.Cfg.Update(func(c *config.Config) { c.API.Enabled = false })
	if c := apiGet(h, "/api/v1/status", token, nil).Code; c != 404 {
		t.Fatalf("interface off: %d", c)
	}
	_ = s.Cfg.Update(func(c *config.Config) { c.API.Enabled = true; c.PasswordDefault = true })
	if c := apiGet(h, "/api/v1/status", token, nil).Code; c != 404 {
		t.Fatalf("default password: %d", c)
	}
}

func TestAPIEndpointsAndCache(t *testing.T) {
	_, rt, h, token := apiSetup(t)
	w := apiGet(h, "/api/v1/status", token, nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	var st apiStatus
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.APIVersion != 1 || st.HashrateMHs != 5 || st.Miner.State != "no_pool" || st.Miner.Version != "fake 1.0" {
		t.Fatalf("status: %+v", st)
	}
	for _, p := range []string{"/api/v1/devices", "/api/v1/pools", "/api/v1/system", "/api/v1"} {
		if c := apiGet(h, p, token, nil).Code; c != 200 {
			t.Fatalf("%s: %d", p, c)
		}
	}
	if c := apiGet(h, "/api/v1/nothing", token, nil).Code; c != 404 {
		t.Fatalf("unknown path: %d", c)
	}
	if n := rt.calls.Load(); n != 1 {
		t.Fatalf("the miner was asked %d times for five answers, want 1", n)
	}
	var pools apiPools
	_ = json.Unmarshal(apiGet(h, "/api/v1/pools", token, nil).Body.Bytes(), &pools)
	if len(pools.Pools) != 1 || pools.Pools[0].URL != "x" {
		t.Fatalf("pools: %+v", pools)
	}
}

func TestAPIETagAndHeaders(t *testing.T) {
	_, _, h, token := apiSetup(t)
	w := apiGet(h, "/api/v1/system", token, nil)
	tag := w.Header().Get("ETag")
	if tag == "" || !strings.HasPrefix(w.Header().Get("Cache-Control"), "private, max-age=") || w.Header().Get("Age") == "" {
		t.Fatalf("headers: %v", w.Header())
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("nosniff missing")
	}
	w2 := apiGet(h, "/api/v1/system", token, map[string]string{"If-None-Match": tag})
	if w2.Code != 304 || w2.Body.Len() != 0 {
		t.Fatalf("If-None-Match: %d, body %q", w2.Code, w2.Body)
	}
	if c := apiGet(h, "/api/v1/system", token, map[string]string{"If-None-Match": `"other"`}).Code; c != 200 {
		t.Fatalf("other tag: %d", c)
	}
	// Only GET and HEAD.
	r := httptest.NewRequest("POST", "/api/v1/status", nil)
	r.TLS = &tls.ConnectionState{}
	r.Header.Set("Authorization", "Bearer "+token)
	pw := httptest.NewRecorder()
	h.ServeHTTP(pw, r)
	if pw.Code != 405 {
		t.Fatalf("POST: %d", pw.Code)
	}
}

func TestAPIRateLimit(t *testing.T) {
	s, _, h, token := apiSetup(t)
	_ = s.Cfg.Update(func(c *config.Config) { c.API.RateLimit = 3; c.API.RateLimitAnon = 2 })
	for i := 0; i < 3; i++ {
		if c := apiGet(h, "/api/v1/status", token, nil).Code; c != 200 {
			t.Fatalf("request %d: %d", i, c)
		}
	}
	w := apiGet(h, "/api/v1/status", token, nil)
	if w.Code != 429 {
		t.Fatalf("over the limit: %d", w.Code)
	}
	ra, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if err != nil || ra < 1 || ra > 60 {
		t.Fatalf("Retry-After %q", w.Header().Get("Retry-After"))
	}
	// Without a valid token the stricter limit per address applies; the token's budget is separate.
	for i := 0; i < 2; i++ {
		if c := apiGet(h, "/api/v1/status", "bad", nil).Code; c != 401 {
			t.Fatalf("anon %d: %d", i, c)
		}
	}
	if c := apiGet(h, "/api/v1/status", "bad", nil).Code; c != 429 {
		t.Fatalf("anon over the limit: %d", c)
	}
}

func TestLimiterWindowAndKeys(t *testing.T) {
	var l limiter
	t0 := time.Now()
	for i := 0; i < 2; i++ {
		if ok, _, _ := l.allow("a", 2, t0); !ok {
			t.Fatal("within the limit")
		}
	}
	if ok, rem, reset := l.allow("a", 2, t0.Add(10*time.Second)); ok || rem != 0 || reset != 50*time.Second {
		t.Fatalf("over: %v %d %v", ok, rem, reset)
	}
	if ok, _, _ := l.allow("a", 2, t0.Add(61*time.Second)); !ok {
		t.Fatal("new window")
	}
	if ok, _, _ := l.allow("b", 0, t0); !ok {
		t.Fatal("0 does not limit")
	}
	// A flood of different keys does not grow the table without bound.
	var l2 limiter
	for i := 0; i < maxLimiterKeys+10; i++ {
		l2.allow("k"+strconv.Itoa(i), 5, t0)
	}
	if len(l2.win) > maxLimiterKeys {
		t.Fatalf("%d entries", len(l2.win))
	}
	// A new key is not refused when the table is full.
	if ok, _, _ := l2.allow("new", 5, t0); !ok {
		t.Fatal("new key refused with a full table")
	}
	if len(l2.win) > maxLimiterKeys {
		t.Fatalf("%d entries after eviction", len(l2.win))
	}
}

func TestClientIP(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.7:5555":                     "192.0.2.7",
		"[2001:db8:1:2:aaaa:bbbb:cccc:1]:80": "2001:db8:1:2::/64",
		"[2001:db8:1:2:1::9]:80":             "2001:db8:1:2::/64",
		"[::ffff:192.0.2.7]:80":              "192.0.2.7",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = in
		if got := clientIP(r); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestAddressFloodDoesNotLockOutToken(t *testing.T) {
	s, _, h, token := apiSetup(t)
	_ = s.Cfg.Update(func(c *config.Config) { c.API.RateLimitAnon = 1 })
	for i := 0; i < maxLimiterKeys+50; i++ {
		r := httptest.NewRequest("GET", "/api/v1/status", nil)
		r.TLS = &tls.ConnectionState{}
		r.RemoteAddr = "10." + strconv.Itoa(i/65536) + "." + strconv.Itoa(i/256%256) + "." + strconv.Itoa(i%256) + ":1"
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	if c := apiGet(h, "/api/v1/status", token, nil).Code; c != 200 {
		t.Fatalf("token after an address flood: %d", c)
	}
}

func TestAPITokenLifecycle(t *testing.T) {
	s, _, h, _ := apiSetup(t)
	w := do(h, "POST", "/api/apitoken", `{"name":"grafana"}`, "geheimgeheim", nil)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	var out struct{ ID, Token string }
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if !strings.HasPrefix(out.Token, "mnp_") || len(out.Token) < 40 {
		t.Fatalf("token %q", out.Token)
	}
	// Only the hash is stored, and the list does not show the token again.
	for _, tk := range s.Cfg.Get().API.Tokens {
		if tk.Hash == out.Token || strings.Contains(tk.Hint, "mnp_") {
			t.Fatal("token stored in plain text")
		}
	}
	list := do(h, "GET", "/api/apiconf", "", "geheimgeheim", nil).Body.String()
	if strings.Contains(list, out.Token) || strings.Contains(list, "hash") {
		t.Fatalf("list leaks: %s", list)
	}
	if c := apiGet(h, "/api/v1/status", out.Token, nil).Code; c != 200 {
		t.Fatalf("new token: %d", c)
	}
	if c := do(h, "POST", "/api/apitoken/"+out.ID+"/revoke", "", "geheimgeheim", nil).Code; c != 200 {
		t.Fatalf("revoke: %d", c)
	}
	if c := apiGet(h, "/api/v1/status", out.Token, nil).Code; c != 401 {
		t.Fatalf("revoked token: %d", c)
	}
	if c := do(h, "POST", "/api/apitoken/nope/revoke", "", "geheimgeheim", nil).Code; c != 404 {
		t.Fatalf("unknown id: %d", c)
	}
	// Management needs the browser sign-in, a token is not enough.
	if c := do(h, "POST", "/api/apitoken", `{"name":"x"}`, "", map[string]string{"Authorization": "Bearer mnp_testtoken1234567890"}).Code; c != 401 {
		t.Fatalf("token creation with a token: %d", c)
	}
	// Validation: write is not available yet, names, count.
	if c := do(h, "POST", "/api/apitoken", `{"name":"w","scope":"write"}`, "geheimgeheim", nil).Code; c != 400 {
		t.Fatalf("write scope: %d", c)
	}
	if c := do(h, "POST", "/api/apitoken", `{"name":"  "}`, "geheimgeheim", nil).Code; c != 400 {
		t.Fatalf("empty name: %d", c)
	}
	for i := 0; i < maxAPITokens; i++ {
		do(h, "POST", "/api/apitoken", `{"name":"n"}`, "geheimgeheim", nil)
	}
	if n := len(s.Cfg.Get().API.Tokens); n != maxAPITokens {
		t.Fatalf("%d tokens", n)
	}
}

func TestAPISettingsValidation(t *testing.T) {
	s, _, h, _ := apiSetup(t)
	ok := `{"enabled":true,"cache_secs":120,"rate_limit":30,"rate_limit_anon":5}`
	if c := do(h, "POST", "/api/apiconf", ok, "geheimgeheim", nil).Code; c != 200 {
		t.Fatalf("valid: %d", c)
	}
	if got := s.Cfg.Get().API; got.CacheSecs != 120 || got.RateLimit != 30 || got.RateLimitAnon != 5 {
		t.Fatalf("saved: %+v", got)
	}
	for _, bad := range []string{
		`{"enabled":true,"cache_secs":1,"rate_limit":30,"rate_limit_anon":5}`,
		`{"enabled":true,"cache_secs":120,"rate_limit":-1,"rate_limit_anon":5}`,
		`{"enabled":true,"cache_secs":120,"rate_limit":30,"rate_limit_anon":0}`,
	} {
		if c := do(h, "POST", "/api/apiconf", bad, "geheimgeheim", nil).Code; c != 400 {
			t.Fatalf("%s: %d", bad, c)
		}
	}
}

func TestMetrics(t *testing.T) {
	_, _, h, token := apiSetup(t)
	if c := apiGet(h, "/metrics", "", nil).Code; c != 401 {
		t.Fatalf("without token: %d", c)
	}
	w := apiGet(h, "/metrics", token, nil)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain; version=0.0.4") {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	body := w.Body.String()
	for _, want := range []string{
		"# TYPE minenewpeon_hashrate_hashes_per_second gauge\n",
		"minenewpeon_hashrate_hashes_per_second 5e+06\n",
		"minenewpeon_miner_up 0\n", // no pool enabled in the test configuration
		"minenewpeon_info{version=\"test\",miner_version=\"fake 1.0\"} 1\n",
		"minenewpeon_pool_up{url=\"x\"} 1\n",
		"minenewpeon_load{period=\"1m\"} ",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		if line == "" || strings.HasPrefix(line, "# HELP ") || strings.HasPrefix(line, "# TYPE ") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			t.Errorf("bad line %q", line)
		}
	}
	tag := w.Header().Get("ETag")
	if c := apiGet(h, "/metrics", token, map[string]string{"If-None-Match": tag}).Code; c != 304 {
		t.Fatalf("If-None-Match: %d", c)
	}
	if got := metricLabel("a\"b\\c\nd"); got != `a\"b\\c\nd` {
		t.Fatalf("label escape: %s", got)
	}
}

func TestSystemMemory(t *testing.T) {
	_, _, h, token := apiSetup(t)
	var out apiSystemOut
	if err := json.Unmarshal(apiGet(h, "/api/v1/system", token, nil).Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	s := out.System
	if s.MemTotal < 0 || s.MemAvailable > s.MemTotal || s.MemUsedPercent < 0 || s.MemUsedPercent > 100 {
		t.Fatalf("memory: %+v", s)
	}
}

func TestAPISwitchesAreSeparate(t *testing.T) {
	s, _, h, token := apiSetup(t)
	_ = s.Cfg.Update(func(c *config.Config) { c.API.Enabled, c.API.MetricsEnabled = true, false })
	if c := apiGet(h, "/api/v1/status", token, nil).Code; c != 200 {
		t.Fatalf("REST on, metrics off: REST %d", c)
	}
	if c := apiGet(h, "/metrics", token, nil).Code; c != 404 {
		t.Fatalf("REST on, metrics off: metrics %d", c)
	}
	_ = s.Cfg.Update(func(c *config.Config) { c.API.Enabled, c.API.MetricsEnabled = false, true })
	if c := apiGet(h, "/api/v1/status", token, nil).Code; c != 404 {
		t.Fatalf("REST off, metrics on: REST %d", c)
	}
	if c := apiGet(h, "/metrics", token, nil).Code; c != 200 {
		t.Fatalf("REST off, metrics on: metrics %d", c)
	}
}

func TestAPIDiagAndBlocks(t *testing.T) {
	s, _, h, token := apiSetup(t)
	w := apiGet(h, "/api/v1/diag", token, nil)
	if w.Code != 200 {
		t.Fatalf("diag: %d %s", w.Code, w.Body)
	}
	var d apiDiag
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	titles := ""
	for _, sec := range d.Sections {
		titles += sec.Title + "|"
	}
	if d.APIVersion != 1 || !strings.Contains(titles, "Kernel messages") || !strings.Contains(titles, "Miner output") {
		t.Fatalf("sections: %s", titles)
	}
	if c := apiGet(h, "/api/v1/diag", "", nil).Code; c != 401 {
		t.Fatalf("diag without token: %d", c)
	}
	// diag follows the switch of /api/v1
	_ = s.Cfg.Update(func(c *config.Config) { c.API.Enabled = false })
	if c := apiGet(h, "/api/v1/diag", token, nil).Code; c != 404 {
		t.Fatalf("diag with /api/v1 off: %d", c)
	}
	// blocks in the status
	_ = s.Cfg.Update(func(c *config.Config) { c.API.Enabled = true })
	var st apiStatus
	_ = json.Unmarshal(apiGet(h, "/api/v1/status", token, nil).Body.Bytes(), &st)
	if st.BlocksFound != 0 || st.LastBlockAt != "" {
		t.Fatalf("blocks: %+v", st)
	}
	if b := apiGet(h, "/metrics", token, nil).Body.String(); !strings.Contains(b, "minenewpeon_blocks_found_total 0\n") {
		t.Fatalf("metrics without the block counter:\n%s", b)
	}
}

// The system log shows on the diagnostics page behind the sign-in, not in the diagnostics a token reads.
func TestSystemLogOnlyInTheBrowserDiag(t *testing.T) {
	old := logs.Dir
	logs.Dir = t.TempDir()
	defer func() { logs.Dir = old }()
	if err := os.WriteFile(filepath.Join(logs.Dir, "system.log"), []byte("Dec 17 06:00:01 login: root logged in\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, h, token := apiSetup(t)
	if b := do(h, "GET", "/api/diag", "", "geheimgeheim", nil).Body.String(); !strings.Contains(b, "System log") || !strings.Contains(b, "root logged in") {
		t.Errorf("the web interface lacks the system log: %.300s", b)
	}
	if b := apiGet(h, "/api/v1/diag", token, nil).Body.String(); strings.Contains(b, "System log") || strings.Contains(b, "root logged in") {
		t.Errorf("a token reads the system log: %.300s", b)
	}
}

// fakeSyslog stands in for the sender of the remote syslog lines.
type fakeSyslog struct {
	got logs.ForwardConfig
	st  logs.ForwardStatus
}

func (f *fakeSyslog) Configure(c logs.ForwardConfig) { f.got = c }
func (f *fakeSyslog) Status() logs.ForwardStatus     { return f.st }

func TestSyslogSettings(t *testing.T) {
	s, _, h, token := apiSetup(t)
	defer func(old string) { logs.DevLog = old }(logs.DevLog)
	logs.DevLog = filepath.Join(t.TempDir(), "none") // saving the setting writes a line to the system logger: not the one of this machine
	fake := &fakeSyslog{}
	s.Syslog = fake
	get := func() syslogOut {
		w := do(h, "GET", "/api/syslog", "", "geheimgeheim", nil)
		if w.Code != 200 {
			t.Fatalf("GET: %d %s", w.Code, w.Body)
		}
		var o syslogOut
		if err := json.Unmarshal(w.Body.Bytes(), &o); err != nil {
			t.Fatal(err)
		}
		return o
	}
	if o := get(); o.Enabled || o.Port != 514 || o.Proto != "udp" || !o.Shares || o.Status.State != "off" {
		t.Fatalf("defaults %+v", o)
	}
	ok := `{"enabled":true,"host":"loghost.lan","port":1514,"proto":"tcp","shares":false,"name":"pi-keller"}`
	if w := do(h, "POST", "/api/syslog", ok, "geheimgeheim", nil); w.Code != 200 {
		t.Fatalf("POST: %d %s", w.Code, w.Body)
	}
	if want := (logs.ForwardConfig{Enabled: true, Host: "loghost.lan", Port: 1514, Proto: "tcp", Name: "pi-keller"}); fake.got != want {
		t.Errorf("sender got %+v, want %+v", fake.got, want)
	}
	if o := get(); !o.Enabled || o.Host != "loghost.lan" || o.Port != 1514 || o.Proto != "tcp" || o.Shares || o.Name != "pi-keller" {
		t.Errorf("saved %+v", o)
	}
	for name, bad := range map[string]string{
		"no host":     `{"enabled":true,"host":" ","port":514,"proto":"udp"}`,
		"bad host":    `{"enabled":true,"host":"a b;c","port":514,"proto":"udp"}`,
		"url":         `{"enabled":true,"host":"http://x","port":514,"proto":"udp"}`,
		"port zero":   `{"enabled":false,"host":"x","port":0,"proto":"udp"}`,
		"port big":    `{"enabled":false,"host":"x","port":70000,"proto":"udp"}`,
		"protocol":    `{"enabled":false,"host":"x","port":514,"proto":"tls"}`,
		"name space":  `{"enabled":false,"host":"x","port":514,"proto":"udp","name":"a b"}`,
		"name long":   `{"enabled":false,"host":"x","port":514,"proto":"udp","name":"` + strings.Repeat("a", 65) + `"}`,
		"not json":    `{`,
		"long host":   `{"enabled":true,"host":"` + strings.Repeat("a", 300) + `","port":514,"proto":"udp"}`,
		"empty proto": `{"enabled":false,"host":"x","port":514,"proto":""}`,
	} {
		if c := do(h, "POST", "/api/syslog", bad, "geheimgeheim", nil).Code; c != 400 {
			t.Errorf("%s: status %d, want 400", name, c)
		}
	}
	// switched off with an empty host is fine: the setting is just cleared
	if c := do(h, "POST", "/api/syslog", `{"enabled":false,"host":"","port":514,"proto":"udp","shares":true}`, "geheimgeheim", nil).Code; c != 200 {
		t.Errorf("switch off: %d", c)
	}
	// a token does not reach the setting, and the diagnostics a token reads do not name the host
	if c := apiGet(h, "/api/syslog", token, nil).Code; c == 200 {
		t.Errorf("a token reads /api/syslog")
	}
	fake.st = logs.ForwardStatus{Enabled: true, Target: "loghost.lan:1514 (tcp)", Sent: 7, LastError: "connection refused"}
	if b := do(h, "GET", "/api/diag", "", "geheimgeheim", nil).Body.String(); !strings.Contains(b, "Remote syslog") || !strings.Contains(b, "loghost.lan:1514") || !strings.Contains(b, "connection refused") {
		t.Errorf("the diagnostics lack the remote syslog section: %.400s", b)
	}
	if b := apiGet(h, "/api/v1/diag", token, nil).Body.String(); strings.Contains(b, "loghost.lan") || strings.Contains(b, "Remote syslog") {
		t.Errorf("a token reads the syslog host: %.300s", b)
	}
}

func TestSyslogState(t *testing.T) {
	for _, c := range []struct {
		st   logs.ForwardStatus
		want string
	}{
		{logs.ForwardStatus{}, "off"},
		{logs.ForwardStatus{Enabled: true}, "waiting"},
		{logs.ForwardStatus{Enabled: true, Connected: true}, "sending"},
		{logs.ForwardStatus{Enabled: true, LastError: "x"}, "error"},
	} {
		if got := syslogState(c.st).State; got != c.want {
			t.Errorf("%+v: %s, want %s", c.st, got, c.want)
		}
	}
}
