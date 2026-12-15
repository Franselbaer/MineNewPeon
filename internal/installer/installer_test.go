package installer

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAlpineArch(t *testing.T) {
	// real output of a Pi 1 (BCM2835): "CPU architecture: 7" despite ARMv6
	pi1 := "processor\t: 0\nmodel name\t: ARMv6-compatible processor rev 7 (v6l)\nBogoMIPS\t: 697.95\nCPU implementer\t: 0x41\nCPU architecture: 7\nHardware\t: BCM2835\n"
	if got := alpineArch("arm", pi1); got != "alpine-armv6" {
		t.Errorf("Pi 1: %s", got)
	}
	pi2 := "processor\t: 0\nmodel name\t: ARMv7 Processor rev 5 (v7l)\nCPU architecture: 7\nHardware\t: BCM2835\n"
	if got := alpineArch("arm", pi2); got != "alpine-armv7" {
		t.Errorf("Pi 2: %s", got)
	}
	if got := alpineArch("arm64", ""); got != "alpine-aarch64" {
		t.Errorf("arm64: %s", got)
	}
	if got := alpineArch("arm", ""); got != "alpine-armv6" {
		t.Errorf("unknown: %s", got)
	}
}

func TestResolveProxy(t *testing.T) {
	dir := t.TempDir()
	if got := ResolveProxy(dir); got != "" {
		t.Errorf("empty dir: %q", got)
	}
	p := filepath.Join(dir, "translator_sv2")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveProxy(dir); got != "" {
		t.Errorf("not executable: %q", got)
	}
	if err := os.Chmod(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ResolveProxy(dir); got != p {
		t.Errorf("shipped proxy: %q", got)
	}
	if got := ResolveProxy(""); got != "" {
		t.Errorf("no dir: %q", got)
	}
}

func TestResolveBinary(t *testing.T) {
	dir := t.TempDir()
	if got := ResolveBinary(dir, "bfgminer"); got != "bfgminer" {
		t.Errorf("empty dir: %q", got)
	}
	bin := filepath.Join(dir, "current", "bin", "bfgminer")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ResolveBinary(dir, "bfgminer"); got != "bfgminer" {
		t.Errorf("not executable: %q", got)
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ResolveBinary(dir, "bfgminer"); got != bin {
		t.Errorf("shipped version: %q", got)
	}
	if got := ResolveBinary("", "bfgminer"); got != "bfgminer" {
		t.Errorf("no dir: %q", got)
	}
	if env := LibEnv(bin); len(env) != 0 {
		t.Errorf("no lib dir, got %v", env)
	}
	if err := os.MkdirAll(filepath.Join(dir, "current", "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	if env := LibEnv(bin); len(env) != 1 || env[0] != "LD_LIBRARY_PATH="+filepath.Join(dir, "current", "lib") {
		t.Errorf("lib dir: %v", env)
	}
}
