package system

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTailRedact(t *testing.T) {
	in := "a\nb\nc\nd\n"
	if got := tail(in, 2); got != "c\nd" {
		t.Fatalf("tail: %q", got)
	}
	if got := redact("ok\nPassword=geheim\nende"); strings.Contains(got, "geheim") {
		t.Fatalf("password not removed: %q", got)
	}
	for _, l := range []string{"wpa psk=abc", "API Token: abc", "client_secret=abc", "passwd: abc"} {
		if got := redact("ok\n" + l + "\nende"); strings.Contains(got, "abc") || !strings.Contains(got, "ok") || !strings.Contains(got, "ende") {
			t.Errorf("line %q: %q", l, got)
		}
	}
}

func TestDiagnosticsSections(t *testing.T) {
	s := Diagnostics("/does/not/exist")
	if len(s) < 6 {
		t.Fatalf("too few sections: %d", len(s))
	}
	for _, x := range s {
		if x.Title == "" {
			t.Fatal("section without a title")
		}
	}
}

func TestHumanBytes(t *testing.T) {
	for in, want := range map[uint64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 1536: "1.5 KiB", 5 << 20: "5.0 MiB", 3 << 30: "3.0 GiB"} {
		if got := humanBytes(in); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestStorageReport(t *testing.T) {
	mounts := "tmpfs / tmpfs rw,relatime,mode=755 0 0\n" +
		"proc /proc proc rw 0 0\n" +
		"/dev/mmcblk0p1 /media/mmcblk0p1 vfat ro,relatime 0 0\n" +
		"/dev/mmcblk0p2 /var/lib/minenewpeon ext4 rw,noatime 0 0\n" +
		"/dev/loop0 /.modloop squashfs ro 0 0\n"
	stat := func(p string) (fsStat, error) {
		switch p {
		case "/":
			return fsStat{Size: 100 << 20, Used: 25 << 20, Free: 75 << 20, Inodes: 1000, InodesUsed: 500}, nil
		case "/media/mmcblk0p1":
			return fsStat{Size: 200 << 20, Used: 100 << 20, Free: 100 << 20}, nil // vfat: no inodes
		}
		return fsStat{}, os.ErrPermission
	}
	got := storageReport(mounts, stat)
	for _, want := range []string{"Mount point", "25%", "50%", "ro", "permission denied", "lost at reboot"} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "/proc") || strings.Contains(got, "modloop") {
		t.Errorf("virtual file systems must not be listed:\n%s", got)
	}
}

func TestABReport(t *testing.T) {
	root := t.TempDir()
	w := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w("proc/device-tree/model", "Raspberry Pi 4 Model B Rev 1.4\x00")
	w("proc/device-tree/chosen/bootloader/partition", "\x00\x00\x00\x03")
	w("proc/device-tree/chosen/bootloader/tryboot", "\x00\x00\x00\x01")
	for i, sec := range []string{"16384", "524288", "524288", "3145728"} {
		w(fmt.Sprintf("sys/block/mmcblk0/mmcblk0p%d/size", i+1), sec+"\n")
	}
	w("media/mmcblk0p1/autoboot.txt", "[all]\ntryboot_a_b=1\nboot_partition=2\n[tryboot]\nboot_partition=3\n")
	mounts := "/dev/mmcblk0p1 /media/mmcblk0p1 vfat ro 0 0\n/dev/mmcblk0p2 /media/mmcblk0p2 vfat ro 0 0\n/dev/mmcblk0p3 /media/mmcblk0p3 vfat ro 0 0\n/dev/mmcblk0p4 /var/lib/minenewpeon ext4 rw 0 0\n"
	old := readUnmounted
	readUnmounted = nil
	defer func() { readUnmounted = old }()
	got := abReport(root, mounts)
	for _, want := range []string{"Raspberry Pi 4 Model B", "Booted from partition: 3", "tryboot flag: set", "mmcblk0p2  256.0 MiB  vfat", "mmcblk0p4  1.5 GiB  ext4", "tryboot_a_b=1", "A/B boot is configured"} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	// A device without bootloader properties and with one boot partition (an old image)
	empty := abReport(t.TempDir(), "")
	for _, want := range []string{"Model: unknown", "not available", "no A/B boot"} {
		if !strings.Contains(empty, want) {
			t.Errorf("report of an empty system lacks %q:\n%s", want, empty)
		}
	}
}

// While slot 2 runs, partition 1 (with autoboot.txt) is not mounted. The report reads it briefly.
func TestABReportReadsUnmountedFirstPartition(t *testing.T) {
	root := t.TempDir()
	w := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w("proc/device-tree/chosen/bootloader/partition", "\x00\x00\x00\x02")
	w("proc/device-tree/chosen/bootloader/tryboot", "\x00\x00\x00\x00")
	for i, sec := range []string{"524288", "524288", "270336"} {
		w(fmt.Sprintf("sys/block/mmcblk0/mmcblk0p%d/size", i+1), sec+"\n")
	}
	mounts := "/dev/mmcblk0p2 /media/mmcblk0p2 vfat ro 0 0\n/dev/mmcblk0p3 /var/lib/minenewpeon ext4 rw 0 0\n"
	old := readUnmounted
	defer func() { readUnmounted = old }()
	var asked []string
	readUnmounted = func(dev, rel string) string {
		asked = append(asked, dev+"/"+rel)
		return "[all]\ntryboot_a_b=1\nboot_partition=2\n[tryboot]\nboot_partition=1\n"
	}
	got := abReport(root, mounts)
	if len(asked) != 1 || asked[0] != "mmcblk0p1/autoboot.txt" {
		t.Fatalf("asked %v", asked)
	}
	for _, want := range []string{"Booted from partition: 2", "boot_partition=2", "A/B boot is configured"} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "not present") {
		t.Errorf("autoboot.txt reported missing:\n%s", got)
	}
	// With the first partition mounted nothing is mounted for reading.
	asked = nil
	mounts = "/dev/mmcblk0p1 /media/mmcblk0p1 vfat ro 0 0\n"
	w("media/mmcblk0p1/autoboot.txt", "[all]\ntryboot_a_b=1\n[tryboot]\nboot_partition=2\n")
	abReport(root, mounts)
	if len(asked) != 0 {
		t.Fatalf("asked although mounted: %v", asked)
	}
}

func TestLogTail(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.log")
	if got := logTail(p, 5); !strings.Contains(got, "x.log") {
		t.Errorf("missing file: %q", got)
	}
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := logTail(p, 5); got != "(empty)" {
		t.Errorf("empty file: %q", got)
	}
	if err := os.WriteFile(p, []byte("a\nb\nc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := logTail(p, 2); got != "b\nc" {
		t.Errorf("tail: %q", got)
	}
}
