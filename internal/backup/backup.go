// Package backup exports and restores the settings a user has made: pools, time zone, expected values, miner arguments and
// the password hash. It is the way to keep the settings across a new image, because writing a new SD card also replaces the
// data partition. The file contains pool logins and the password hash and must be kept private.
package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/Franselbaer/MineNewPeon/internal/config"
)

// Format names the kind of file, Version is the layout of the settings. A file with a higher version comes from a newer
// MineNewPeon and is refused, because it may carry settings this version cannot read.
const (
	Format  = "minenewpeon-backup"
	Version = 1
)

// MaxSize is the largest backup file that is read.
const MaxSize = 1 << 16

// Settings is the part of the configuration that is exported. Device and installation specific values (listen
// addresses, paths, the miner binary) stay out: they belong to the image, not to the user.
type Settings struct {
	Pools           []config.Pool `json:"pools"`
	MinerArgs       []string      `json:"miner_args"`
	Timezone        string        `json:"timezone"`
	Language        string        `json:"language"`
	ExpectedDevices int           `json:"expected_devices"`
	ExpectedMHs     float64       `json:"expected_mhs"`
	PasswordHash    string        `json:"password_hash"`
}

// File is the content of a backup file.
type File struct {
	Format     string   `json:"format"`
	Version    int      `json:"version"`
	Created    string   `json:"created"`
	AppVersion string   `json:"app_version"`
	Settings   Settings `json:"settings"`
}

// Export builds the backup file for the configuration c.
func Export(c config.Config, appVersion string, now time.Time) ([]byte, error) {
	f := File{
		Format:     Format,
		Version:    Version,
		Created:    now.UTC().Format(time.RFC3339),
		AppVersion: appVersion,
		Settings: Settings{
			Pools:           c.Pools,
			MinerArgs:       c.Miner.Args,
			Timezone:        c.Timezone,
			Language:        c.Language,
			ExpectedDevices: c.ExpectedDevices,
			ExpectedMHs:     c.ExpectedMHs,
			PasswordHash:    c.PasswordHash,
		},
	}
	return json.MarshalIndent(f, "", "  ")
}

// Parse reads and checks a backup file. Nothing is applied here. Unknown fields are ignored so that a file of the same
// version with extra data still loads.
func Parse(b []byte) (Settings, error) {
	if len(b) > MaxSize {
		return Settings{}, errors.New("backup file is too large")
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return Settings{}, fmt.Errorf("not a backup file: %w", err)
	}
	if f.Format != Format {
		return Settings{}, errors.New("not a MineNewPeon backup file")
	}
	if f.Version < 1 || f.Version > Version {
		return Settings{}, fmt.Errorf("the backup has version %d, this MineNewPeon reads up to version %d (update it first)", f.Version, Version)
	}
	s := f.Settings
	if len(s.Pools) > 4 {
		return Settings{}, errors.New("backup has more than four pools")
	}
	for i := range s.Pools {
		s.Pools[i].URL = strings.TrimSpace(s.Pools[i].URL)
		if s.Pools[i].URL == "" {
			s.Pools[i].Enabled = false
			continue
		}
		if !config.ValidPoolURL(s.Pools[i].URL) {
			return Settings{}, fmt.Errorf("invalid pool URL in the backup: %s", s.Pools[i].URL)
		}
	}
	if s.Timezone != "" {
		if _, err := time.LoadLocation(s.Timezone); err != nil {
			return Settings{}, errors.New("unknown time zone in the backup")
		}
	}
	if len(s.Language) > 8 {
		return Settings{}, errors.New("invalid language in the backup")
	}
	if s.ExpectedDevices < 0 || s.ExpectedMHs < 0 {
		return Settings{}, errors.New("negative expected values in the backup")
	}
	if len(s.MinerArgs) > 50 {
		return Settings{}, errors.New("too many miner arguments in the backup")
	}
	for _, a := range s.MinerArgs {
		if len(a) > 200 || strings.IndexFunc(a, unicode.IsControl) >= 0 {
			return Settings{}, errors.New("invalid miner argument in the backup")
		}
	}
	if s.PasswordHash != "" {
		p := strings.Split(s.PasswordHash, "$")
		if len(p) != 4 || p[0] != "pbkdf2-sha256" {
			return Settings{}, errors.New("invalid password hash in the backup")
		}
	}
	return s, nil
}

// Apply writes the settings into c. The password hash is only taken when the backup has one; the password then counts as
// chosen by the user (no default password). Fields that were not exported stay as they are.
//
// Miner arguments are taken over only when trusted is true, that is for a file on the boot partition, which needs access to
// the card. A file uploaded through the web interface never changes them: arguments are passed to the miner unchanged
// (they can open its API to the network or load other configuration), and the interface has no other way to set them.
func Apply(c *config.Config, s Settings, trusted bool) {
	c.Pools = append([]config.Pool(nil), s.Pools...)
	if trusted {
		c.Miner.Args = append([]string(nil), s.MinerArgs...)
	}
	if s.Timezone != "" {
		c.Timezone = s.Timezone
	}
	if s.Language != "" {
		c.Language = s.Language
	}
	c.ExpectedDevices, c.ExpectedMHs = s.ExpectedDevices, s.ExpectedMHs
	if s.PasswordHash != "" {
		c.PasswordHash, c.PasswordDefault = s.PasswordHash, false
	}
}
