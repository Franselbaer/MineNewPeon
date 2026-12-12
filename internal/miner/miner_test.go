package miner

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Franselbaer/MineNewPeon/internal/config"
)

func TestPrepareWritesConfig(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Miner.Args = []string{"-S", "all"}
	cfg.Pools = []config.Pool{
		{URL: "stratum+tcp://a:3333", User: "u", Pass: "x", Enabled: true},
		{URL: "stratum+tcp://off:1", Enabled: false},
	}
	b, err := New(cfg, dir)
	if err != nil {
		t.Fatal(err)
	}
	argv, err := b.Prepare(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if argv[0] != "bfgminer" || argv[len(argv)-1] != "all" {
		t.Fatalf("argv %v", argv)
	}
	raw, err := os.ReadFile(dir + "/bfgminer.conf")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Pools []map[string]string `json:"pools"`
		Port  string              `json:"api-port"`
		Allow string              `json:"api-allow"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Pools) != 1 || got.Port != "4028" || !strings.HasPrefix(got.Allow, "R:127.0.0.1") {
		t.Fatalf("config %s", raw)
	}
}

func TestUnknownBackend(t *testing.T) {
	cfg := config.Defaults()
	cfg.Miner.Backend = "doesnotexist"
	if _, err := New(cfg, t.TempDir()); err == nil {
		t.Fatal("error expected")
	}
}

func TestCPUArgsRefused(t *testing.T) {
	for _, args := range [][]string{{"-S", "cpu:auto"}, {"--cpu-threads", "1"}, {"-S", "CPU:auto"}, {"--enable-cpumining"}} {
		if _, ok := cpuArg(args); !ok {
			t.Errorf("%v not recognised", args)
		}
	}
	for _, args := range [][]string{nil, {"-S", "noauto"}, {"-S", "antminer:/dev/ttyUSB0"}} {
		if a, ok := cpuArg(args); ok {
			t.Errorf("%v wrongly recognised as CPU (%s)", args, a)
		}
	}
}

func TestScanAllByDefault(t *testing.T) {
	cfg := config.Defaults()
	b, err := New(cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	argv, err := b.Prepare(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(argv); n < 2 || argv[n-2] != "-S" || argv[n-1] != "all" {
		t.Fatalf("expected -S all by default, got %v", argv)
	}
	// an explicit choice by the user wins and is not extended
	for _, args := range [][]string{{"-S", "noauto"}, {"--scan-serial", "/dev/ttyUSB0"}, {"--scan-serial=all"}, {"--devscan", "noauto"}} {
		cfg.Miner.Args = args
		argv, err = b.Prepare(cfg)
		if err != nil {
			t.Fatal(err)
		}
		cnt := 0
		for _, a := range argv {
			if a == "all" {
				cnt++
			}
		}
		if len(args) == 2 && args[1] == "noauto" && cnt != 0 || cnt > 1 {
			t.Fatalf("args %v became %v", args, argv)
		}
	}
}
