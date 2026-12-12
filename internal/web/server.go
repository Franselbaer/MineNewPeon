// Package web stellt die Weboberfläche und die JSON-Schnittstelle bereit.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/config"
	"github.com/Franselbaer/MineNewPeon/internal/installer"
	"github.com/Franselbaer/MineNewPeon/internal/miner"
	"github.com/Franselbaer/MineNewPeon/internal/poollist"
	"github.com/Franselbaer/MineNewPeon/internal/stats"
	"github.com/Franselbaer/MineNewPeon/internal/system"
	"github.com/Franselbaer/MineNewPeon/internal/update"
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
	// MinerOutput returns the last n lines the miner printed.
	MinerOutput(n int) string
}

// TLSControl ist die Verbindung zum Zertifikat (nil, wenn HTTPS aus ist).
type TLSControl interface {
	// Info liefert den SHA-256-Fingerabdruck, das Ablaufdatum und die Namen und Adressen des Zertifikats.
	Info() (fingerprint string, expires time.Time, names []string)
}

type Server struct {
	Cfg     *config.Store
	RT      Runtime
	Stats   *stats.Store
	Version string
	TLS     TLSControl
	// Miners lädt und verwaltet Miner-Versionen (kann nil sein, dann ist die Seite "Miner" leer).
	Miners *installer.Manager
	// Update tauscht auf dem Alpine-Image die Boot-Konfiguration gegen eine neue Version (kann nil sein).
	Update *update.Manager

	auth authCache
}

type Status struct {
	// MinerState: "no_pool" (kein aktiver Pool, Miner bewusst gestoppt) oder leer.
	MinerState   string             `json:"miner_state,omitempty"`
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
	mux.HandleFunc("GET /api/miner/versions", s.minerVersions)
	mux.HandleFunc("POST /api/miner/install", s.minerInstall)
	mux.HandleFunc("POST /api/miner/activate", s.minerActivate)
	mux.HandleFunc("POST /api/pools", s.setPools)
	mux.HandleFunc("POST /api/settings", s.setSettings)
	mux.HandleFunc("POST /api/password", s.setPassword)
	mux.HandleFunc("POST /api/action/{name}", s.action)
	mux.HandleFunc("GET /graph/{tier}", s.graph)
	mux.HandleFunc("GET /api/tls/info", s.tlsInfo)
	mux.HandleFunc("GET /api/diag", s.diag)
	mux.HandleFunc("GET /api/diag/pools", s.diagPools)
	mux.HandleFunc("GET /api/update", s.updateInfo)
	mux.HandleFunc("POST /api/update/install", s.updateInstall)
	mux.HandleFunc("POST /api/update/upload", s.updateUpload)
	mux.Handle("GET /", cacheStatic(http.FileServerFS(mustSub())))
	return s.guard(mux)
}

// cacheStatic erlaubt dem Browser, die eingebetteten Oberflächendateien kurz zu behalten (weniger Anfragen an kleine Geräte).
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
				http.Error(w, "Anmeldung erforderlich", http.StatusUnauthorized)
				return
			}
		}
		// Standardpasswort: nur Passwortänderung und Einstellungsseite erlauben.
		if s.Cfg.Get().PasswordDefault {
			switch defaultGate(r) {
			case gateRedirect:
				http.Redirect(w, r, "/settings.html", http.StatusSeeOther)
				return
			case gateDeny:
				http.Error(w, "Standardpasswort aktiv: zuerst unter Settings ein neues Passwort setzen", http.StatusForbidden)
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

const (
	gateAllow = iota
	gateRedirect
	gateDeny
)

// defaultGate entscheidet, was bei aktivem Standardpasswort erlaubt ist: Passwortänderung, Konfiguration lesen,
// Einstellungsseite und statische Dateien. Andere Seiten leiten auf die Einstellungen um, andere Schnittstellen sind gesperrt.
func defaultGate(r *http.Request) int {
	p := r.URL.Path
	switch {
	case p == "/api/password" && r.Method == http.MethodPost, p == "/api/config" && r.Method == http.MethodGet:
		return gateAllow
	case strings.HasPrefix(p, "/api/"), strings.HasPrefix(p, "/graph/"):
		return gateDeny
	case p == "/" || (strings.HasSuffix(p, ".html") && p != "/settings.html"):
		return gateRedirect
	}
	return gateAllow
}

// diag liefert Diagnoseangaben (Kernel, USB, Treiber, udev, Log) für die Seite "Diagnostics".
func (s *Server) diag(w http.ResponseWriter, r *http.Request) {
	secs := system.Diagnostics("/var/log/minenewpeon.log")
	secs = append(secs, system.Section{Title: "Miner output (last 60 lines)", Text: system.Redact(s.RT.MinerOutput(60))})
	writeJSON(w, map[string]any{"sections": secs})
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
	if c.PasswordDefault {
		// Bei Standardpasswort keine Pools, Benutzernamen oder Pfade herausgeben, nur was die Settings-Seite braucht.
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
	// Timezone ist optional: die Ersteinrichtung setzt Passwort und Zeitzone mit einem Klick (die übrigen Schnittstellen
	// sind bis zur Passwortänderung gesperrt).
	var in struct{ Password, Repeat, Timezone string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if len(in.Password) < 8 || in.Password != in.Repeat {
		http.Error(w, "Passwort mindestens 8 Zeichen und beide Eingaben gleich", http.StatusBadRequest)
		return
	}
	if s.Cfg.Get().PasswordDefault && checkPassword(s.Cfg.Get().PasswordHash, in.Password) {
		http.Error(w, "Das neue Passwort muss sich vom Standardpasswort unterscheiden", http.StatusBadRequest)
		return
	}
	if in.Timezone != "" {
		if _, err := time.LoadLocation(in.Timezone); err != nil {
			http.Error(w, "Unbekannte Zeitzone", http.StatusBadRequest)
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

type minerRelease struct {
	Tag        string `json:"tag"`
	Name       string `json:"name"`
	Prerelease bool   `json:"prerelease"`
	Published  string `json:"published"`
	Notes      string `json:"notes"`
	Installed  bool   `json:"installed"`
}

type minerVersionsOut struct {
	Arch        string           `json:"arch"`
	Current     string           `json:"current"`
	Bundled     bool             `json:"bundled"`
	BundledTag  string           `json:"bundled_tag,omitempty"`
	Installed   []string         `json:"installed"`
	Available   []minerRelease   `json:"available"`
	ReleasesErr string           `json:"releases_error,omitempty"`
	SigEnforced bool             `json:"signature_enforced"`
	Status      installer.Status `json:"status"`
	Repo        string           `json:"repo"`
}

func (s *Server) minerVersions(w http.ResponseWriter, r *http.Request) {
	if s.Miners == nil {
		http.Error(w, "Miner-Verwaltung nicht aktiv", http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	tags, cur := s.Miners.Installed()
	out := minerVersionsOut{Arch: s.Miners.Arch, Current: cur, Installed: tags, SigEnforced: len(s.Miners.Keys) > 0 && s.Miners.RequireSig, Status: s.Miners.Status(), Repo: s.Miners.Repo, Available: []minerRelease{}}
	if out.Installed == nil {
		out.Installed = []string{}
	}
	have := map[string]bool{}
	for _, t := range tags {
		have[t] = true
	}
	out.BundledTag, out.Bundled = bundledVersion()
	rels, err := s.Miners.Releases(ctx)
	if err != nil {
		out.ReleasesErr = err.Error()
	}
	for _, rel := range rels {
		notes := rel.Body
		if len(notes) > 1500 {
			notes = notes[:1500] + "..."
		}
		out.Available = append(out.Available, minerRelease{Tag: rel.Tag, Name: rel.Name, Prerelease: rel.Prerelease, Published: rel.Published, Notes: notes, Installed: have[rel.Tag]})
	}
	writeJSON(w, out)
}

// bundledVersion meldet, ob eine mitgelieferte Version im Image vorhanden ist.
func bundledVersion() (string, bool) {
	t, err := os.Readlink("/opt/minenewpeon/miners/bfgminer/current")
	return t, err == nil
}

func (s *Server) minerAction(w http.ResponseWriter, r *http.Request, run func(ctx context.Context, tag string) error) {
	if s.Miners == nil {
		http.Error(w, "Miner-Verwaltung nicht aktiv", http.StatusNotFound)
		return
	}
	var in struct {
		Tag string `json:"tag"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&in); err != nil || in.Tag == "" {
		http.Error(w, "Tag fehlt", http.StatusBadRequest)
		return
	}
	if s.Miners.Busy() {
		http.Error(w, "Es läuft bereits ein Vorgang", http.StatusConflict)
		return
	}
	// Der Vorgang dauert (Download, Neustart) und läuft unabhängig von der Anfrage weiter.
	s.Update.MarkStarted()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		_ = run(ctx, in.Tag)
	}()
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, map[string]bool{"started": true})
}

func (s *Server) minerInstall(w http.ResponseWriter, r *http.Request) {
	s.minerAction(w, r, func(ctx context.Context, tag string) error { return s.Miners.Install(ctx, tag) })
}

func (s *Server) minerActivate(w http.ResponseWriter, r *http.Request) {
	s.minerAction(w, r, func(ctx context.Context, tag string) error { return s.Miners.Activate(ctx, tag) })
}

type updateOut struct {
	update.Info
	Status update.Status `json:"status"`
	Err    string        `json:"error,omitempty"`
}

// updateInfo meldet, ob eine neuere Version da ist, und den Stand eines laufenden Updates.
func (s *Server) updateInfo(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		http.Error(w, "Update nicht aktiv", http.StatusNotFound)
		return
	}
	out := updateOut{Status: s.Update.Status()}
	if s.Update.Busy() { // während des Updates keine zweite Abfrage starten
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

// updateInstall startet das Update im Hintergrund. Der Fortschritt steht unter GET /api/update.
func (s *Server) updateInstall(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		http.Error(w, "Update nicht aktiv", http.StatusNotFound)
		return
	}
	if s.Update.Busy() {
		http.Error(w, "ein Update läuft bereits", http.StatusConflict)
		return
	}
	var in struct {
		Tag string `json:"tag"`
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
		if err := s.Update.Install(ctx, in.Tag); err != nil {
			log.Printf("update: %v", err)
		}
	}()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(`{"state":"started"}`))
}

// updateUpload accepts an update file from the browser (multipart: optional "sums" and "sig", then "file"),
// stores it on the data partition and installs it in the background. Progress is shown by GET /api/update.
func (s *Server) updateUpload(w http.ResponseWriter, r *http.Request) {
	if s.Update == nil {
		http.Error(w, "update is not active", http.StatusNotFound)
		return
	}
	if s.Update.Busy() {
		http.Error(w, "an update is already running", http.StatusConflict)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, update.MaxUpload+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "expected a multipart upload", http.StatusBadRequest)
		return
	}
	var sums, sig []byte
	var staged, name string
	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		switch p.FormName() {
		case "sums", "sig":
			b, _ := io.ReadAll(io.LimitReader(p, 8192))
			if p.FormName() == "sums" {
				sums = b
			} else {
				sig = b
			}
		case "file":
			if staged != "" {
				os.Remove(staged)
			}
			name = p.FileName()
			staged, err = s.Update.StageUpload(p)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
	}
	if staged == "" {
		http.Error(w, "no file in the upload", http.StatusBadRequest)
		return
	}
	s.Update.MarkStarted()
	go func() {
		if err := s.Update.InstallStaged(staged, name, sums, sig); err != nil {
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
