// Package installer finds the programs that ship with the image (BFGMiner and the Stratum V2 translator proxy): it names
// the package architecture of the running system, resolves the program paths and sets the library path for the miner.
package installer

import (
	"os"
	"path/filepath"
	"strings"
)

// ArchName translates GOARCH into the package name (arm is called armhf on Raspberry Pi OS).
func ArchName(goarch string) string {
	if goarch == "arm" {
		return "armhf"
	}
	return goarch
}

// PackageArch decides which BFGMiner packages fit the running system: on Alpine (musl) the packages
// "alpine-<arch>", otherwise "linux-<arch>" (Debian/Pi OS, glibc). Packages of the wrong kind do not start.
func PackageArch(goarch string) string {
	if _, err := os.Stat("/etc/alpine-release"); err != nil {
		return ArchName(goarch)
	}
	cpu := ""
	if b, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		cpu = string(b)
	}
	return alpineArch(goarch, cpu)
}

// alpineArch chooses the Alpine package name; cpuinfo is the content of /proc/cpuinfo. Note: the processor of the Pi 1
// (ARM1176, ARMv6) reports the value 7 for "CPU architecture". Only "model name" is reliable ("ARMv6-compatible ... (v6l)").
func alpineArch(goarch, cpuinfo string) string {
	switch goarch {
	case "arm64":
		return "alpine-aarch64"
	case "arm":
		low := strings.ToLower(cpuinfo)
		for _, l := range strings.Split(low, "\n") {
			if strings.HasPrefix(l, "model name") && (strings.Contains(l, "armv6") || strings.Contains(l, "(v6")) {
				return "alpine-armv6"
			}
		}
		if strings.Contains(low, "armv7") || strings.Contains(low, "(v7") {
			return "alpine-armv7"
		}
		return "alpine-armv6" // unknown: the older package also runs on newer devices
	}
	return "alpine-" + goarch
}

// ResolveBinary chooses the miner program: the version shipped with the image, otherwise the fallback. The miner
// comes only with the system image (and its A/B update), so there is no second copy on the data partition.
func ResolveBinary(bundledDir, fallback string) string {
	if bundledDir != "" {
		p := filepath.Join(bundledDir, "current", "bin", "bfgminer")
		if st, err := os.Stat(p); err == nil && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return fallback
}

// ResolveProxy returns the Stratum V2 translator proxy shipped with the image (translator_sv2 in dir), or "" if it is
// not there or not executable.
func ResolveProxy(dir string) string {
	if dir == "" {
		return ""
	}
	p := filepath.Join(dir, "translator_sv2")
	if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
		return p
	}
	return ""
}

// LibEnv returns LD_LIBRARY_PATH for packages that bring their libraries under ../lib (libbase58).
func LibEnv(binary string) []string {
	lib := filepath.Join(filepath.Dir(filepath.Dir(binary)), "lib")
	if filepath.IsAbs(binary) {
		if st, err := os.Stat(lib); err == nil && st.IsDir() {
			return []string{"LD_LIBRARY_PATH=" + lib}
		}
	}
	return nil
}
