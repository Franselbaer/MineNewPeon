// Package system provides system values and triggers reboot and shutdown.
package system

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

type Info struct {
	TempC      float64 `json:"temp_c"`
	Load1      float64 `json:"load1"`
	Load5      float64 `json:"load5"`
	Load15     float64 `json:"load15"`
	UptimeSecs int64   `json:"uptime_secs"`
}

func Read() Info {
	var i Info
	if b, err := os.ReadFile("/sys/class/thermal/thermal_zone0/temp"); err == nil {
		if v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); err == nil {
			i.TempC = v / 1000
		}
	}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		f := strings.Fields(string(b))
		if len(f) >= 3 {
			i.Load1, _ = strconv.ParseFloat(f[0], 64)
			i.Load5, _ = strconv.ParseFloat(f[1], 64)
			i.Load15, _ = strconv.ParseFloat(f[2], 64)
		}
	}
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		f := strings.Fields(string(b))
		if len(f) >= 1 {
			v, _ := strconv.ParseFloat(f[0], 64)
			i.UptimeSecs = int64(v)
		}
	}
	return i
}

// Power runs "reboot" or "poweroff": through systemctl (Debian/Pi OS) or, where that does not exist
// (Alpine with OpenRC), through the BusyBox commands of the same name.
func Power(action string) error {
	switch action {
	case "reboot", "poweroff":
		if _, err := exec.LookPath("systemctl"); err == nil {
			return exec.Command("systemctl", action).Run()
		}
		return exec.Command(action).Run()
	}
	return fmt.Errorf("unknown action %q", action)
}

// RemountBoot remounts a partition (for example the boot partition of the Alpine image) writable or
// read-only.
func RemountBoot(dir string, rw bool) error {
	mode := "ro"
	if rw {
		mode = "rw"
	}
	if out, err := exec.Command("mount", "-o", "remount,"+mode, dir).CombinedOutput(); err != nil {
		return fmt.Errorf("mount -o remount,%s %s: %v: %s", mode, dir, err, strings.TrimSpace(string(out)))
	}
	return nil
}
