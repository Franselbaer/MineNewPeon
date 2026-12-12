// Package miner definiert die austauschbare Miner-Schnittstelle.
package miner

import (
	"context"
	"fmt"

	"github.com/Franselbaer/MineNewPeon/internal/config"
)

type Summary struct {
	MHS        float64 // Hashrate im Mittel, MH/s
	Accepted   int64
	Rejected   int64
	HWErrors   int64
	BestShare  float64
	UptimeSecs int64
}

type Device struct {
	Name     string
	ID       int
	Temp     float64
	MHS      float64
	Accepted int64
	Rejected int64
	Errors   int64
	Utility  float64
	LastSeen int64 // Unix-Zeit des letzten Shares
}

type PoolStatus struct {
	URL        string
	User       string
	Status     string
	Priority   int
	GetWorks   int64
	Accepted   int64
	Rejected   int64
	Discarded  int64
	LastShare  int64
	BestShare  float64
	IsSelected bool
}

// Backend kapselt alles Minerspezifische: Aufruf, Konfigurationsdatei und Statusabfrage.
type Backend interface {
	Name() string
	// Prepare schreibt die Konfiguration des Miners und liefert den Aufruf (Programm und Argumente).
	Prepare(cfg config.Config) (argv []string, err error)
	Version(ctx context.Context) (string, error)
	Summary(ctx context.Context) (Summary, error)
	Devices(ctx context.Context) ([]Device, error)
	Pools(ctx context.Context) ([]PoolStatus, error)
}

// New wählt das Backend anhand der Konfiguration.
func New(cfg config.Config, runDir string) (Backend, error) {
	switch cfg.Miner.Backend {
	case "", "bfgminer", "cgminer", "sgminer":
		name := cfg.Miner.Backend
		if name == "" {
			name = "bfgminer"
		}
		return newCgminerLike(name, runDir, cfg.Miner.APIAddr), nil
	default:
		return nil, fmt.Errorf("unbekanntes Miner-Backend %q", cfg.Miner.Backend)
	}
}
