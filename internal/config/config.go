// Package config reads and writes the configuration of MineNewPeon.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/sv2"
)

// APIToken is a token of the monitoring interface. Only the SHA-256 of the token is stored; the token itself is shown once
// when it is created.
type APIToken struct {
	ID string `json:"id"`

	Name string `json:"name"`

	// Scope is "read" (the only one in use today) or "write" (prepared).
	Scope string `json:"scope"`

	// Hash is the SHA-256 of the token, hex.
	Hash string `json:"hash"`

	// Hint is the last four characters of the token, to tell tokens apart.
	Hint string `json:"hint"`

	Created time.Time `json:"created"`
}

// API holds the settings of the monitoring interface (/api/v1).
type API struct {
	// Enabled switches the REST interface (/api/v1) on.
	Enabled bool `json:"enabled"`

	// MetricsEnabled switches /metrics (Prometheus) on, independent of the REST interface. Both use the same tokens.
	MetricsEnabled bool `json:"metrics_enabled"`

	// CacheSecs is how long a status snapshot is served from memory (one query to the miner per interval at most).
	CacheSecs int `json:"cache_secs"`

	// RateLimit is the number of requests per minute and token (0: no limit).
	RateLimit int `json:"rate_limit"`

	// RateLimitAnon is the number of requests per minute and address without a valid token.
	RateLimitAnon int `json:"rate_limit_anon"`

	Tokens []APIToken `json:"tokens"`
}

// Syslog is the remote syslog host the logs are copied to.
type Syslog struct {
	Enabled bool `json:"enabled"`
	// Host is a name or an address; Port defaults to 514; Proto is "udp" or "tcp".
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Proto string `json:"proto"`
	// Shares: also send the lines of the miner for accepted shares (they show that the miner is alive).
	Shares bool `json:"shares"`
	// Name identifies this device in the messages. Empty: its IP address.
	Name string `json:"name"`
}

type Pool struct {
	URL     string `json:"url"`
	User    string `json:"user"`
	Pass    string `json:"pass"`
	Enabled bool   `json:"enabled"`
}

type Miner struct {
	// Backend: "bfgminer" (default), "cgminer", "sgminer" or another adapter.
	Backend string `json:"backend"`
	Binary  string `json:"binary"`
	APIAddr string `json:"api_addr"`
	// Args are passed to the miner unchanged (e.g. device selection).
	Args []string `json:"args"`
	// AllowCPU allows CPU mining arguments. For tests only: devices like the Raspberry Pi cannot take the constant load.
	AllowCPU bool `json:"allow_cpu_mining"`
}

type Config struct {
	Listen          string  `json:"listen"`
	StateDir        string  `json:"state_dir"`
	Miner           Miner   `json:"miner"`
	Pools           []Pool  `json:"pools"`
	PasswordHash    string  `json:"password_hash"`
	Timezone        string  `json:"timezone"`
	Language        string  `json:"language"`
	ExpectedDevices int     `json:"expected_devices"`
	ExpectedMHs     float64 `json:"expected_mhs"`
	// PowerActions allows reboot and shutdown through the interface.
	PowerActions bool `json:"power_actions"`
	// PasswordFile: file with an initial password that is read and deleted on the first start.
	PasswordFile string `json:"password_file"`
	// BackupFile: backup file (see package backup) that is restored and deleted on the first start. It lies on the boot
	// partition, next to the password file, so that settings survive writing a new image.
	BackupFile string `json:"backup_file"`
	// DefaultPassword allows the fixed default password on the first start when there is no password file.
	// Off: a random password in initial-password instead.
	DefaultPassword bool `json:"default_password"`
	// PasswordDefault is true as long as the default password applies. Then the server blocks everything except the password change.
	PasswordDefault bool `json:"password_default"`
	// ListenTLS is the address of the HTTPS listener (default ":443").
	ListenTLS string `json:"listen_tls"`
	// HTTPRedirect redirects HTTP on "listen" to HTTPS with 308 (default true).
	HTTPRedirect bool `json:"http_redirect"`
	// TLSEnabled switches HTTPS on (default true). Off: HTTP only, no redirect.
	TLSEnabled bool `json:"tls_enabled"`
	// API is the monitoring interface (/api/v1, token protected, off by default).
	API API `json:"api"`
	// Syslog is the remote syslog host (off by default).
	Syslog Syslog `json:"syslog"`
	// UpdateBeta offers beta and rc releases in the software update (off by default).
	UpdateBeta bool `json:"update_beta"`
}

// Store protects the configuration against concurrent access and saves it atomically.
type Store struct {
	mu   sync.Mutex
	path string
	cfg  Config
}

func Defaults() Config {
	c := Config{
		Listen:   ":80",
		StateDir: "/var/lib/minenewpeon",
		Miner:    Miner{Backend: "bfgminer", Binary: "bfgminer", APIAddr: "127.0.0.1:4028"},
		Timezone: "Europe/Berlin",
		Language: "en",
	}
	c.ListenTLS, c.HTTPRedirect, c.TLSEnabled = ":443", true, true
	c.API = API{CacheSecs: 300, RateLimit: 60, RateLimitAnon: 10}
	c.Syslog = Syslog{Port: 514, Proto: "udp", Shares: true}
	c.PasswordFile = "/boot/firmware/minenewpeon-password"
	c.BackupFile = "/boot/firmware/minenewpeon-backup.json"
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
	c.API.Tokens = append([]APIToken(nil), s.cfg.API.Tokens...)
	return c
}

// Update changes the configuration under a lock and saves it.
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

// ValidPoolURL says whether u has a scheme the miner can use and contains no whitespace or quotes. A Stratum V2 pool
// (served by the translator proxy) also needs the key of the pool in the URL.
func ValidPoolURL(u string) bool {
	if sv2.IsV2(u) {
		_, err := sv2.ParseURL(u)
		return err == nil
	}
	for _, p := range []string{"stratum+tcp://", "stratum+ssl://", "stratum+tls://", "http://", "https://"} {
		if strings.HasPrefix(u, p) && len(u) > len(p) && !strings.ContainsAny(u, " \t\r\n\"") {
			return true
		}
	}
	return false
}
