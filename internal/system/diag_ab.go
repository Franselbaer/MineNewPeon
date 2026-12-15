package system

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// abReport checks what the device offers for A/B booting with the Raspberry Pi bootloader (tryboot, autoboot.txt)
// and what the current layout has. root is the file system root ("/" on the device, a temporary directory in tests);
// mounts is the content of /proc/mounts.
//
// Background: with "tryboot_a_b=1" in autoboot.txt (first boot partition) the bootloader picks the boot partition
// "boot_partition" and, after "reboot '0 tryboot'", once the partition of the [tryboot] section instead. If that boot fails,
// the next normal reboot falls back to the old partition. The report is read-only and changes nothing.
func abReport(root, mounts string) string {
	var out []string
	add := func(f string, a ...any) { out = append(out, fmt.Sprintf(f, a...)) }
	p := func(rel string) string { return filepath.Join(root, rel) }

	model := strings.TrimRight(readAbs(p("proc/device-tree/model")), "\x00\n ")
	if model == "" {
		model = "unknown"
	}
	add("Model: %s", model)

	// Properties of the bootloader (32-bit big-endian integers, see the Raspberry Pi documentation of autoboot.txt)
	bl := p("proc/device-tree/chosen/bootloader")
	ents, err := os.ReadDir(bl)
	partition, tryboot := -1, -1
	if err != nil {
		add("Bootloader properties: not available (older firmware or not a Raspberry Pi)")
	} else {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
			if b, err := os.ReadFile(filepath.Join(bl, e.Name())); err == nil && len(b) == 4 {
				switch e.Name() {
				case "partition":
					partition = int(binary.BigEndian.Uint32(b))
				case "tryboot":
					tryboot = int(binary.BigEndian.Uint32(b))
				}
			}
		}
		sort.Strings(names)
		add("Bootloader properties: %s", strings.Join(names, ", "))
	}
	if partition >= 0 {
		add("Booted from partition: %d", partition)
	} else {
		add("Booted from partition: not reported by the firmware")
	}
	switch tryboot {
	case 1:
		add("tryboot flag: set (this boot is a trial boot)")
	case 0:
		add("tryboot flag: not set (normal boot)")
	default:
		add("tryboot flag: not reported by the firmware")
	}

	// Partitions of the boot medium with their size and file system (from sysfs and /proc/mounts)
	fstype := map[string]string{}
	var bootMount string
	for _, l := range strings.Split(mounts, "\n") {
		f := strings.Fields(l)
		if len(f) >= 3 {
			fstype[strings.TrimPrefix(f[0], "/dev/")] = f[2]
			if f[2] == "vfat" && strings.HasPrefix(f[1], "/media/") && bootMount == "" {
				bootMount = f[1]
			}
		}
	}
	blk, _ := filepath.Glob(p("sys/block/mmcblk*/mmcblk*p*"))
	if len(blk) == 0 {
		blk, _ = filepath.Glob(p("sys/block/sd*/sd*[0-9]"))
	}
	sort.Slice(blk, func(i, j int) bool { return partNum(blk[i]) < partNum(blk[j]) })
	for _, d := range blk {
		name := filepath.Base(d)
		sec, _ := strconv.ParseUint(strings.TrimSpace(readAbs(filepath.Join(d, "size"))), 10, 64)
		t := fstype[name]
		if t == "" {
			t = "not mounted"
		}
		add("  %s  %s  %s", name, humanBytes(sec*512), t)
	}
	if len(blk) == 0 {
		add("Partitions: none found (no SD card or USB stick as boot medium)")
	}

	// autoboot.txt in the boot partition that is mounted
	auto := ""
	if bootMount != "" {
		auto = readAbs(filepath.Join(p(bootMount), "autoboot.txt"))
	}
	// autoboot.txt lives in the first partition. While the second slot runs, that partition is not mounted: look at it
	// briefly, read-only.
	if auto == "" && len(blk) > 0 && fstype[filepath.Base(blk[0])] == "" && readUnmounted != nil {
		auto = readUnmounted(filepath.Base(blk[0]), "autoboot.txt")
	}
	if auto == "" {
		add("autoboot.txt: not present (single boot partition)")
	} else {
		add("autoboot.txt:")
		for _, l := range strings.Split(strings.TrimSpace(auto), "\n") {
			add("  %s", strings.TrimSpace(l))
		}
	}

	switch {
	case auto != "" && strings.Contains(auto, "tryboot_a_b=1") && strings.Contains(auto, "[tryboot]"):
		add("Verdict: A/B boot is configured (slots through autoboot.txt).")
	case len(blk) >= 3:
		add("Verdict: the layout has room for A/B boot, but autoboot.txt is missing.")
	default:
		add("Verdict: single boot partition, no A/B boot. The firmware offers tryboot on all Raspberry Pi models, so an A/B image is possible.")
	}
	return strings.Join(out, "\n")
}

// readUnmounted reads a file from a FAT partition that is not mounted (nil in tests). It mounts the partition read-only
// for the moment of reading.
var readUnmounted = func(dev, rel string) string {
	dir, err := os.MkdirTemp("/run", "mnp-diag-")
	if err != nil {
		return ""
	}
	defer os.Remove(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "mount", "-t", "vfat", "-o", "ro", "/dev/"+dev, dir).Run(); err != nil {
		return ""
	}
	defer func() { _ = exec.Command("umount", dir).Run() }()
	return readAbs(filepath.Join(dir, rel))
}

// readAbs reads a file and returns "" on any error.
func readAbs(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// partNum extracts the partition number (the trailing digits) from a sysfs path such as .../mmcblk0p2 (0 if there is none).
func partNum(path string) int {
	n := filepath.Base(path)
	i := len(n)
	for i > 0 && n[i-1] >= '0' && n[i-1] <= '9' {
		i--
	}
	v, _ := strconv.Atoi(n[i:])
	return v
}

func abBoot() string { return abReport("/", readFile("/proc/mounts")) }
