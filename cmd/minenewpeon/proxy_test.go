package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/config"
	"github.com/Franselbaer/MineNewPeon/internal/sv2"
)

const proxyTestKey = "9auqWEzQDVyd2oe1JVGFLMLHZtCo2FFqZwtKA5gd9xbuEu7PH72"

func proxyTestConfig() config.Config {
	return config.Config{
		ExpectedMHs: 5600,
		Pools: []config.Pool{
			{URL: "stratum+tcp://v1.example:3333", User: "a", Pass: "x", Enabled: true},
			{URL: "stratum2+tcp://v2.example:3336/" + proxyTestKey, User: "b.w", Pass: "ignored", Enabled: true},
			{URL: "stratum2+tcp://off.example:3336/" + proxyTestKey, User: "c", Enabled: false},
		},
	}
}

// Without a proxy in the image the V2 pools are left out and the note says so.
func TestApplyProxyWithoutBinary(t *testing.T) {
	old := bundledProxyDir
	bundledProxyDir = t.TempDir()
	defer func() { bundledProxyDir = old }()
	r := &runtime{dir: t.TempDir()}
	c := proxyTestConfig()
	if err := r.applyProxy(&c); err != nil {
		t.Fatal(err)
	}
	if len(c.Pools) != 1 || c.Pools[0].URL != "stratum+tcp://v1.example:3333" {
		t.Fatalf("pools %+v", c.Pools)
	}
	if pi := r.Proxy(); !strings.Contains(pi.Note, "no Stratum V2 proxy") || !pi.Configured || pi.Available || pi.Running || pi.Settings != nil {
		t.Fatalf("proxy info %+v", pi)
	}
}

// With a proxy the miner gets the local entry in the place of the V2 pool and the proxy gets its file and is started.
func TestApplyProxyStartsProxy(t *testing.T) {
	old := bundledProxyDir
	bundledProxyDir = t.TempDir()
	defer func() { bundledProxyDir = old }()
	script := "#!/bin/sh\necho \"proxy started with $@\"\nsleep 30\n"
	if err := os.WriteFile(filepath.Join(bundledProxyDir, "translator_sv2"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &runtime{dir: t.TempDir()}
	defer r.proxy.Stop()
	c := proxyTestConfig()
	if err := r.applyProxy(&c); err != nil {
		t.Fatal(err)
	}
	if pi := r.Proxy(); pi.Note != "" || !pi.Configured || !pi.Available || len(pi.Upstreams) != 1 || pi.Upstreams[0].Host != "v2.example" || pi.Upstreams[0].Port != 3336 || pi.Settings == nil {
		t.Fatalf("proxy info %+v", pi)
	}
	if len(c.Pools) != 2 || c.Pools[0].URL != "stratum+tcp://v1.example:3333" || c.Pools[1].URL != sv2.LocalURL() || !c.Pools[1].Enabled {
		t.Fatalf("pools %+v", c.Pools)
	}
	b, err := os.ReadFile(filepath.Join(r.dir, "translator.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`address = "v2.example"`, `authority_pubkey = "` + proxyTestKey + `"`, `user_identity = "b.w"`, "min_individual_miner_hashrate = 5600000000.0"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("config lacks %q:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "off.example") {
		t.Errorf("a switched-off pool is in the proxy file:\n%s", b)
	}
	if st, _ := os.Stat(filepath.Join(r.dir, "translator.toml")); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(r.ProxyOutput(10), "proxy started with -c "+filepath.Join(r.dir, "translator.toml")) {
		if time.Now().After(deadline) {
			t.Fatalf("proxy output %q", r.ProxyOutput(10))
		}
		time.Sleep(20 * time.Millisecond)
	}
	// no V2 pool left: the proxy is stopped
	c = config.Config{Pools: []config.Pool{{URL: "stratum+tcp://v1.example:3333", Enabled: true}}}
	if err := r.applyProxy(&c); err != nil {
		t.Fatal(err)
	}
	if pi := r.Proxy(); len(c.Pools) != 1 || pi.Configured || pi.Note != "" || pi.Running {
		t.Fatalf("v1 only: %+v %+v", c.Pools, pi)
	}
}

// The miner start waits for the proxy only when the pool list of the miner has the local entry of the proxy.
func TestUsesProxy(t *testing.T) {
	c := proxyTestConfig()
	old := bundledProxyDir
	bundledProxyDir = t.TempDir()
	defer func() { bundledProxyDir = old }()
	r := &runtime{dir: t.TempDir()}
	if err := r.applyProxy(&c); err != nil { // no proxy in the image: the V2 pool is dropped
		t.Fatal(err)
	}
	if usesProxy(c) {
		t.Errorf("no proxy in the image, but usesProxy is true: %+v", c.Pools)
	}
	c = config.Config{Pools: []config.Pool{{URL: "stratum+tcp://v1.example:3333", Enabled: true}}}
	if usesProxy(c) {
		t.Error("V1 pools only")
	}
	c.Pools = append(c.Pools, config.Pool{URL: sv2.LocalURL(), Enabled: false})
	if usesProxy(c) {
		t.Error("local entry switched off")
	}
	c.Pools[1].Enabled = true
	if !usesProxy(c) {
		t.Error("local entry active")
	}
}
