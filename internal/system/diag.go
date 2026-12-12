package system

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Section ist ein Abschnitt der Diagnoseseite.
type Section struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Diagnostics sammelt Angaben, mit denen sich Hardware- und Startprobleme ohne Konsole eingrenzen lassen
// (Kernelmeldungen, USB-Geräte, Treiber, udev, Speicher, Einhängepunkte, Daemon-Log). Zeilen mit "password"
// werden entfernt.
func Diagnostics(logPath string) []Section {
	return []Section{
		{"Kernel messages (last 60 lines)", redact(tail(runCmd("dmesg"), 60))},
		{"USB devices", usbDevices()},
		{"Serial ports", serialPorts()},
		{"Loaded kernel modules", modules()},
		{"Device manager (udev)", udevState()},
		{"Memory", memInfo()},
		{"Mounts", mounts()},
		{"minenewpeon log (last 60 lines)", redact(tail(readFile(logPath), 60))},
	}
}

func runCmd(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil && len(out) == 0 {
		return fmt.Sprintf("%s: %v", name, err)
	}
	return string(out)
}

func readFile(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return fmt.Sprintf("%s: %v", p, err)
	}
	return string(b)
}

func tail(s string, n int) string {
	s = strings.TrimRight(s, "\n")
	l := strings.Split(s, "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, "\n")
}

func redact(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(strings.ToLower(l), "password") {
			l = "(line removed)"
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func sysAttr(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func usbDevices() string {
	dirs, _ := filepath.Glob("/sys/bus/usb/devices/*")
	var out []string
	for _, d := range dirs {
		v, p := sysAttr(d, "idVendor"), sysAttr(d, "idProduct")
		if v == "" {
			continue // Schnittstellen-Einträge haben keine ID
		}
		out = append(out, fmt.Sprintf("%s  %s:%s  %s %s  driver-count=%s", filepath.Base(d), v, p, sysAttr(d, "manufacturer"), sysAttr(d, "product"), sysAttr(d, "bNumInterfaces")))
	}
	if len(out) == 0 {
		return "no USB devices found"
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

func serialPorts() string {
	var out []string
	for _, pat := range []string{"/dev/ttyUSB*", "/dev/ttyACM*"} {
		m, _ := filepath.Glob(pat)
		out = append(out, m...)
	}
	if len(out) == 0 {
		return "no /dev/ttyUSB* or /dev/ttyACM* ports. A USB serial miner (for example Block Erupter, Antminer U1 to U3) needs the cp210x, ftdi_sio, ch341 or cdc_acm kernel module."
	}
	return strings.Join(out, "\n")
}

func modules() string {
	b, err := os.ReadFile("/proc/modules")
	if err != nil {
		return err.Error()
	}
	var names []string
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 0 {
			names = append(names, f[0])
		}
	}
	sort.Strings(names)
	return strings.Join(names, " ")
}

func udevState() string {
	procs, _ := filepath.Glob("/proc/[0-9]*/comm")
	for _, p := range procs {
		if c := sysAttr(filepath.Dir(p), "comm"); c == "udevd" || c == "systemd-udevd" {
			db, _ := filepath.Glob("/run/udev/data/*")
			return fmt.Sprintf("running (%s), %d entries in the device database", c, len(db))
		}
	}
	return "udevd is not running. BFGMiner finds serial USB miners through udev, so none will be detected."
}

func memInfo() string {
	var out []string
	for _, l := range strings.Split(readFile("/proc/meminfo"), "\n") {
		if strings.HasPrefix(l, "MemTotal") || strings.HasPrefix(l, "MemAvailable") {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

func mounts() string {
	var out []string
	for _, l := range strings.Split(readFile("/proc/mounts"), "\n") {
		f := strings.Fields(l)
		if len(f) >= 3 && (f[1] == "/" || strings.HasPrefix(f[1], "/var/lib") || strings.HasPrefix(f[1], "/media") || strings.HasPrefix(f[1], "/boot")) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// Redact removes every line that mentions a password.
func Redact(s string) string { return redact(s) }
