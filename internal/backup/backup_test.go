package backup

import (
	"strings"
	"testing"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/config"
)

const goodHash = "pbkdf2-sha256$1000$c2FsdA$aGFzaA"

func sample() config.Config {
	c := config.Defaults()
	c.Pools = []config.Pool{{URL: "stratum+tcp://pool.example:3333", User: "bc1qexample.rig", Pass: "x", Enabled: true}, {URL: "stratum+tcp://b.example:3333", User: "u"}}
	c.Miner.Args = []string{"-S", "noauto"}
	c.Timezone, c.Language = "Europe/Berlin", "de"
	c.ExpectedDevices, c.ExpectedMHs = 9, 5600
	c.PasswordHash = goodHash
	c.Listen = ":8080" // installation specific, must not travel
	return c
}

func TestRoundTrip(t *testing.T) {
	b, err := Export(sample(), "v0.1.12", time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"created": "2026-12-14T08:00:00Z"`) || strings.Contains(string(b), ":8080") {
		t.Fatalf("unexpected file:\n%s", b)
	}
	s, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	target := config.Defaults()
	target.Listen = ":80"
	Apply(&target, s, true)
	if len(target.Pools) != 2 || target.Pools[0].Pass != "x" || !target.Pools[0].Enabled || target.Pools[1].Enabled {
		t.Fatalf("pools: %+v", target.Pools)
	}
	if target.Listen != ":80" {
		t.Fatal("installation settings must stay")
	}
	if target.Timezone != "Europe/Berlin" || target.Language != "de" || target.ExpectedDevices != 9 || target.ExpectedMHs != 5600 {
		t.Fatalf("settings: %+v", target)
	}
	if target.PasswordHash != goodHash || target.PasswordDefault {
		t.Fatal("password must be taken over and no longer count as default")
	}
	if len(target.Miner.Args) != 2 {
		t.Fatalf("miner args: %v", target.Miner.Args)
	}
}

func TestParseRejects(t *testing.T) {
	file := func(settings string) string {
		return `{"format":"minenewpeon-backup","version":1,"settings":` + settings + `}`
	}
	cases := []struct{ name, in string }{
		{"not json", `hello`},
		{"other format", `{"format":"x","version":1,"settings":{}}`},
		{"newer version", `{"format":"minenewpeon-backup","version":2,"settings":{}}`},
		{"version zero", `{"format":"minenewpeon-backup","version":0,"settings":{}}`},
		{"bad pool url", file(`{"pools":[{"url":"ftp://x","user":"u"}]}`)},
		{"five pools", file(`{"pools":[{"url":"stratum+tcp://a:1"},{"url":"stratum+tcp://b:1"},{"url":"stratum+tcp://c:1"},{"url":"stratum+tcp://d:1"},{"url":"stratum+tcp://e:1"}]}`)},
		{"bad time zone", file(`{"timezone":"Mars/Base"}`)},
		{"negative values", file(`{"expected_devices":-1}`)},
		{"control in arg", file(`{"miner_args":["a\u0000b"]}`)},
		{"bad password", file(`{"password_hash":"plain"}`)},
		{"long language", file(`{"language":"abcdefghijk"}`)},
	}
	for _, c := range cases {
		if _, err := Parse([]byte(c.in)); err == nil {
			t.Errorf("%s must be rejected", c.name)
		}
	}
	if _, err := Parse(make([]byte, MaxSize+1)); err == nil {
		t.Error("oversized file must be rejected")
	}
}

func TestParseKeepsOldPasswordWhenFileHasNone(t *testing.T) {
	s, err := Parse([]byte(`{"format":"minenewpeon-backup","version":1,"settings":{"timezone":"Europe/Berlin"}}`))
	if err != nil {
		t.Fatal(err)
	}
	c := config.Defaults()
	c.PasswordHash, c.PasswordDefault = "existing", true
	Apply(&c, s, false)
	if c.PasswordHash != "existing" || !c.PasswordDefault {
		t.Fatal("a backup without a password hash must not touch the password")
	}
}

func TestApplyUntrustedKeepsMinerArgs(t *testing.T) {
	s := Settings{Pools: []config.Pool{{URL: "stratum+tcp://pool.example:3333", Enabled: true}}, MinerArgs: []string{"--api-listen", "--api-network"}}
	c := config.Defaults()
	c.Miner.Args = []string{"-S", "noauto"}
	Apply(&c, s, false)
	if len(c.Miner.Args) != 2 || c.Miner.Args[0] != "-S" {
		t.Fatalf("a web upload must not change the miner arguments: %v", c.Miner.Args)
	}
	if len(c.Pools) != 1 {
		t.Fatal("pools are still restored")
	}
	Apply(&c, s, true)
	if c.Miner.Args[0] != "--api-listen" {
		t.Fatalf("a file on the boot partition restores them: %v", c.Miner.Args)
	}
}
