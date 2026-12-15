package miner

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/Franselbaer/MineNewPeon/internal/cgminerapi"
	"github.com/Franselbaer/MineNewPeon/internal/config"
)

// cgminerLike covers bfgminer, cgminer and sgminer: same JSON configuration, same API.
type cgminerLike struct {
	name    string
	runDir  string
	apiAddr string
	client  cgminerapi.Client
}

func newCgminerLike(name, runDir, apiAddr string) *cgminerLike {
	if apiAddr == "" {
		apiAddr = "127.0.0.1:4028"
	}
	return &cgminerLike{name: name, runDir: runDir, apiAddr: apiAddr, client: cgminerapi.Client{Addr: apiAddr}}
}

func (c *cgminerLike) Name() string { return c.name }

func (c *cgminerLike) Prepare(cfg config.Config) ([]string, error) {
	host, port, err := net.SplitHostPort(c.apiAddr)
	if err != nil {
		return nil, err
	}
	type pool struct {
		URL  string `json:"url"`
		User string `json:"user"`
		Pass string `json:"pass"`
	}
	var pools []pool
	for _, p := range cfg.Pools {
		if p.Enabled && p.URL != "" {
			pools = append(pools, pool{p.URL, p.User, p.Pass})
		}
	}
	conf := map[string]any{
		"pools":         pools,
		"api-listen":    true,
		"api-port":      port,
		"api-allow":     "R:" + host, // local only, read only: the daemon only queries the status
		"api-network":   false,
		"failover-only": false,
		"log-interval":  "5",
		"expiry":        "120",
	}
	b, err := json.MarshalIndent(conf, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(c.runDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(c.runDir, c.name+".conf")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return nil, err
	}
	if !cfg.Miner.AllowCPU {
		if a, ok := cpuArg(cfg.Miner.Args); ok {
			return nil, fmt.Errorf("CPU mining is not allowed (argument %q): constant load too high for the target devices", a)
		}
	}
	argv := []string{cfg.Miner.Binary, "--text-only", "--config", path}
	argv = append(argv, cfg.Miner.Args...)
	if !hasScanArg(cfg.Miner.Args) {
		// BFGMiner only finds a few devices by itself. USB serial sticks such as Block Erupter, AMU or
		// Antminer U1 to U3 (CP210x) are only probed when told to ("-S all"); without it the list stays empty.
		argv = append(argv, "-S", "all")
	}
	return argv, nil
}

// hasScanArg reports whether the user chose a device scan mode themselves (-S, --scan-serial, --scan-device, --devscan).
func hasScanArg(args []string) bool {
	for _, a := range args {
		switch {
		case a == "-S", a == "--scan-serial", a == "--scan-device", a == "--devscan",
			strings.HasPrefix(a, "--scan-serial="), strings.HasPrefix(a, "--scan-device="), strings.HasPrefix(a, "--devscan="):
			return true
		}
	}
	return false
}

// cpuArg reports an argument that switches on or configures CPU mining (-S cpu:auto, --cpu-threads, ...).
// The miner build always contains CPU mining; the daemon makes sure it is never enabled.
func cpuArg(args []string) (string, bool) {
	for _, a := range args {
		if strings.Contains(strings.ToLower(a), "cpu") {
			return a, true
		}
	}
	return "", false
}

func (c *cgminerLike) Version(ctx context.Context) (string, error) {
	r, err := c.client.Call(ctx, "version")
	if err != nil {
		return "", err
	}
	rows, _ := cgminerapi.Rows(r, "VERSION")
	if len(rows) == 0 {
		return "", nil
	}
	for _, k := range []string{"BFGMiner", "CGMiner", "SGMiner"} {
		if v := cgminerapi.Str(rows[0], k); v != "" {
			return c.name + " " + v, nil
		}
	}
	return c.name, nil
}

func (c *cgminerLike) Summary(ctx context.Context) (Summary, error) {
	r, err := c.client.Call(ctx, "summary")
	if err != nil {
		return Summary{}, err
	}
	rows, _ := cgminerapi.Rows(r, "SUMMARY")
	if len(rows) == 0 {
		return Summary{}, nil
	}
	m := rows[0]
	return Summary{
		MHS:         cgminerapi.Float(m, "MHS av"),
		Accepted:    int64(cgminerapi.Float(m, "Accepted")),
		Rejected:    int64(cgminerapi.Float(m, "Rejected")),
		HWErrors:    int64(cgminerapi.Float(m, "Hardware Errors")),
		BestShare:   cgminerapi.Float(m, "Best Share"),
		UptimeSecs:  int64(cgminerapi.Float(m, "Elapsed")),
		FoundBlocks: int64(cgminerapi.Float(m, "Found Blocks")),
	}, nil
}

func (c *cgminerLike) Devices(ctx context.Context) ([]Device, error) {
	r, err := c.client.Call(ctx, "devs")
	if err != nil {
		return nil, err
	}
	rows, _ := cgminerapi.Rows(r, "DEVS")
	var out []Device
	for _, m := range rows {
		name := cgminerapi.Str(m, "Name")
		if name == "" {
			name = cgminerapi.Str(m, "ID")
		}
		out = append(out, Device{
			Name:     name,
			ID:       int(cgminerapi.Float(m, "ID", "PGA", "GPU")),
			Temp:     cgminerapi.Float(m, "Temperature"),
			MHS:      cgminerapi.Float(m, "MHS av"),
			Accepted: int64(cgminerapi.Float(m, "Accepted")),
			Rejected: int64(cgminerapi.Float(m, "Rejected")),
			Errors:   int64(cgminerapi.Float(m, "Hardware Errors")),
			Utility:  cgminerapi.Float(m, "Utility"),
			LastSeen: int64(cgminerapi.Float(m, "Last Share Time")),
		})
	}
	return out, nil
}

func (c *cgminerLike) Pools(ctx context.Context) ([]PoolStatus, error) {
	r, err := c.client.Call(ctx, "pools")
	if err != nil {
		return nil, err
	}
	rows, _ := cgminerapi.Rows(r, "POOLS")
	var out []PoolStatus
	for _, m := range rows {
		sel, _ := m["Stratum Active"].(bool)
		out = append(out, PoolStatus{
			URL:        cgminerapi.Str(m, "URL"),
			User:       cgminerapi.Str(m, "User"),
			Status:     cgminerapi.Str(m, "Status"),
			Priority:   int(cgminerapi.Float(m, "Priority")),
			GetWorks:   int64(cgminerapi.Float(m, "Getworks")),
			Accepted:   int64(cgminerapi.Float(m, "Accepted")),
			Rejected:   int64(cgminerapi.Float(m, "Rejected")),
			Discarded:  int64(cgminerapi.Float(m, "Discarded")),
			LastShare:  int64(cgminerapi.Float(m, "Last Share Time")),
			BestShare:  cgminerapi.Float(m, "Best Share"),
			IsSelected: sel,
		})
	}
	return out, nil
}
