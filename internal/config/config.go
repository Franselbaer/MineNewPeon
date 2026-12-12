// Package config liest und schreibt die Konfiguration von MineNewPeon.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

type Pool struct {
	URL     string `json:"url"`
	User    string `json:"user"`
	Pass    string `json:"pass"`
	Enabled bool   `json:"enabled"`
}

type Miner struct {
	// Backend: "bfgminer" (Standard), "cgminer", "sgminer" oder ein weiterer Adapter.
	Backend string `json:"backend"`
	Binary  string `json:"binary"`
	APIAddr string `json:"api_addr"`
	// Args werden unverändert an den Miner übergeben (z. B. Geräteauswahl).
	Args []string `json:"args"`
	// AllowCPU erlaubt CPU-Mining-Argumente. Nur für Tests: Geräte wie der Raspberry Pi halten die Dauerlast nicht aus.
	AllowCPU bool `json:"allow_cpu_mining"`
}

type Config struct {
	Listen   string `json:"listen"`
	StateDir string `json:"state_dir"`
	// ReleasesRepo ist der Fork, aus dem Miner-Versionen geladen werden.
	ReleasesRepo    string  `json:"releases_repo"`
	Miner           Miner   `json:"miner"`
	Pools           []Pool  `json:"pools"`
	PasswordHash    string  `json:"password_hash"`
	Timezone        string  `json:"timezone"`
	Language        string  `json:"language"`
	ExpectedDevices int     `json:"expected_devices"`
	ExpectedMHs     float64 `json:"expected_mhs"`
	// PowerActions erlaubt Reboot und Shutdown über die Oberfläche.
	PowerActions bool `json:"power_actions"`
	// PasswordFile: Datei mit einem Anfangspasswort, die beim ersten Start gelesen und gelöscht wird.
	PasswordFile string `json:"password_file"`
	// DefaultPassword erlaubt beim ersten Start das feste Standardpasswort, wenn keine Passwortdatei vorliegt.
	// Aus: stattdessen zufälliges Passwort in initial-password.
	DefaultPassword bool `json:"default_password"`
	// PasswordDefault ist wahr, solange das Standardpasswort gilt. Dann sperrt der Server alles außer der Passwortänderung.
	PasswordDefault bool `json:"password_default"`
	// ListenTLS ist die Adresse des HTTPS-Listeners (Standard ":443").
	ListenTLS string `json:"listen_tls"`
	// HTTPRedirect leitet HTTP auf "listen" per 308 auf HTTPS um (Standard true).
	HTTPRedirect bool `json:"http_redirect"`
	// TLSEnabled schaltet HTTPS ein (Standard true). Aus: nur HTTP, kein Redirect.
	TLSEnabled bool `json:"tls_enabled"`
}

// Store schützt die Konfiguration bei gleichzeitigem Zugriff und speichert sie atomar.
type Store struct {
	mu   sync.Mutex
	path string
	cfg  Config
}

func Defaults() Config {
	c := Config{
		Listen:       ":80",
		StateDir:     "/var/lib/minenewpeon",
		ReleasesRepo: "Franselbaer/bfgminer",
		Miner:        Miner{Backend: "bfgminer", Binary: "bfgminer", APIAddr: "127.0.0.1:4028"},
		Timezone:     "Europe/Berlin",
		Language:     "en",
	}
	c.ListenTLS, c.HTTPRedirect, c.TLSEnabled = ":443", true, true
	c.PasswordFile = "/boot/firmware/minenewpeon-password"
	c.DefaultPassword = true
	return c
}

func Load(path string) (*Store, error) {
	s := &Store{path: path, cfg: Defaults()}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.cfg); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.cfg
	c.Pools = append([]Pool(nil), s.cfg.Pools...)
	c.Miner.Args = append([]string(nil), s.cfg.Miner.Args...)
	return c
}

// Update ändert die Konfiguration unter Sperre und speichert sie.
func (s *Store) Update(fn func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg
	fn(&next)
	b, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.cfg = next
	return nil
}
