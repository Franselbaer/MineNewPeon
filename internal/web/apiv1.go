package web

// The monitoring interface /api/v1: read-only JSON for scripts and monitoring tools.
//
//   - Only over HTTPS, only with a token ("Authorization: Bearer ..."), off until it is switched on under "Api".
//   - All answers come from one cached snapshot of the miner status (at most one query to the miner per interval,
//     and a stale snapshot is served while a new one is fetched), with Cache-Control and ETag.
//   - A request limit per minute per token, and a stricter one per address for requests without a valid token.
//     Exceeding it answers 429 with Retry-After.

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/config"
	"github.com/Franselbaer/MineNewPeon/internal/sv2"
	"github.com/Franselbaer/MineNewPeon/internal/system"
)

const (
	apiVersion     = 1
	rateWindow     = time.Minute
	maxLimiterKeys = 4096
	// A snapshot that holds a miner error is replaced after this time at the latest, so that a restart of the
	// miner shows up quickly even with a long cache time.
	errorSnapshotTTL = 15 * time.Second
	// Building the diagnostics includes the pool connection tests and may take this long.
	diagBuildTimeout = 30 * time.Second
)

// limiter counts requests per key in fixed one-minute windows. The interface keeps two: one for valid tokens (its keys are
// the few token IDs) and one for clients without a valid token (its keys come from the network), so that a flood of
// addresses cannot take away the budget of a token.
type limiter struct {
	mu  sync.Mutex
	win map[string]*window
}

type window struct {
	start time.Time
	n     int
}

// allow counts one request for key. It returns whether the request may pass, how many requests remain in the
// window and the time until the window ends. A limit of 0 or less does not limit.
func (l *limiter) allow(key string, limit int, now time.Time) (ok bool, remaining int, reset time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.win == nil {
		l.win = map[string]*window{}
	}
	w := l.win[key]
	if w != nil && now.Sub(w.start) >= rateWindow {
		delete(l.win, key)
		w = nil
	}
	if w == nil {
		if len(l.win) >= maxLimiterKeys {
			// Table full: drop expired entries, and if all are still fresh, the oldest one. A new key is never refused
			// because of the table, so a flood of addresses cannot lock anyone out (it only resets old counters).
			oldest, oldestKey := now, ""
			for k, v := range l.win {
				if now.Sub(v.start) >= rateWindow {
					delete(l.win, k)
				} else if v.start.Before(oldest) || oldestKey == "" {
					oldest, oldestKey = v.start, k
				}
			}
			if len(l.win) >= maxLimiterKeys && oldestKey != "" {
				delete(l.win, oldestKey)
			}
		}
		w = &window{start: now}
		l.win[key] = w
	}
	reset = w.start.Add(rateWindow).Sub(now)
	if limit <= 0 {
		w.n++
		return true, -1, reset
	}
	if w.n >= limit {
		return false, 0, reset
	}
	w.n++
	return true, limit - w.n, reset
}

// snapCache holds one snapshot that all answers of a service are made from.
type snapCache[T any] struct {
	// timeout limits one build of the snapshot.
	timeout time.Duration
	// ttlCap, if set, is the longest time a snapshot that is flagged as bad (see bad) is kept.
	ttlCap time.Duration
	bad    func(T) bool

	mu   sync.Mutex
	have bool
	busy bool
	at   time.Time
	v    T
	done chan struct{}
}

var errNoSnapshot = errors.New("no snapshot available yet")

// get returns the snapshot and the time it was taken. A fresh snapshot is returned as it is. A stale one is returned too,
// while one background query fetches a new one. Only the very first call waits.
func (c *snapCache[T]) get(ctx context.Context, ttl time.Duration, build func(context.Context) T) (T, time.Time, error) {
	var zero T
	c.mu.Lock()
	if c.have {
		limit := ttl
		if c.bad != nil && c.bad(c.v) && limit > c.ttlCap {
			limit = c.ttlCap
		}
		if time.Since(c.at) >= limit && !c.busy {
			c.busy = true
			go c.refresh(build)
		}
		v, at := c.v, c.at
		c.mu.Unlock()
		return v, at, nil
	}
	if !c.busy {
		c.busy = true
		c.done = make(chan struct{})
		go c.refresh(build)
	}
	done := c.done
	c.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
		return zero, time.Time{}, ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.have {
		return zero, time.Time{}, errNoSnapshot
	}
	return c.v, c.at, nil
}

func (c *snapCache[T]) refresh(build func(context.Context) T) {
	d := c.timeout
	if d <= 0 {
		d = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), d)
	v := build(ctx)
	cancel()
	c.mu.Lock()
	c.v, c.at, c.have, c.busy = v, time.Now(), true, false
	if c.done != nil {
		close(c.done)
		c.done = nil
	}
	c.mu.Unlock()
}

// apiState is the memory of the interface: request counters, the snapshot and when each token was last used.
type apiState struct {
	once  sync.Once
	lim   limiter // keys: token IDs
	anon  limiter // keys: client addresses
	cache snapCache[Status]
	diag  snapCache[[]system.Section]
	mu    sync.Mutex
	used  map[string]time.Time
}

func (a *apiState) markUsed(id string, t time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.used == nil {
		a.used = map[string]time.Time{}
	}
	a.used[id] = t
}

func (a *apiState) lastUsed(id string) time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.used[id]
}

// The JSON of the interface is defined here, separate from the internal types, so that it stays stable.
type apiMiner struct {
	State      string `json:"state"`
	Version    string `json:"version"`
	UptimeSecs int64  `json:"uptime_secs"`
	Error      string `json:"error,omitempty"`
}

type apiSystem struct {
	TempC      float64 `json:"temp_c"`
	Load1      float64 `json:"load1"`
	Load5      float64 `json:"load5"`
	Load15     float64 `json:"load15"`
	UptimeSecs int64   `json:"uptime_secs"`
	// Memory in bytes; MemUsedPercent is (total - available) / total, rounded to 0.1 (0 when unknown).
	MemTotal       int64   `json:"mem_total_bytes"`
	MemAvailable   int64   `json:"mem_available_bytes"`
	MemUsedPercent float64 `json:"mem_used_percent"`
}

type apiStatus struct {
	APIVersion  int       `json:"api_version"`
	GeneratedAt time.Time `json:"generated_at"`
	Version     string    `json:"version"`
	Miner       apiMiner  `json:"miner"`
	HashrateMHs float64   `json:"hashrate_mhs"`
	Accepted    int64     `json:"accepted"`
	Rejected    int64     `json:"rejected"`
	HWErrors    int64     `json:"hw_errors"`
	BestShare   float64   `json:"best_share"`
	BlocksFound int64     `json:"blocks_found"`
	LastBlockAt string    `json:"last_block_at,omitempty"`
	DeviceCount int       `json:"device_count"`
	System      apiSystem `json:"system"`
	Proxy       *apiProxy `json:"proxy,omitempty"`
	Alerts      []string  `json:"alerts"`
}

// apiProxy is the state of the Stratum V2 translator proxy, present when a Stratum V2 pool is active.
type apiProxy = ProxyInfo

type apiProxyOut struct {
	APIVersion  int       `json:"api_version"`
	GeneratedAt time.Time `json:"generated_at"`
	Proxy       apiProxy  `json:"proxy"`
}

type apiDevice struct {
	Name     string  `json:"name"`
	ID       int     `json:"id"`
	TempC    float64 `json:"temp_c"`
	MHs      float64 `json:"mhs"`
	Accepted int64   `json:"accepted"`
	Rejected int64   `json:"rejected"`
	Errors   int64   `json:"errors"`
	Utility  float64 `json:"utility"`
	LastSeen int64   `json:"last_seen"`
}

type apiPool struct {
	URL       string  `json:"url"`
	User      string  `json:"user"`
	Status    string  `json:"status"`
	Priority  int     `json:"priority"`
	GetWorks  int64   `json:"get_works"`
	Accepted  int64   `json:"accepted"`
	Rejected  int64   `json:"rejected"`
	Discarded int64   `json:"discarded"`
	LastShare int64   `json:"last_share"`
	BestShare float64 `json:"best_share"`
	Selected  bool    `json:"selected"`
}

type apiDevices struct {
	APIVersion  int         `json:"api_version"`
	GeneratedAt time.Time   `json:"generated_at"`
	Devices     []apiDevice `json:"devices"`
}

type apiDiag struct {
	APIVersion  int              `json:"api_version"`
	GeneratedAt time.Time        `json:"generated_at"`
	Sections    []system.Section `json:"sections"`
}

type apiPools struct {
	APIVersion  int       `json:"api_version"`
	GeneratedAt time.Time `json:"generated_at"`
	Pools       []apiPool `json:"pools"`
}

type apiSystemOut struct {
	APIVersion  int       `json:"api_version"`
	GeneratedAt time.Time `json:"generated_at"`
	Version     string    `json:"version"`
	System      apiSystem `json:"system"`
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// findToken returns the stored token that matches the presented one. It looks at all tokens (no early exit).
func findToken(tokens []config.APIToken, presented string) *config.APIToken {
	if presented == "" {
		return nil
	}
	sum := []byte(hashToken(presented))
	var found *config.APIToken
	for i := range tokens {
		if subtle.ConstantTimeCompare(sum, []byte(tokens[i].Hash)) == 1 {
			found = &tokens[i]
		}
	}
	return found
}

// bearer returns the token of an "Authorization: Bearer ..." header ("" if there is none).
func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && len(h) < 300 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// clientIP returns the address that counts for the limit: IPv4 as it is, IPv6 as its /64 network (one customer or
// home network owns a whole /64, so single addresses must not be a way around the limit).
func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		h = r.RemoteAddr
	}
	if a, err := netip.ParseAddr(h); err == nil {
		a = a.Unmap()
		if a.Is6() {
			if p, err := a.Prefix(64); err == nil {
				return p.String()
			}
		}
		return a.String()
	}
	return h
}

func apiError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// buildStatus asks the miner and collects one status snapshot (used by the web page and by the interface).
func (s *Server) buildStatus(ctx context.Context) Status {
	cfg := s.Cfg.Get()
	st := Status{Version: s.Version, System: system.Read(), MinerUptime: int64(s.RT.MinerUptime().Seconds()), Alerts: []string{}}
	if !anyEnabledPool(cfg.Pools) {
		st.MinerState = "no_pool"
	}
	b := s.RT.Backend()
	var err error
	if st.MinerVersion, err = b.Version(ctx); err == nil {
		st.Summary, _ = b.Summary(ctx)
		st.Devices, _ = b.Devices(ctx)
		st.Pools, _ = b.Pools(ctx)
	} else {
		st.MinerError = err.Error()
	}
	// The miner sees the Stratum V2 pools as one local pool (the translator proxy): say what it stands for.
	for i := range st.Pools {
		if sv2.IsLocalURL(st.Pools[i].URL) {
			st.Pools[i].URL = "Stratum V2 pools, through the local proxy"
		}
	}
	if pi := s.RT.Proxy(); pi.Configured || pi.Note != "" {
		st.Proxy = &pi
		if pi.Note != "" {
			st.Alerts = append(st.Alerts, pi.Note)
		}
	}
	if cfg.ExpectedDevices > 0 && len(st.Devices) < cfg.ExpectedDevices {
		st.Alerts = append(st.Alerts, "Fewer devices active than expected")
	}
	if cfg.ExpectedMHs > 0 && st.Summary.MHS < cfg.ExpectedMHs {
		st.Alerts = append(st.Alerts, "Hashrate below the expected value")
	}
	if err == nil {
		r := s.Blocks.Observe(st.Summary.FoundBlocks)
		st.BlocksFound = r.Total
		if !r.LastAt.IsZero() {
			st.LastBlockAt = r.LastAt.Format(time.RFC3339)
		}
	}
	return st
}

// buildDiag collects all sections of the diagnostics page, the pool connection tests included (they run side by side).
func (s *Server) buildDiag(ctx context.Context) []system.Section {
	secs := s.diagSections(true)
	var pools []config.Pool
	for _, p := range s.Cfg.Get().Pools {
		if strings.TrimSpace(p.URL) != "" {
			pools = append(pools, p)
		}
	}
	tests := make([]system.Section, len(pools))
	var wg sync.WaitGroup
	for i, p := range pools {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tests[i] = system.Section{Title: "Pool test: " + p.URL, Text: strings.Join(system.ProbePool(ctx, p.URL), "\n")}
		}()
	}
	wg.Wait()
	return append(secs, tests...)
}

// initAPI sets up the snapshot caches once.
func (a *apiState) initAPI() {
	a.once.Do(func() {
		a.cache.timeout, a.cache.ttlCap = 8*time.Second, errorSnapshotTTL
		a.cache.bad = func(st Status) bool { return st.MinerError != "" }
		a.diag.timeout = diagBuildTimeout
	})
}

func minerState(st Status) string {
	switch {
	case st.MinerState != "":
		return st.MinerState
	case st.MinerError != "":
		return "error"
	}
	return "running"
}

// apiV1 serves /api/v1/...: it does not go through the browser sign-in, it has its own token check.
func (s *Server) apiV1(w http.ResponseWriter, r *http.Request) {
	cfg := s.Cfg.Get()
	// An interface does not exist while its switch is off, while the default password is active, or (with HTTPS on) over
	// plain HTTP. REST and /metrics are switched separately.
	on := cfg.API.Enabled // /api/v1/... including /api/v1/diag
	if strings.TrimSuffix(r.URL.Path, "/") == "/metrics" {
		on = cfg.API.MetricsEnabled
	}
	s.api.initAPI()
	if !on || cfg.PasswordDefault || (cfg.TLSEnabled && r.TLS == nil) {
		apiError(w, http.StatusNotFound, "not found")
		return
	}
	now := time.Now()
	tok := findToken(cfg.API.Tokens, bearer(r))
	lim, key, limit := &s.api.anon, clientIP(r), cfg.API.RateLimitAnon
	if limit <= 0 {
		limit = 10
	}
	if tok != nil {
		lim, key, limit = &s.api.lim, tok.ID, cfg.API.RateLimit
	}
	ok, remaining, reset := lim.allow(key, limit, now)
	secs := int(reset.Seconds() + 0.999)
	if limit > 0 {
		w.Header().Set("RateLimit-Limit", strconv.Itoa(limit))
		w.Header().Set("RateLimit-Remaining", strconv.Itoa(max(remaining, 0)))
		w.Header().Set("RateLimit-Reset", strconv.Itoa(secs))
	}
	if !ok {
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		apiError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}
	if tok == nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="MineNewPeon"`)
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	s.api.markUsed(tok.ID, now)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		apiError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ttl := time.Duration(cfg.API.CacheSecs) * time.Second
	if ttl < 5*time.Second {
		ttl = 5 * time.Second
	}
	path := strings.TrimSuffix(r.URL.Path, "/")
	if path == "/api/v1" {
		s.apiWrite(w, r, map[string]any{"api_version": apiVersion, "endpoints": []string{"/api/v1/status", "/api/v1/devices", "/api/v1/pools", "/api/v1/system", "/api/v1/proxy", "/api/v1/diag"}, "metrics": "/metrics"}, time.Now(), ttl)
		return
	}
	switch path {
	case "/api/v1/status", "/api/v1/devices", "/api/v1/pools", "/api/v1/system", "/api/v1/proxy", "/metrics":
	case "/api/v1/diag":
		secs, at, err := s.api.diag.get(r.Context(), ttl, s.buildDiag)
		if err != nil {
			apiError(w, http.StatusServiceUnavailable, "diagnostics not available yet")
			return
		}
		s.apiWrite(w, r, apiDiag{APIVersion: apiVersion, GeneratedAt: at.UTC().Truncate(time.Second), Sections: secs}, at, ttl)
		return
	default:
		apiError(w, http.StatusNotFound, "not found")
		return
	}
	st, at, err := s.api.cache.get(r.Context(), ttl, s.buildStatus)
	if err != nil {
		apiError(w, http.StatusServiceUnavailable, "status not available yet")
		return
	}
	sys := apiSystem{TempC: st.System.TempC, Load1: st.System.Load1, Load5: st.System.Load5, Load15: st.System.Load15, UptimeSecs: st.System.UptimeSecs,
		MemTotal: st.System.MemTotal, MemAvailable: st.System.MemAvailable}
	if sys.MemTotal > 0 {
		sys.MemUsedPercent = math.Round(float64(sys.MemTotal-sys.MemAvailable)/float64(sys.MemTotal)*1000) / 10
	}
	gen := at.UTC().Truncate(time.Second)
	switch path {
	case "/metrics":
		s.apiSend(w, r, metricsText(st, at), "text/plain; version=0.0.4; charset=utf-8", at, ttl)
	case "/api/v1/status":
		s.apiWrite(w, r, apiStatus{
			APIVersion: apiVersion, GeneratedAt: gen, Version: st.Version,
			Miner:       apiMiner{State: minerState(st), Version: st.MinerVersion, UptimeSecs: st.MinerUptime, Error: st.MinerError},
			HashrateMHs: st.Summary.MHS, Accepted: st.Summary.Accepted, Rejected: st.Summary.Rejected, HWErrors: st.Summary.HWErrors,
			BestShare: st.Summary.BestShare, BlocksFound: st.BlocksFound, LastBlockAt: st.LastBlockAt, DeviceCount: len(st.Devices), System: sys, Proxy: st.Proxy, Alerts: st.Alerts,
		}, at, ttl)
	case "/api/v1/devices":
		out := apiDevices{APIVersion: apiVersion, GeneratedAt: gen, Devices: []apiDevice{}}
		for _, d := range st.Devices {
			out.Devices = append(out.Devices, apiDevice{Name: d.Name, ID: d.ID, TempC: d.Temp, MHs: d.MHS, Accepted: d.Accepted, Rejected: d.Rejected, Errors: d.Errors, Utility: d.Utility, LastSeen: d.LastSeen})
		}
		s.apiWrite(w, r, out, at, ttl)
	case "/api/v1/pools":
		out := apiPools{APIVersion: apiVersion, GeneratedAt: gen, Pools: []apiPool{}}
		for _, p := range st.Pools {
			out.Pools = append(out.Pools, apiPool{URL: p.URL, User: p.User, Status: p.Status, Priority: p.Priority, GetWorks: p.GetWorks, Accepted: p.Accepted, Rejected: p.Rejected, Discarded: p.Discarded, LastShare: p.LastShare, BestShare: p.BestShare, Selected: p.IsSelected})
		}
		s.apiWrite(w, r, out, at, ttl)
	case "/api/v1/proxy":
		out := apiProxyOut{APIVersion: apiVersion, GeneratedAt: gen, Proxy: apiProxy{Upstreams: []ProxyUpstream{}}}
		if st.Proxy != nil {
			out.Proxy = *st.Proxy
		}
		s.apiWrite(w, r, out, at, ttl)
	case "/api/v1/system":
		s.apiWrite(w, r, apiSystemOut{APIVersion: apiVersion, GeneratedAt: gen, Version: st.Version, System: sys}, at, ttl)
	}
}

// etagMatches reports whether an If-None-Match header lists the tag (weak comparison, as for GET).
func etagMatches(header, tag string) bool {
	for _, p := range strings.Split(header, ",") {
		p = strings.TrimPrefix(strings.TrimSpace(p), "W/")
		if p == "*" || p == tag {
			return true
		}
	}
	return false
}

// apiWrite sends v as JSON (see apiSend).
func (s *Server) apiWrite(w http.ResponseWriter, r *http.Request, v any, at time.Time, ttl time.Duration) {
	body, err := json.Marshal(v)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.apiSend(w, r, body, "application/json", at, ttl)
}

// apiSend sends body with Cache-Control, Age and ETag; with a matching If-None-Match it answers 304.
func (s *Server) apiSend(w http.ResponseWriter, r *http.Request, body []byte, ctype string, at time.Time, ttl time.Duration) {
	sum := sha256.Sum256(body)
	tag := `"` + hex.EncodeToString(sum[:8]) + `"`
	age := time.Since(at)
	left := max(ttl-age, 0)
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("ETag", tag)
	h.Set("Age", strconv.Itoa(int(age.Seconds())))
	h.Set("Cache-Control", fmt.Sprintf("private, max-age=%d", int(left.Seconds())))
	if etagMatches(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}
