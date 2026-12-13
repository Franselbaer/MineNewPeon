package system

import (
	"os"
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
