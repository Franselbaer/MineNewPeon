// Package web stellt die Weboberfläche und die JSON-Schnittstelle bereit.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/config"
	"github.com/Franselbaer/MineNewPeon/internal/miner"
	"github.com/Franselbaer/MineNewPeon/internal/poollist"
	"github.com/Franselbaer/MineNewPeon/internal/stats"
	"github.com/Franselbaer/MineNewPeon/internal/system"
)

//go:embed ui/*
var ui embed.FS

// Runtime ist die Verbindung zum laufenden Miner.
type Runtime interface {
	Backend() miner.Backend
	// Apply schreibt die Konfiguration neu und startet den Miner neu.
	Apply() error
	Restart()
	MinerUptime() time.Duration
}

// TLSControl ist die Verbindung zur lokalen CA (nil, wenn HTTPS aus ist).
type TLSControl interface {
	// Dropped zählt Namen und Adressen, die wegen der CA-Beschränkung nicht im Zertifikat stehen.
	Dropped() int
	RegenerateCA() error
	// Info liefert den SHA-256-Fingerabdruck der CA und die Ablaufdaten von CA und Serverzertifikat.
	Info() (fingerprint string, caExpires, serverExpires time.Time)
}

type Server struct {
	Cfg     *config.Store
	RT      Runtime
	Stats   *stats.Store
	Version string
	// CAFile ist die öffentliche CA-Datei (nur das Zertifikat), die /ca.pem ausliefert.
	CAFile string
	TLS    TLSControl
}

type Status struct {
	Version      string             `json:"version"`
	MinerVersion string             `json:"miner_version"`
	MinerUptime  int64              `json:"miner_uptime_secs"`
	Summary      miner.Summary      `json:"summary"`
	Devices      []miner.Device     `json:"devices"`
	Pools        []miner.PoolStatus `json:"pools"`
	System       system.Info        `json:"system"`
	MinerError   string             `json:"miner_error,omitempty"`
	Alerts       []string           `json:"alerts"`
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("GET /api/config", s.getConfig)
	mux.HandleFunc("GET /api/poollist", s.poolList)
	mux.HandleFunc("POST /api/pools", s.setPools)
	mux.HandleFunc("POST /api/settings", s.setSettings)
	mux.HandleFunc("POST /api/password", s.setPassword)
	mux.HandleFunc("POST /api/action/{name}", s.action)
	mux.HandleFunc("GET /graph/{tier}", s.graph)
	mux.HandleFunc("GET /ca.pem", s.caPEM)
	mux.HandleFunc("GET /api/tls", s.tlsStatus)
	mux.HandleFunc("GET /api/tls/info", s.tlsInfo)
	mux.HandleFunc("POST /api/tls/regenerate-ca", s.tlsRegenerate)
	mux.Handle("GET /", http.FileServerFS(mustSub()))
	return s.guard(mux)
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Die CA-Datei braucht man vor dem Vertrauen, also ohne Anmeldung, aber nur über HTTPS.
		if r.Method == http.MethodGet && r.URL.Path == "/ca.pem" && r.TLS != nil {
			next.ServeHTTP(w, r)
			return
		}
		hash := s.Cfg.Get().PasswordHash
		if hash != "" {
			_, pw, ok := r.BasicAuth()
			if !ok || !checkPassword(hash, pw) {
				w.Header().Set("WWW-Authenticate", `Basic realm="MineNewPeon"`)
				http.Error(w, "Anmeldung erforderlich", http.StatusUnauthorized)
				return
			}
		}
		// Schutz vor Fremdseiten-Aufrufen (CSRF): Änderungen nur vom eigenen Host.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" {
				u, err := url.Parse(o)
				if err != nil || u.Host != r.Host {
					http.Error(w, "fremder Ursprung", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) caPEM(w http.ResponseWriter, r *http.Request) {
	if s.CAFile == "" || r.TLS == nil {
		http.NotFound(w, r)
		return
	}
	b, err := os.ReadFile(s.CAFile)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// Sicherung: nie einen privaten Schlüssel ausliefern.
	if strings.Contains(string(b), "PRIVATE KEY") {
		http.Error(w, "ungültige CA-Datei", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="minenewpeon-ca.pem"`)
	_, _ = w.Write(b)
}

func (s *Server) tlsStatus(w http.ResponseWriter, r *http.Request) {
	if s.TLS == nil {
		writeJSON(w, map[string]any{"enabled": false, "dropped": 0})
		return
	}
	writeJSON(w, map[string]any{"enabled": true, "dropped": s.TLS.Dropped()})
}

func (s *Server) tlsInfo(w http.ResponseWriter, r *http.Request) {
	if s.TLS == nil {
		writeJSON(w, map[string]any{"enabled": false})
		return
	}
	fp, caExp, srvExp := s.TLS.Info()
	writeJSON(w, map[string]any{"enabled": true, "fingerprint": fp, "ca_expires": caExp.Format(time.RFC3339), "server_expires": srvExp.Format(time.RFC3339)})
}

func (s *Server) tlsRegenerate(w http.ResponseWriter, r *http.Request) {
	if s.TLS == nil {
		http.Error(w, "HTTPS ist nicht aktiv", http.StatusConflict)
		return
	}
	if err := s.TLS.RegenerateCA(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	cfg := s.Cfg.Get()
	st := Status{Version: s.Version, System: system.Read(), MinerUptime: int64(s.RT.MinerUptime().Seconds()), Alerts: []string{}}
	b := s.RT.Backend()
	var err error
	if st.MinerVersion, err = b.Version(ctx); err == nil {
		st.Summary, _ = b.Summary(ctx)
		st.Devices, _ = b.Devices(ctx)
		st.Pools, _ = b.Pools(ctx)
	} else {
		st.MinerError = err.Error()
	}
	if cfg.ExpectedDevices > 0 && len(st.Devices) < cfg.ExpectedDevices {
		st.Alerts = append(st.Alerts, "Weniger Geräte aktiv als erwartet")
	}
	if cfg.ExpectedMHs > 0 && st.Summary.MHS < cfg.ExpectedMHs {
		st.Alerts = append(st.Alerts, "Hashrate unter dem erwarteten Wert")
	}
	writeJSON(w, st)
}

// publicConfig lässt den Passwort-Hash und Pool-Passwörter nicht hinaus.
func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	c := s.Cfg.Get()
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
		http.Error(w, "höchstens vier Pools", http.StatusBadRequest)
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
			http.Error(w, "ungültige Pool-URL: "+in[i].URL, http.StatusBadRequest)
			return
		}
		// leeres Passwortfeld = bisheriges Passwort behalten
		if in[i].Pass == "" && i < len(old) && old[i].URL == in[i].URL {
			in[i].Pass = old[i].Pass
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

func validPoolURL(u string) bool {
	for _, p := range []string{"stratum+tcp://", "stratum+ssl://", "stratum+tls://", "http://", "https://", "stratum2+tcp://"} {
		if strings.HasPrefix(u, p) && len(u) > len(p) && !strings.ContainsAny(u, " \t\r\n\"") {
			return true
		}
	}
	return false
}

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
		http.Error(w, "negative Werte nicht erlaubt", http.StatusBadRequest)
		return
	}
	if in.Timezone != "" {
		if _, err := time.LoadLocation(in.Timezone); err != nil {
			http.Error(w, "unbekannte Zeitzone", http.StatusBadRequest)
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
	var in struct{ Password, Repeat string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if len(in.Password) < 8 || in.Password != in.Repeat {
		http.Error(w, "Passwort mindestens 8 Zeichen und beide Eingaben gleich", http.StatusBadRequest)
		return
	}
	h, err := HashPassword(in.Password)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := s.Cfg.Update(func(c *config.Config) { c.PasswordHash = h }); err != nil {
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
			http.Error(w, "Reboot und Shutdown sind nicht freigegeben", http.StatusForbidden)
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

func (s *Server) poolList(w http.ResponseWriter, r *http.Request) {
	l, err := poollist.Load(time.Now())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, l)
}
