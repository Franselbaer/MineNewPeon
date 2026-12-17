package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidPoolURL(t *testing.T) {
	const key = "9auqWEzQDVyd2oe1JVGFLMLHZtCo2FFqZwtKA5gd9xbuEu7PH72"
	for _, u := range []string{
		"stratum+tcp://pool.example:3333", "stratum+ssl://pool.example:3334", "stratum+tls://pool.example:3334",
		"http://pool.example:80", "https://pool.example",
		"stratum2+tcp://v2.example:3336/" + key, "stratum2+tcp://v2.example/" + key,
	} {
		if !ValidPoolURL(u) {
			t.Errorf("%q rejected", u)
		}
	}
	for _, u := range []string{
		"", "ftp://x", "stratum+tcp://", "stratum+tcp://a b", "stratum+tcp://a\"b",
		"stratum2+tcp://v2.example:3336", "stratum2+tcp://v2.example:3336/short", "stratum2+tcp://", "stratum2+tcp://v2.example/" + key + "x/y",
	} {
		if ValidPoolURL(u) {
			t.Errorf("%q accepted", u)
		}
	}
}

// The remote syslog host is off by default, and a file that sets only some of its fields keeps the other defaults.
func TestSyslogDefaults(t *testing.T) {
	d := Defaults().Syslog
	if d.Enabled || d.Name != "" || d.Port != 514 || d.Proto != "udp" || !d.Shares {
		t.Fatalf("defaults %+v", d)
	}
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"syslog": {"enabled": true, "host": "loghost.example"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	got := st.Get().Syslog
	if !got.Enabled || got.Host != "loghost.example" || got.Port != 514 || got.Proto != "udp" || !got.Shares {
		t.Errorf("loaded %+v", got)
	}
}
