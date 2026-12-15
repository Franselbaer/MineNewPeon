// Package miner defines the exchangeable miner interface.
package miner

import (
	"context"
	"fmt"

	"github.com/Franselbaer/MineNewPeon/internal/config"
)

type Summary struct {
	MHS         float64 // average hashrate, MH/s
	Accepted    int64
	Rejected    int64
	HWErrors    int64
	BestShare   float64
	UptimeSecs  int64
	FoundBlocks int64 // the miner's own counter, starts at 0 with every start of the miner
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
	LastSeen int64 // Unix time of the last share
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

// Backend encapsulates everything miner-specific: command line, configuration file and status query.
type Backend interface {
	Name() string
	// Prepare writes the configuration of the miner and returns the command (program and arguments).
	Prepare(cfg config.Config) (argv []string, err error)
	Version(ctx context.Context) (string, error)
	Summary(ctx context.Context) (Summary, error)
	Devices(ctx context.Context) ([]Device, error)
	Pools(ctx context.Context) ([]PoolStatus, error)
}

// New chooses the backend from the configuration.
func New(cfg config.Config, runDir string) (Backend, error) {
	switch cfg.Miner.Backend {
	case "", "bfgminer", "cgminer", "sgminer":
		name := cfg.Miner.Backend
		if name == "" {
			name = "bfgminer"
		}
		return newCgminerLike(name, runDir, cfg.Miner.APIAddr), nil
	default:
		return nil, fmt.Errorf("unknown miner backend %q", cfg.Miner.Backend)
	}
}
