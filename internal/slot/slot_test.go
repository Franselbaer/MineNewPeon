package slot

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// nopLog: the commit goroutine may log after the test has ended, which t.Logf must not see.
func nopLog(string, ...any) {}

func mkSet(t *testing.T, files map[string]string, order []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, n := range order {
		body := files[n]
		if strings.HasSuffix(n, "/") {
			if err := tw.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeDir, Mode: 0o755}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var goodSet = map[string]string{
	"./":                          "",
	"./boot/":                     "",
	"./config.txt":                "arm_64bit=0\n",
	"./cmdline.txt":               "modules=loop,squashfs quiet console=tty1\n",
	"./boot/vmlinuz-rpi":          "kernel",
	"./boot/initramfs-rpi":        "initrd",
	"./minenewpeon.apkovl.tar.gz": "overlay",
	"./autoboot.txt":              "must not be written\n",
	"./minenewpeon-base":          "99\n",
	"./start.elf":                 "firmware",
}

var goodOrder = []string{"./", "./boot/", "./config.txt", "./cmdline.txt", "./boot/vmlinuz-rpi", "./boot/initramfs-rpi",
	"./minenewpeon.apkovl.tar.gz", "./autoboot.txt", "./minenewpeon-base", "./start.elf"}

func TestPatchCmdline(t *testing.T) {
	got := patchCmdline("quiet apkovl=old:vfat:x alpine_repo=/old console=tty1\n", "/dev/mmcblk0p2", "/media/mmcblk0p2")
	want := "quiet console=tty1 apkovl=/dev/mmcblk0p2:vfat:minenewpeon.ovl.tar.gz alpine_repo=/media/mmcblk0p2/apks\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestAutobootRoundtrip(t *testing.T) {
	b, ab := readAutoboot(autoboot(2, 1))
	if b != 2 || !ab {
		t.Fatalf("boot=%d ab=%v", b, ab)
	}
	if _, ab := readAutoboot("[all]\nboot_partition=1\n"); ab {
		t.Fatal("tryboot_a_b not set but reported")
	}
}

func TestWriteSetKeepsFirmwareFilesOnSlot1(t *testing.T) {
	dir := t.TempDir()
	for n, c := range map[string]string{"autoboot.txt": "keep", "bootcode.bin": "keep", "start.elf": "old", "old.txt": "stale"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	set := mkSet(t, goodSet, goodOrder)
	if err := writeSet(dir, 1, "/dev/mmcblk0p1", "/media/mmcblk0p1", bytes.NewReader(set), 2); err != nil {
		t.Fatal(err)
	}
	read := func(n string) string {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		return string(b)
	}
	if read("autoboot.txt") != "keep" || read("bootcode.bin") != "keep" {
		t.Fatal("firmware files of slot 1 were touched")
	}
	if _, err := os.Stat(filepath.Join(dir, "old.txt")); err == nil {
		t.Fatal("stale file not removed")
	}
	if read("start.elf") != "firmware" || read(OvlName) != "overlay" || read("boot/vmlinuz-rpi") != "kernel" {
		t.Fatal("files not written")
	}
	if read("minenewpeon-base") != "2\n" {
		t.Fatalf("base marker %q", read("minenewpeon-base"))
	}
	if c := read("cmdline.txt"); !strings.Contains(c, "apkovl=/dev/mmcblk0p1:vfat:"+OvlName) || !strings.Contains(c, "alpine_repo=/media/mmcblk0p1/apks") {
		t.Fatalf("cmdline %q", c)
	}
	if _, err := os.Stat(filepath.Join(dir, "minenewpeon.apkovl.tar.gz")); err == nil {
		t.Fatal("overlay kept its scanned name")
	}
	if ents, _ := filepath.Glob(filepath.Join(dir, "*"+partTmp)); len(ents) != 0 {
		t.Fatalf("temporary files left: %v", ents)
	}
}

func TestWriteSetFatCaseTricks(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "autoboot.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	order := []string{}
	for _, n := range goodOrder {
		files[n] = goodSet[n]
		order = append(order, n)
	}
	files["./AUTOBOOT.TXT"] = "evil"
	order = append(order, "./AUTOBOOT.TXT")
	files["./CmdLine.txt"] = "evil"
	order = append(order, "./CmdLine.txt")
	err := writeSet(dir, 1, "/dev/mmcblk0p1", "/media/mmcblk0p1", bytes.NewReader(mkSet(t, files, order)), 2)
	if err == nil {
		t.Fatal("duplicate names differing in case accepted")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "autoboot.txt")); string(b) != "keep" {
		t.Fatalf("autoboot.txt overwritten: %q", b)
	}
}

func TestWriteSetRejectsTrailingDots(t *testing.T) {
	for _, n := range []string{"./autoboot.txt.", "./autoboot.txt ", "./boot./x"} {
		files := map[string]string{n: "evil"}
		if err := writeSet(t.TempDir(), 1, "/dev/mmcblk0p1", "/media/mmcblk0p1", bytes.NewReader(mkSet(t, files, []string{n})), 2); err == nil {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestInvalidateRefusedDuringTrial(t *testing.T) {
	s, _ := fake(t, 2, 1, "")
	keep := filepath.Join(s.Root, "media/mmcblk0p1/keep.txt")
	if err := os.WriteFile(keep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Invalidate(); err == nil {
		t.Fatal("slot cleared during a trial boot")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal("the way back was touched")
	}
}

func TestInvalidateKeepsFirmwareFilesOfSlot1(t *testing.T) {
	s, _ := fake(t, 2, 0, "")
	dir := filepath.Join(s.Root, "media/mmcblk0p1")
	for _, n := range []string{"bootcode.bin", "start.elf", "cmdline.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Invalidate(); err != nil {
		t.Fatal(err)
	}
	for n, want := range map[string]bool{"autoboot.txt": true, "bootcode.bin": true, "start.elf": false, "cmdline.txt": false} {
		if _, err := os.Stat(filepath.Join(dir, n)); (err == nil) != want {
			t.Errorf("%s present=%v, want %v", n, err == nil, want)
		}
	}
}

func TestWriteSetRejects(t *testing.T) {
	cases := map[string]func() []byte{
		"traversal": func() []byte {
			return mkSet(t, map[string]string{"../evil": "x"}, []string{"../evil"})
		},
		"incomplete": func() []byte {
			return mkSet(t, map[string]string{"config.txt": "x"}, []string{"config.txt"})
		},
	}
	for name, mk := range cases {
		if err := writeSet(t.TempDir(), 2, "/dev/mmcblk0p2", "/media/mmcblk0p2", bytes.NewReader(mk()), 2); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := writeSet(t.TempDir(), 2, "/dev/mmcblk0p2", "/media/mmcblk0p2", strings.NewReader("not gzip"), 2); err == nil {
		t.Error("garbage accepted")
	}
}

// fake builds a device root with the firmware properties, mounts and autoboot.txt.
func fake(t *testing.T, partition, tryboot uint32, phase string) (*Slots, *string) {
	t.Helper()
	root := t.TempDir()
	prop := func(n string, v uint32) {
		p := filepath.Join(root, "proc/device-tree/chosen/bootloader", n)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 4)
		binary.BigEndian.PutUint32(b, v)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	prop("partition", partition)
	prop("tryboot", tryboot)
	mounts := "/dev/mmcblk0p1 /media/mmcblk0p1 vfat ro 0 0\n/dev/mmcblk0p2 /media/mmcblk0p2 vfat ro 0 0\n/dev/mmcblk0p3 /var/lib/minenewpeon ext4 rw 0 0\n"
	files := map[string]string{
		"proc/mounts":                  mounts,
		"dev/mmcblk0p1":                "",
		"dev/mmcblk0p2":                "",
		"media/mmcblk0p1/autoboot.txt": autoboot(1, 2),
		"media/mmcblk0p2/x":            "",
	}
	for n, c := range files {
		p := filepath.Join(root, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rebooted := new(string)
	s := &Slots{
		Root: root, StateFile: filepath.Join(root, "state.json"), RunDir: filepath.Join(root, "run"),
		Mount:   func(string, string, bool) error { return os.ErrPermission },
		Umount:  func(string) error { return nil },
		Remount: func(string, bool) error { return nil },
		Reboot:  func(a string) error { *rebooted = a; return nil },
		Now:     func() time.Time { return time.Unix(1700000000, 0) },
		Poll:    time.Millisecond,
	}
	if phase != "" {
		if err := s.saveState(State{Tag: "v9.9.9", From: 1, To: 2, Phase: phase}); err != nil {
			t.Fatal(err)
		}
	}
	return s, rebooted
}

func TestTrialWritesAutobootAndReboots(t *testing.T) {
	s, rebooted := fake(t, 1, 0, "")
	if err := s.Trial("v9.9.9"); err != nil {
		t.Fatal(err)
	}
	if *rebooted != "0 tryboot" {
		t.Fatalf("reboot argument %q", *rebooted)
	}
	b, _ := os.ReadFile(filepath.Join(s.Root, "media/mmcblk0p1/autoboot.txt"))
	if string(b) != autoboot(1, 2) {
		t.Fatalf("autoboot.txt %q", b)
	}
	st, err := s.loadState()
	if err != nil || st.Phase != "trial" || st.From != 1 || st.To != 2 || st.Tag != "v9.9.9" {
		t.Fatalf("state %+v %v", st, err)
	}
}

func TestTrialRefusedWithoutAB(t *testing.T) {
	s, _ := fake(t, 1, 0, "")
	if err := os.WriteFile(filepath.Join(s.Root, "media/mmcblk0p1/autoboot.txt"), []byte("[all]\nboot_partition=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Trial("v9.9.9"); err == nil {
		t.Fatal("trial without tryboot_a_b accepted")
	}
	if st := s.Status(); st.Enabled || st.Reason == "" {
		t.Fatalf("status %+v", st)
	}
}

func waitPhase(t *testing.T, s *Slots, want string) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if st, err := s.loadState(); err == nil && st.Phase == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	st, _ := s.loadState()
	t.Fatalf("phase %q not reached, state %+v", want, st)
}

func TestResumeCommitsHealthyTrial(t *testing.T) {
	s, _ := fake(t, 2, 1, "trial")
	s.Resume(func() bool { return true }, func() error { return nil }, 0, time.Minute, nopLog)
	waitPhase(t, s, "committed")
	b, _ := os.ReadFile(filepath.Join(s.Root, "media/mmcblk0p1/autoboot.txt"))
	if string(b) != autoboot(2, 1) {
		t.Fatalf("autoboot.txt after commit %q", b)
	}
}

func TestResumeRestartsWhenUnhealthy(t *testing.T) {
	s, _ := fake(t, 2, 1, "trial")
	restarted := make(chan struct{}, 1)
	s.Resume(func() bool { return false }, func() error { restarted <- struct{}{}; return nil }, 0, 30*time.Millisecond, nopLog)
	select {
	case <-restarted:
	case <-time.After(3 * time.Second):
		t.Fatal("no restart")
	}
	waitPhase(t, s, "failed")
	b, _ := os.ReadFile(filepath.Join(s.Root, "media/mmcblk0p1/autoboot.txt"))
	if string(b) != autoboot(1, 2) {
		t.Fatalf("autoboot.txt changed: %q", b)
	}
}

func TestResumeMarksFailedWhenOldSlotRuns(t *testing.T) {
	s, _ := fake(t, 1, 0, "trial")
	s.Resume(func() bool { return true }, func() error { return nil }, 0, time.Minute, nopLog)
	st, err := s.loadState()
	if err != nil || st.Phase != "failed" {
		t.Fatalf("state %+v %v", st, err)
	}
}

func TestBootDirMountsRunningSlotWhenMissing(t *testing.T) {
	s, _ := fake(t, 2, 0, "")
	mounts := "/dev/mmcblk0p1 /media/mmcblk0p1 vfat ro 0 0\n/dev/mmcblk0p3 /var/lib/minenewpeon ext4 rw 0 0\n"
	if err := os.WriteFile(filepath.Join(s.Root, "proc/mounts"), []byte(mounts), 0o644); err != nil {
		t.Fatal(err)
	}
	var gotDev, gotDir string
	var gotRW bool
	s.Mount = func(dev, dir string, rw bool) error { gotDev, gotDir, gotRW = dev, dir, rw; return nil }
	d := s.BootDir("/media/mmcblk0p1")
	if d != filepath.Join(s.RunDir, "p2") || gotDev != "/dev/mmcblk0p2" || gotDir != d || gotRW {
		t.Fatalf("BootDir %q, mounted %q on %q (rw %v)", d, gotDev, gotDir, gotRW)
	}
}

func TestBootDir(t *testing.T) {
	s, _ := fake(t, 2, 0, "")
	if d := s.BootDir("/media/default"); d != "/media/mmcblk0p2" {
		t.Fatalf("BootDir %q", d)
	}
}

// After the commit the firmware still reports the trial flag. The next update must not be refused for that.
func TestReadyAfterCommitIsNoTrial(t *testing.T) {
	s, _ := fake(t, 2, 1, "trial")
	l, err := s.Ready()
	if err != nil || !l.Trial {
		t.Fatalf("before the commit: %+v, %v", l, err)
	}
	s.Resume(func() bool { return true }, func() error { return nil }, 0, time.Minute, nopLog)
	waitPhase(t, s, "committed")
	l, err = s.Ready()
	if err != nil || l.Trial {
		t.Fatalf("after the commit: %+v, %v", l, err)
	}
	if st := s.Status(); !st.Enabled || st.Trial {
		t.Fatalf("status after the commit: %+v", st)
	}
}
