// Package web provides the web interface and the JSON API.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/config"
	"github.com/Franselbaer/MineNewPeon/internal/found"
	"github.com/Franselbaer/MineNewPeon/internal/logs"
	"github.com/Franselbaer/MineNewPeon/internal/miner"
	"github.com/Franselbaer/MineNewPeon/internal/poollist"
	"github.com/Franselbaer/MineNewPeon/internal/stats"
	"github.com/Franselbaer/MineNewPeon/internal/sv2"
	"github.com/Franselbaer/MineNewPeon/internal/system"
	"github.com/Franselbaer/MineNewPeon/internal/update"
)

//go:embed ui/*
var ui embed.FS

// Runtime is the connection to the running miner.
type Runtime interface {
	Backend() miner.Backend
	// Apply rewrites the configuration and restarts the miner.
	Apply() error
	Restart()
	MinerUptime() time.Duration
	// MinerOutput returns the last n lines the miner printed.
	MinerOutput(n int) string
	// ProxyOutput returns the last n lines of the Stratum V2 proxy (empty while it does not run).
	ProxyOutput(n int) string
	// Proxy describes the Stratum V2 translator proxy (Configured false: no Stratum V2 pool is active).
	Proxy() ProxyInfo
}

// ProxyUpstream is a Stratum V2 pool the proxy connects to, in the order of the pool list.
type ProxyUpstream struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Priority int    `json:"priority"`
}

// ProxyInfo is the state of the Stratum V2 translator proxy. The keys and the user names of the pools are not part of it.
type ProxyInfo struct {
	// Configured: at least one Stratum V2 pool is active.
	Configured bool `json:"configured"`
	// Available: this system has the proxy program.
	Available  bool            `json:"available"`
	Running    bool            `json:"running"`
	UptimeSecs int64           `json:"uptime_secs"`
	Upstreams  []ProxyUpstream `json:"upstreams"`
	Settings   *sv2.Settings   `json:"settings,omitempty"`
	// Note is a hint when something is wrong (for example no proxy in the image).
	Note string `json:"note,omitempty"`
}

// TLSControl is the connection to the certificate (nil when HTTPS is off).
type TLSControl interface {
	// Info returns the SHA-256 fingerprint, the expiry date and the names and addresses of the certificate.
	Info() (fingerprint string, expires time.Time, names []string)
	// CertPEM returns the certificate in PEM form.
	CertPEM() []byte
}

type Server struct {
	Cfg     *config.Store
	RT      Runtime
	Stats   *stats.Store
	Version string
	TLS     TLSControl
	// Blocks counts found blocks across restarts (can be nil).
	Blocks *found.Tracker
	// Update replaces the boot overlay on the Alpine image with a new version (can be nil).
	Update *update.Manager
	// Syslog sends the logs to the remote syslog host (can be nil: the setting is then only saved).
	Syslog SyslogControl

	auth authCache
	api  apiState
}

type Status struct {
	// MinerState: "no_pool" (no active pool, miner stopped on purpose) or empty. BlocksFound counts the blocks the miner has
	// found (kept across restarts of the miner), LastBlockAt is the time of the last one.
	MinerState   string             `json:"miner_state,omitempty"`
	Version      string             `json:"version"`
	MinerVersion string             `json:"miner_version"`
	MinerUptime  int64              `json:"miner_uptime_secs"`
	Summary      miner.Summary      `json:"summary"`
	Devices      []miner.Device     `json:"devices"`
	Pools        []miner.PoolStatus `json:"pools"`
	System       system.Info        `json:"system"`
	MinerError   string             `json:"miner_error,omitempty"`
	Proxy        *ProxyInfo         `json:"proxy,omitempty"`
	Alerts       []string           `json:"alerts"`
	BlocksFound  int64              `json:"blocks_found"`
	LastBlockAt  string             `json:"last_block_at,omitempty"`
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("GET /api/config", s.getConfig)
	mux.HandleFunc("GET /api/poollist", s.poolList)
	mux.HandleFunc("GET /api/proxy", s.proxyInfo)
	mux.HandleFunc("POST /api/pools", s.setPools)
	mux.HandleFunc("POST /api/settings", s.setSettings)
	mux.HandleFunc("POST /api/password", s.setPassword)
	mux.HandleFunc("GET /api/backup", s.exportBackup)
	mux.HandleFunc("POST /api/backup", s.restoreBackup)
	mux.HandleFunc("POST /api/action/{name}", s.action)
	mux.HandleFunc("GET /graph/{tier}", s.graph)
	mux.HandleFunc("GET /api/tls/info", s.tlsInfo)
	mux.HandleFunc("GET /api/diag", s.diag)
	mux.HandleFunc("GET /api/diag/pools", s.diagPools)
	mux.HandleFunc("GET /api/update", s.updateInfo)
	mux.HandleFunc("POST /api/update/install", s.updateInstall)
	mux.HandleFunc("POST /api/update/beta", s.updateBeta)
	mux.HandleFunc("GET /api/apiconf", s.apiConf)
	mux.HandleFunc("POST /api/apiconf", s.setAPIConf)
	mux.HandleFunc("POST /api/apitoken", s.createAPIToken)
	mux.HandleFunc("POST /api/apitoken/{id}/revoke", s.revokeAPIToken)
	mux.HandleFunc("GET /api/syslog", s.syslogConf)
	mux.HandleFunc("POST /api/syslog", s.setSyslogConf)
	mux.HandleFunc("GET /api/cert.pem", s.certPEM)
	mux.Handle("GET /", cacheStatic(http.FileServerFS(mustSub())))
	guarded := s.guard(mux)
	// The monitoring interface has its own token check instead of the browser sign-in.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1" || strings.HasPrefix(r.URL.Path, "/api/v1/") || r.URL.Path == "/metrics" {
			s.apiV1(w, r)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

// cacheStatic lets the browser keep the embedded interface files for a short time (fewer requests to small devices).
func cacheStatic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, max-age=300")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hash := s.Cfg.Get().PasswordHash
		if hash != "" {
			_, pw, ok := r.BasicAuth()
			if !ok || !s.auth.check(hash, pw) {
				w.Header().Set("WWW-Authenticate", `Basic realm="MineNewPeon"`)
				http.Error(w, "Sign-in required", http.StatusUnauthorized)
				return
			}
		}
		// Default password: allow only the password change and the settings page.
		if s.Cfg.Get().PasswordDefault {
			switch defaultGate(r) {
			case gateRedirect:
				http.Redirect(w, r, "/settings.html", http.StatusSeeOther)
				return
			case gateDeny:
				http.Error(w, "Default password active: set a new password under Settings first", http.StatusForbidden)
				return
			}
		}
		// Protection against cross-site requests (CSRF): changes only from the own host.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" {
				u, err := url.Parse(o)
				if err != nil || u.Host != r.Host {
					http.Error(w, "foreign origin", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

const (
	gateAllow = iota
	gateRedirect
	gateDeny
)

// defaultGate decides what is allowed while the default password is active: password change, restoring a backup, reading
// the configuration, the settings page and static files. Other pages redirect to Settings, other interfaces are blocked.
func defaultGate(r *http.Request) int {
	p := r.URL.Path
	switch {
	case p == "/api/password" && r.Method == http.MethodPost, p == "/api/config" && r.Method == http.MethodGet,
		p == "/api/backup" && r.Method == http.MethodPost:
		return gateAllow
	case strings.HasPrefix(p, "/api/"), strings.HasPrefix(p, "/graph/"):
		return gateDeny
	case p == "/" || (strings.HasSuffix(p, ".html") && p != "/settings.html"):
		return gateRedirect
	}
	return gateAllow
}

// diag returns diagnostic data (kernel, USB, drivers, udev, log) for the page "Diagnostics".
func (s *Server) diag(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"sections": s.diagSections(false)})
}

// diagSections collects the sections of the diagnostics page (without the pool connection tests). forToken is true for
// the monitoring interface: a token only reads the status, so the system log (login, network and service messages) stays
// in the web interface behind the sign-in.
func (s *Server) diagSections(forToken bool) []system.Section {
	secs := system.Diagnostics(filepath.Join(logs.Dir, "minenewpeon.log"))
	secs = append(secs, system.Section{Title: "Miner output (last 100 lines)", Text: system.Redact(s.RT.MinerOutput(100))})
	if out := s.RT.ProxyOutput(100); out != "" {
		secs = append(secs, system.Section{Title: "Stratum V2 proxy output (last 100 lines)", Text: system.Redact(out)})
	}
	if out := logs.Tail(filepath.Join(logs.Dir, "system.log"), 100); out != "" && !forToken {
		secs = append(secs, system.Section{Title: "System log (last 100 lines)", Text: system.Redact(out)})
	}
	if !forToken {
		secs = append(secs, s.syslogSection()) // names the host the logs go to
	}
	// A crash of the daemon itself (Go prints it to the standard error output, which the init script puts into this file).
	if out := logs.Tail(filepath.Join(logs.Dir, "minenewpeon-stderr.log"), 100); out != "" {
		secs = append(secs, system.Section{Title: "Daemon standard error output (last 100 lines)", Text: system.Redact(out)})
	}
	return secs
}

func (s *Server) tlsInfo(w http.ResponseWriter, r *http.Request) {
	if s.TLS == nil {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	fp, exp, names := s.TLS.Info()
	writeJSON(w, map[string]any{"enabled": true, "fingerprint": fp, "expires": exp.Format(time.RFC3339), "names": names})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func anyEnabledPool(pools []config.Pool) bool {
	for _, p := range pools {
		if p.Enabled {
			return true
		}
	}
	return false
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	writeJSON(w, s.buildStatus(ctx))
}

// publicConfig does not let the password hash and pool passwords out.
func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	c := s.Cfg.Get()
	if c.PasswordDefault {
		// With the default password, hand out no pools, user names or paths, only what the Settings page needs.
		writeJSON(w, map[string]any{"password_default": true, "timezone": c.Timezone})
		return
	}
	c.PasswordHash = ""
	for i := range c.Pools {
		c.Pools[i].Pass = ""
	}
	writeJSON(w, c)
}

func (s *Server) setPools(w http.ResponseWriter, r *http.Request) {
	var in []config.Pool
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if len(in) > 4 {
		http.Error(w, "at most four pools", http.StatusBadRequest)
		return
	}
	old := s.Cfg.Get().Pools
	for i := range in {
		in[i].URL = strings.TrimSpace(in[i].URL)
		if in[i].URL == "" {
			in[i].Enabled = false
			continue
		}
		if !validPoolURL(in[i].URL) {
			msg := "invalid pool URL: " + in[i].URL
			if sv2.IsV2(in[i].URL) {
				msg += " (a Stratum V2 pool needs the form stratum2+tcp://host:port/<key of the pool>)"
			}
			http.Error(w, msg, http.StatusBadRequest)
			return
		}
		// An empty password field keeps the stored password. The pool is found by URL and user, not by position,
		// because the user can change the order.
		if in[i].Pass == "" {
			for _, o := range old {
				if o.URL == in[i].URL && o.User == in[i].User {
					in[i].Pass = o.Pass
					break
				}
			}
		}
	}
	if err := s.Cfg.Update(func(c *config.Config) { c.Pools = in }); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := s.RT.Apply(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func validPoolURL(u string) bool { return config.ValidPoolURL(u) }

type settingsIn struct {
	Timezone        string  `json:"timezone"`
	Language        string  `json:"language"`
	ExpectedDevices int     `json:"expected_devices"`
	ExpectedMHs     float64 `json:"expected_mhs"`
}

func (s *Server) setSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsIn
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if in.ExpectedDevices < 0 || in.ExpectedMHs < 0 {
		http.Error(w, "negative values not allowed", http.StatusBadRequest)
		return
	}
	if in.Timezone != "" {
		if _, err := time.LoadLocation(in.Timezone); err != nil {
			http.Error(w, "unknown time zone", http.StatusBadRequest)
			return
		}
	}
	err := s.Cfg.Update(func(c *config.Config) {
		if in.Timezone != "" {
			c.Timezone = in.Timezone
		}
		if in.Language != "" {
			c.Language = in.Language
		}
		c.ExpectedDevices, c.ExpectedMHs = in.ExpectedDevices, in.ExpectedMHs
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) setPassword(w http.ResponseWriter, r *http.Request) {
	// Timezone is optional: the first setup sets password and time zone with one click (the other interfaces
	// are blocked until the password is changed).
	var in struct{ Password, Repeat, Timezone string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if len(in.Password) < 8 || in.Password != in.Repeat {
		http.Error(w, "Password needs at least 8 characters and both entries must match", http.StatusBadRequest)
		return
	}
	if s.Cfg.Get().PasswordDefault && checkPassword(s.Cfg.Get().PasswordHash, in.Password) {
		http.Error(w, "The new password must differ from the default password", http.StatusBadRequest)
		return
	}
	if in.Timezone != "" {
		if _, err := time.LoadLocation(in.Timezone); err != nil {
			http.Error(w, "Unknown time zone", http.StatusBadRequest)
			return
		}
	}
	h, err := HashPassword(in.Password)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := s.Cfg.Update(func(c *config.Config) {
		c.PasswordHash, c.PasswordDefault = h, false
		if in.Timezone != "" {
			c.Timezone = in.Timezone
		}
	}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) action(w http.ResponseWriter, r *http.Request) {
	switch name := r.PathValue("name"); name {
	case "restart-miner":
		s.RT.Restart()
	case "reboot", "shutdown":
		if !s.Cfg.Get().PowerActions {
			http.Error(w, "Reboot and shutdown are not enabled", http.StatusForbidden)
			return
		}
		act := "reboot"
		if name == "shutdown" {
			act = "poweroff"
		}
		go func() { time.Sleep(time.Second); _ = system.Power(act) }()
	default:
		http.NotFound(w, r)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

var titles = map[string]string{"hour": "Last Hour", "day": "Last Day", "week": "Last Week", "month": "Last Month", "year": "Last Year"}

func (s *Server) graph(w http.ResponseWriter, r *http.Request) {
	tier := strings.TrimSuffix(r.PathValue("tier"), ".svg")
	title, ok := titles[tier]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(stats.SVG(title, s.Stats.Series(tier))))
}

// proxyInfo is the state of the Stratum V2 proxy for the page Pools.
func (s *Server) proxyInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.RT.Proxy())
}

func (s *Server) poolList(w http.ResponseWriter, r *http.Request) {
	l, err := poollist.Load(time.Now())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, l)
}

type updateOut struct {
	update.Info
	Status update.Status `json:"status"`
	Err    string        `json:"error,omitempty"`
}

// updateInfo reports whether a newer version exists, and the state of a running update.
func (s *Server) updateInfo(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		http.Error(w, "Update is not active", http.StatusNotFound)
		return
	}
	out := updateOut{Status: s.Update.Status()}
	if s.Update.Busy() { // do not start a second query during the update
		out.Info = update.Info{Current: s.Update.Current, Supported: true}
		writeJSON(w, out)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	info, err := s.Update.Check(ctx)
	out.Info = info
	if err != nil {
		out.Err = err.Error()
	}
	writeJSON(w, out)
}

// updateBeta switches the offer of beta and rc releases on or off. The release list is queried again at once.
func (s *Server) updateBeta(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		http.Error(w, "Update is not active", http.StatusNotFound)
		return
	}
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if err := s.Cfg.Update(func(c *config.Config) { c.UpdateBeta = in.Enabled }); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// updateInstall starts the update in the background. Progress is available at GET /api/update.
func (s *Server) updateInstall(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		http.Error(w, "Update is not active", http.StatusNotFound)
		return
	}
	if s.Update.Busy() {
		http.Error(w, "an update is already running", http.StatusConflict)
		return
	}
	var in struct {
		Tag string `json:"tag"`
		Ack bool   `json:"ack"`
	}
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
	}
	s.Update.MarkStarted()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		if err := s.Update.Install(ctx, in.Tag, in.Ack); err != nil {
			log.Printf("update: %v", err)
		}
	}()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(`{"state":"started"}`))
}

// diagPools tests the connection to every configured pool from the device (name lookup and TCP connect per address).
func (s *Server) diagPools(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var secs []system.Section
	for _, p := range s.Cfg.Get().Pools {
		if strings.TrimSpace(p.URL) == "" {
			continue
		}
		secs = append(secs, system.Section{Title: p.URL, Text: strings.Join(system.ProbePool(ctx, p.URL), "\n")})
	}
	if len(secs) == 0 {
		secs = []system.Section{{Title: "Pools", Text: "No pool is configured."}}
	}
	writeJSON(w, map[string]any{"sections": secs})
}
