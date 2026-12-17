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

	"github.com/Franselbaer/MineNewPeon/internal/logs"
)

// Section is one section of the diagnostics page.
type Section struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Diagnostics collects data that helps to narrow down hardware and start problems without a console
// (kernel messages, USB devices, drivers, udev, memory, mount points, daemon log). Lines with "password"
// are removed.
func Diagnostics(logPath string) []Section {
	return []Section{
		{"Kernel messages (last 100 lines)", redact(tail(runCmd("dmesg"), 100))},
		{"USB devices", usbDevices()},
		{"Serial ports", serialPorts()},
		{"Loaded kernel modules", modules()},
		{"Device manager (udev)", udevState()},
		{"System (uptime, load, temperature)", systemLoad()},
		{"Memory", memInfo()},
		{"Largest processes (resident memory)", topProcesses(6)},
		{"Storage (usage per file system)", storage()},
		{"A/B boot (tryboot, partition layout)", abBoot()},
		{"minenewpeon log (last 100 lines)", redact(logTail(logPath, 100))},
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

// logTail returns the last n lines of a log file (and of its newest compressed generation if the file is short).
func logTail(path string, n int) string {
	if out := logs.Tail(path, n); out != "" {
		return out
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Sprintf("%s: %v", path, err)
	}
	return "(empty)"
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

// secretWords mark a line that may carry a secret.
var secretWords = []string{"password", "passwd", "secret", "token", "psk"}

func redact(s string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		low := strings.ToLower(l)
		for _, w := range secretWords {
			if strings.Contains(low, w) {
				l = "(line removed)"
				break
			}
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
			continue // interface entries have no ID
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

// Redact removes every line that mentions a password, a secret, a token or a pre-shared key.
func Redact(s string) string { return redact(s) }
