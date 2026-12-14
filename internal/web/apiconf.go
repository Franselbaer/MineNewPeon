package web

// Settings page "Api": switch the interface on, limits, and token management. These handlers sit behind the browser
// sign-in; the interface itself (apiv1.go) uses tokens.

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Franselbaer/MineNewPeon/internal/config"
)

const maxAPITokens = 10

type apiTokenOut struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Scope    string    `json:"scope"`
	Hint     string    `json:"hint"`
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"last_used,omitzero"`
}

type apiConfOut struct {
	Enabled        bool          `json:"enabled"`
	MetricsEnabled bool          `json:"metrics_enabled"`
	CacheSecs      int           `json:"cache_secs"`
	RateLimit      int           `json:"rate_limit"`
	RateLimitAnon  int           `json:"rate_limit_anon"`
	HTTPS          bool          `json:"https"`
	Tokens         []apiTokenOut `json:"tokens"`
}

func (s *Server) apiConf(w http.ResponseWriter, r *http.Request) {
	c := s.Cfg.Get()
	out := apiConfOut{Enabled: c.API.Enabled, MetricsEnabled: c.API.MetricsEnabled, CacheSecs: c.API.CacheSecs, RateLimit: c.API.RateLimit, RateLimitAnon: c.API.RateLimitAnon, HTTPS: c.TLSEnabled, Tokens: []apiTokenOut{}}
	for _, t := range c.API.Tokens {
		out.Tokens = append(out.Tokens, apiTokenOut{ID: t.ID, Name: t.Name, Scope: t.Scope, Hint: t.Hint, Created: t.Created, LastUsed: s.api.lastUsed(t.ID)})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, out)
}

type apiConfIn struct {
	Enabled        bool `json:"enabled"`
	MetricsEnabled bool `json:"metrics_enabled"`
	CacheSecs      int  `json:"cache_secs"`
	RateLimit      int  `json:"rate_limit"`
	RateLimitAnon  int  `json:"rate_limit_anon"`
}

func (s *Server) setAPIConf(w http.ResponseWriter, r *http.Request) {
	var in apiConfIn
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	switch {
	case in.CacheSecs < 5 || in.CacheSecs > 3600:
		http.Error(w, "cache time: 5 to 3600 seconds", http.StatusBadRequest)
		return
	case in.RateLimit < 0 || in.RateLimit > 6000:
		http.Error(w, "limit per token: 0 (no limit) to 6000 requests per minute", http.StatusBadRequest)
		return
	case in.RateLimitAnon < 1 || in.RateLimitAnon > 600:
		http.Error(w, "limit without token: 1 to 600 requests per minute", http.StatusBadRequest)
		return
	}
	err := s.Cfg.Update(func(c *config.Config) {
		c.API.Enabled, c.API.MetricsEnabled = in.Enabled, in.MetricsEnabled
		c.API.CacheSecs, c.API.RateLimit, c.API.RateLimitAnon = in.CacheSecs, in.RateLimit, in.RateLimitAnon
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

func randomID(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// createAPIToken makes a new token. The token is in the answer exactly once; only its hash is stored.
func (s *Server) createAPIToken(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name  string `json:"name"`
		Scope string `json:"scope"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Scope == "" {
		in.Scope = "read"
	}
	if in.Scope != "read" {
		// "write" is prepared in the data model, but there is nothing to write yet.
		http.Error(w, "only the scope \"read\" is available", http.StatusBadRequest)
		return
	}
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 40 || strings.ContainsAny(in.Name, "\r\n\t\x00") {
		http.Error(w, "name: 1 to 40 characters", http.StatusBadRequest)
		return
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		http.Error(w, "no random numbers", http.StatusInternalServerError)
		return
	}
	token := "mnp_" + base64.RawURLEncoding.EncodeToString(raw)
	id, err := randomID(6)
	if err != nil {
		http.Error(w, "no random numbers", http.StatusInternalServerError)
		return
	}
	t := config.APIToken{ID: id, Name: in.Name, Scope: in.Scope, Hash: hashToken(token), Hint: token[len(token)-4:], Created: time.Now().UTC().Truncate(time.Second)}
	full := false
	err = s.Cfg.Update(func(c *config.Config) {
		if len(c.API.Tokens) >= maxAPITokens {
			full = true
			return
		}
		c.API.Tokens = append(c.API.Tokens, t)
	})
	if full {
		http.Error(w, "at most 10 tokens: revoke one first", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]any{"id": id, "name": t.Name, "scope": t.Scope, "token": token})
}

func (s *Server) revokeAPIToken(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	found := false
	err := s.Cfg.Update(func(c *config.Config) {
		keep := c.API.Tokens[:0:0]
		for _, t := range c.API.Tokens {
			if t.ID == id {
				found = true
				continue
			}
			keep = append(keep, t)
		}
		c.API.Tokens = keep
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !found {
		http.Error(w, "unknown token", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// certPEM hands out the device certificate so that monitoring tools can be set up to check it.
func (s *Server) certPEM(w http.ResponseWriter, r *http.Request) {
	if s.TLS == nil || len(s.TLS.CertPEM()) == 0 {
		http.Error(w, "HTTPS is turned off", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="minenewpeon.pem"`)
	_, _ = w.Write(s.TLS.CertPEM())
}
