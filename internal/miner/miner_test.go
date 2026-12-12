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
		t.Fatalf("Konfig %s", raw)
	}
}

func TestUnknownBackend(t *testing.T) {
	cfg := config.Defaults()
	cfg.Miner.Backend = "gibtsnicht"
	if _, err := New(cfg, t.TempDir()); err == nil {
		t.Fatal("Fehler erwartet")
	}
}

func TestCPUArgsRefused(t *testing.T) {
	for _, args := range [][]string{{"-S", "cpu:auto"}, {"--cpu-threads", "1"}, {"-S", "CPU:auto"}, {"--enable-cpumining"}} {
		if _, ok := cpuArg(args); !ok {
			t.Errorf("%v nicht erkannt", args)
		}
	}
	for _, args := range [][]string{nil, {"-S", "noauto"}, {"-S", "antminer:/dev/ttyUSB0"}} {
		if a, ok := cpuArg(args); ok {
			t.Errorf("%v fälschlich als CPU erkannt (%s)", args, a)
		}
	}
}
