// Package slot implements the A/B update of the Alpine image (see docs/ab-boot.md).
//
// The boot medium has two FAT partitions that each hold a complete boot set (slot 1 and slot 2). The first one also
// holds autoboot.txt, with which the Raspberry Pi firmware picks the slot ("tryboot": one trial boot of the other
// slot, a normal reboot returns to the old one). An update writes the new boot set into the slot that is not running,
// starts one trial boot, and the new system commits itself (swaps the slots in autoboot.txt) once it is healthy.
package slot

import (
	"archive/tar"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// OvlName is the overlay file of a slot that was written by an update. It does not end in ".apkovl.tar.gz" on
	// purpose: a slot without an "apkovl=" boot option (the first one, written with the image) scans every partition for
	// that suffix and must never find the overlay of the other slot.
	OvlName  = "minenewpeon.ovl.tar.gz"
	baseName = "minenewpeon-base"
	autoName = "autoboot.txt"
	partTmp  = ".mnp-part"
	maxSet   = 400 << 20 // unpacked size of a boot set
	maxFile  = 200 << 20
)

// Layout describes where the system runs.
type Layout struct {
	Active int    // partition number the firmware booted from (1 or 2)
	Other  int    // the other slot
	Trial  bool   // this boot is a trial boot (tryboot flag)
	Prefix string // device name up to the partition number, for example /dev/mmcblk0p
}

// State is the record of the last slot switch (file on the data partition).
type State struct {
	Tag     string    `json:"tag"`
	From    int       `json:"from"`
	To      int       `json:"to"`
	Phase   string    `json:"phase"` // trial, committed, failed
	Message string    `json:"message,omitempty"`
	Time    time.Time `json:"time"`
}

// Status is shown in the web interface.
type Status struct {
	Enabled bool   `json:"enabled"` // the device boots with A/B (autoboot.txt, both slots present)
	Reason  string `json:"reason,omitempty"`
	Active  int    `json:"active,omitempty"`
	Trial   bool   `json:"trial,omitempty"`
	Last    *State `json:"last,omitempty"`
}

// Slots operates on the two boot partitions.
type Slots struct {
	Root      string // file system root ("/" on the device, a temporary directory in tests)
	StateFile string // JSON file on the data partition
	RunDir    string // mount points for a slot that is not mounted yet

	// Hooks, replaced in tests.
	Mount   func(dev, dir string, rw bool) error
	Umount  func(dir string) error
	Remount func(dir string, rw bool) error
	Reboot  func(arg string) error
	Now     func() time.Time
	// Poll is the pause between two health checks after a trial boot (10 s if zero).
	Poll time.Duration

	mu sync.Mutex
}

// New returns Slots for the real device.
func New(stateFile string) *Slots {
	return &Slots{
		Root: "/", StateFile: stateFile, RunDir: "/run/minenewpeon-slot",
		Mount: func(dev, dir string, rw bool) error {
			mode := "ro"
			if rw {
				mode = "rw"
			}
			return run("mount", "-t", "vfat", "-o", mode, dev, dir)
		},
		Umount: func(dir string) error { return run("umount", dir) },
		Remount: func(dir string, rw bool) error {
			mode := "ro"
			if rw {
				mode = "rw"
			}
			return run("mount", "-o", "remount,"+mode, dir)
		},
		Reboot: rebootArg,
		Now:    time.Now,
	}
}

func (s *Slots) poll() time.Duration {
	if s.Poll > 0 {
		return s.Poll
	}
	return 10 * time.Second
}

func run(name string, args ...string) error {
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (s *Slots) path(p string) string { return filepath.Join(s.Root, p) }

// firmware reads a 32-bit property of the bootloader from the device tree.
func (s *Slots) firmware(name string) (int, bool) {
	b, err := os.ReadFile(s.path("proc/device-tree/chosen/bootloader/" + name))
	if err != nil || len(b) != 4 {
		return 0, false
	}
	return int(binary.BigEndian.Uint32(b)), true
}

type mount struct{ dev, dir, fstype string }

func (s *Slots) mounts() []mount {
	b, _ := os.ReadFile(s.path("proc/mounts"))
	var out []mount
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 3 {
			out = append(out, mount{f[0], f[1], f[2]})
		}
	}
	return out
}

var devRe = regexp.MustCompile(`^(/dev/(?:mmcblk[0-9]+p|nvme[0-9]+n[0-9]+p|sd[a-z]+))[0-9]+$`)

// layout reads the booted partition, the trial flag and the device names.
func (s *Slots) layout() (Layout, error) {
	var l Layout
	p, ok := s.firmware("partition")
	if !ok || (p != 1 && p != 2) {
		return l, errors.New("the firmware does not report the boot partition (1 or 2)")
	}
	l.Active, l.Other = p, 3-p
	if t, ok := s.firmware("tryboot"); ok && t == 1 {
		l.Trial = true
	}
	for _, m := range s.mounts() {
		if g := devRe.FindStringSubmatch(m.dev); g != nil && (m.dir == "/var/lib/minenewpeon" || strings.HasPrefix(m.dir, "/media/")) {
			l.Prefix = g[1]
			break
		}
	}
	if l.Prefix == "" {
		return l, errors.New("cannot tell the boot medium from the mounted file systems")
	}
	return l, nil
}

// BootDir returns the mount point of the partition the system booted from, or def if it cannot be found.
func (s *Slots) BootDir(def string) string {
	l, err := s.layout()
	if err != nil {
		return def
	}
	dev := l.Prefix + strconv.Itoa(l.Active)
	if d := s.mountPoint(dev); d != "" {
		return d
	}
	// Running from the second slot: the initramfs may have mounted it only while it read the overlay. Mount it
	// read-only here, so that the daemon never mistakes the first slot (which is not running) for its boot partition.
	dir := filepath.Join(s.RunDir, "p"+strconv.Itoa(l.Active))
	if err := os.MkdirAll(dir, 0o755); err == nil && s.Mount(dev, dir, false) == nil {
		return dir
	}
	return def
}

// mountPoint returns the directory where dev is mounted ("" if it is not).
func (s *Slots) mountPoint(dev string) string {
	for _, m := range s.mounts() {
		if m.dev == dev && m.fstype == "vfat" {
			return m.dir
		}
	}
	return ""
}

// withSlot runs fn with the directory of slot n. A slot that is not mounted is mounted for the duration of the call.
// With rw the slot is writable during the call and read-only again afterwards.
func (s *Slots) withSlot(l Layout, n int, rw bool, fn func(dir string) error) (err error) {
	dev := l.Prefix + strconv.Itoa(n)
	if d := s.mountPoint(dev); d != "" {
		if rw {
			if err := s.Remount(d, true); err != nil {
				return fmt.Errorf("mounting slot %d writable: %w", n, err)
			}
			defer func() {
				if e := s.Remount(d, false); e != nil && err == nil {
					err = fmt.Errorf("mounting slot %d read-only again: %w", n, e)
				}
			}()
		}
		return fn(s.path(d))
	}
	dir := filepath.Join(s.RunDir, "p"+strconv.Itoa(n))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := s.Mount(dev, dir, rw); err != nil {
		return fmt.Errorf("mounting slot %d: %w", n, err)
	}
	defer func() {
		if e := s.Umount(dir); e != nil && err == nil {
			err = fmt.Errorf("unmounting slot %d: %w", n, e)
		}
	}()
	return fn(dir)
}

// autoboot renders autoboot.txt: partition "boot" for normal boots, "try" for the next trial boot.
func autoboot(boot, try int) string {
	return fmt.Sprintf("[all]\ntryboot_a_b=1\nboot_partition=%d\n[tryboot]\nboot_partition=%d\n", boot, try)
}

// readAutoboot returns the boot partition of the [all] section and whether tryboot_a_b is set.
func readAutoboot(txt string) (boot int, ab bool) {
	sect := ""
	for _, l := range strings.Split(txt, "\n") {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "["):
			sect = l
		case sect == "[all]" && l == "tryboot_a_b=1":
			ab = true
		case sect == "[all]" && strings.HasPrefix(l, "boot_partition="):
			boot, _ = strconv.Atoi(strings.TrimPrefix(l, "boot_partition="))
		}
	}
	return boot, ab
}

// Ready checks that this device can switch slots: firmware information, autoboot.txt in slot 1, the other slot present.
func (s *Slots) Ready() (Layout, error) {
	l, err := s.layout()
	if err != nil {
		return l, err
	}
	if _, err := os.Stat(s.path(l.Prefix + strconv.Itoa(l.Other))); err != nil {
		return l, fmt.Errorf("the second boot partition %s%d does not exist (image without A/B layout)", l.Prefix, l.Other)
	}
	var auto string
	err = s.withSlot(l, 1, false, func(dir string) error {
		b, e := os.ReadFile(filepath.Join(dir, autoName))
		auto = string(b)
		return e
	})
	if err != nil {
		return l, fmt.Errorf("autoboot.txt is not readable: %w", err)
	}
	boot, ab := readAutoboot(auto)
	if !ab {
		return l, errors.New("autoboot.txt does not enable tryboot_a_b")
	}
	// The firmware keeps reporting "tryboot" until the next restart, also after the commit. Once autoboot.txt
	// names the running slot as the normal boot partition, the trial is over.
	if l.Trial && boot == l.Active {
		l.Trial = false
	}
	return l, nil
}

// Status reports the A/B state for the web interface.
func (s *Slots) Status() Status {
	st := Status{}
	l, err := s.Ready()
	if err != nil {
		st.Reason = err.Error()
	} else {
		st.Enabled, st.Active, st.Trial = true, l.Active, l.Trial
	}
	if last, err := s.loadState(); err == nil {
		st.Last = last
	}
	return st
}

func (s *Slots) loadState() (*State, error) {
	b, err := os.ReadFile(s.StateFile)
	if err != nil {
		return nil, err
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (s *Slots) saveState(st State) error {
	b, _ := json.Marshal(st)
	tmp := s.StateFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.StateFile)
}

// cleanName turns a tar entry name into a relative path inside the slot ("" for the root entry).
func cleanName(n string) (string, error) {
	n = path.Clean(strings.TrimPrefix(filepath.ToSlash(n), "./"))
	if n == "." {
		return "", nil
	}
	if n == ".." || strings.HasPrefix(n, "../") || strings.HasPrefix(n, "/") {
		return "", fmt.Errorf("invalid path %q", n)
	}
	// FAT drops trailing dots and spaces of a name, so "autoboot.txt." would be autoboot.txt.
	for _, c := range strings.Split(n, "/") {
		if c != strings.TrimRight(c, ". ") {
			return "", fmt.Errorf("invalid path %q (name ends in a dot or a space)", n)
		}
	}
	return n, nil
}

// patchCmdline adds the options with which the slot finds its own overlay and packages.
func patchCmdline(line, dev, mnt string) string {
	var out []string
	for _, f := range strings.Fields(line) {
		if strings.HasPrefix(f, "apkovl=") || strings.HasPrefix(f, "alpine_repo=") {
			continue
		}
		out = append(out, f)
	}
	out = append(out, "apkovl="+dev+":vfat:"+OvlName, "alpine_repo="+mnt+"/apks")
	return strings.Join(out, " ") + "\n"
}

// WriteSet unpacks a boot set (tar.gz stream) into the slot that is not running. base is the base generation that
// goes into the marker file of the slot. The reader is read to its end, so that the caller sees the whole stream
// (for the checksum). The running system and autoboot.txt are not touched.
func (s *Slots) WriteSet(r io.Reader, base int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.Ready()
	if err != nil {
		return err
	}
	if l.Trial {
		return errors.New("a trial boot is running: wait until it is committed or restart the device")
	}
	return s.withSlot(l, l.Other, true, func(dir string) error {
		mnt := "/media/" + filepath.Base(l.Prefix) + strconv.Itoa(l.Other)
		return writeSet(dir, l.Other, l.Prefix+strconv.Itoa(l.Other), mnt, r, base)
	})
}

func writeSet(dir string, target int, dev, mnt string, r io.Reader, base int) error {
	// The first partition also carries what the firmware needs to start at all (autoboot.txt, and on the older models
	// bootcode.bin). Those files stay in place; the rest of the slot is cleared.
	keep := map[string]bool{}
	if target == 1 {
		keep[autoName], keep["bootcode.bin"] = true, true
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range ents {
		if keep[strings.ToLower(e.Name())] { // FAT ignores the case of names
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return fmt.Errorf("clearing the slot: %w", err)
		}
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("boot set: %w", err)
	}
	tr := tar.NewReader(gz)
	seen := map[string]bool{} // keyed by the lower-case name: FAT ignores the case, so "Autoboot.TXT" is autoboot.txt
	var total int64
	var cmdline []byte
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("boot set: %w", err)
		}
		name, err := cleanName(h.Name)
		if err != nil {
			return err
		}
		if name == "" {
			continue
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(name)), 0o755); err != nil {
				return err
			}
			continue
		case tar.TypeReg:
		default:
			return fmt.Errorf("boot set: unsupported entry %q", h.Name)
		}
		lname := strings.ToLower(name)
		if lname == autoName || lname == baseName {
			continue
		}
		if lname == "minenewpeon.apkovl.tar.gz" {
			name, lname = OvlName, OvlName
		}
		if seen[lname] {
			return fmt.Errorf("boot set: %q appears twice (names differing only in case are the same file on FAT)", h.Name)
		}
		if h.Size < 0 || h.Size > maxFile {
			return fmt.Errorf("boot set: %q is too large", h.Name)
		}
		if total += h.Size; total > maxSet {
			return errors.New("boot set: too large")
		}
		if lname == "cmdline.txt" {
			b, err := io.ReadAll(io.LimitReader(tr, 4096))
			if err != nil {
				return err
			}
			cmdline = b
			seen[lname] = true
			continue
		}
		if err := writeFile(filepath.Join(dir, filepath.FromSlash(name)), tr, h.Size); err != nil {
			return fmt.Errorf("writing %s: %w", name, err)
		}
		seen[lname] = true
	}
	// Read the end of the stream (gzip trailer), so that the caller can finish its checksum.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return fmt.Errorf("boot set: %w", err)
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		return fmt.Errorf("boot set: %w", err)
	}
	need := []string{"config.txt", "cmdline.txt", OvlName}
	for _, n := range need {
		if !seen[n] {
			return fmt.Errorf("boot set: %s is missing", n)
		}
	}
	var kernel, initrd bool
	for n := range seen {
		kernel = kernel || strings.HasPrefix(n, "boot/vmlinuz-")
		initrd = initrd || strings.HasPrefix(n, "boot/initramfs-")
	}
	if !kernel || !initrd {
		return errors.New("boot set: kernel or initramfs missing")
	}
	if err := writeBytes(filepath.Join(dir, baseName), []byte(strconv.Itoa(base)+"\n")); err != nil {
		return err
	}
	// cmdline.txt last: it is the file that makes the slot point at its own overlay and packages.
	if err := writeBytes(filepath.Join(dir, "cmdline.txt"), []byte(patchCmdline(string(cmdline), dev, mnt))); err != nil {
		return err
	}
	syncDir(dir)
	return nil
}

// writeFile writes size bytes from r to name through a temporary file and a rename.
func writeFile(name string, r io.Reader, size int64) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	tmp := name + partTmp
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, size))
	if err == nil && n != size {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, name)
}

func writeBytes(name string, b []byte) error {
	return writeFile(name, strings.NewReader(string(b)), int64(len(b)))
}

func syncDir(d string) {
	if f, err := os.Open(d); err == nil {
		_ = f.Sync()
		f.Close()
	}
}

// setAutoboot rewrites autoboot.txt in slot 1 (through a temporary file and a rename).
func (s *Slots) setAutoboot(l Layout, boot, try int) error {
	return s.withSlot(l, 1, true, func(dir string) error {
		return writeBytes(filepath.Join(dir, autoName), []byte(autoboot(boot, try)))
	})
}

// Invalidate clears the slot that is not running, so that a boot set that failed its check cannot be started.
// autoboot.txt and bootcode.bin on partition 1 stay.
func (s *Slots) Invalidate() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.Ready()
	if err != nil {
		return err
	}
	if l.Trial {
		// During a trial boot the other slot is the way back.
		return errors.New("a trial boot is running: the other slot is the way back and stays")
	}
	return s.withSlot(l, l.Other, true, func(dir string) error {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range ents {
			if l.Other == 1 && (strings.EqualFold(e.Name(), autoName) || strings.EqualFold(e.Name(), "bootcode.bin")) {
				continue
			}
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
		syncDir(dir)
		return nil
	})
}

// Trial prepares one trial boot of the other slot and restarts the device. The old slot stays the normal boot
// partition: if the new system does not come up, the next restart returns to it.
func (s *Slots) Trial(tag string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.Ready()
	if err != nil {
		return err
	}
	if l.Trial {
		return errors.New("a trial boot is already running")
	}
	if err := s.saveState(State{Tag: tag, From: l.Active, To: l.Other, Phase: "trial", Time: s.Now()}); err != nil {
		return fmt.Errorf("saving the state: %w", err)
	}
	if err := s.setAutoboot(l, l.Active, l.Other); err != nil {
		return fmt.Errorf("writing autoboot.txt: %w", err)
	}
	return s.Reboot("0 tryboot")
}

// commit makes the running slot the normal boot partition and the other one the next trial slot.
func (s *Slots) commit(l Layout, st State) error {
	if err := s.setAutoboot(l, l.Active, l.Other); err != nil {
		return err
	}
	st.Phase, st.Message, st.Time = "committed", "", s.Now()
	return s.saveState(st)
}

// Resume runs once after the daemon started. After a trial boot it waits until healthy reports true and then
// commits the slot; when the system does not become healthy it restarts normally (back to the old slot).
// A record of an update that did not end in a trial boot (rolled back) is marked as failed.
func (s *Slots) Resume(healthy func() bool, restart func() error, wait, limit time.Duration, logf func(string, ...any)) {
	l, err := s.Ready()
	if err != nil {
		return
	}
	st, err := s.loadState()
	if err != nil || st.Phase != "trial" {
		return
	}
	if !l.Trial || l.Active != st.To {
		// The trial did not take place or the new system did not come up: the old slot runs.
		st.Phase, st.Message, st.Time = "failed", fmt.Sprintf("the trial boot of %s did not succeed, slot %d is running", st.Tag, l.Active), s.Now()
		_ = s.saveState(*st)
		logf("slot: %s", st.Message)
		return
	}
	logf("slot: trial boot of %s in slot %d, waiting for a healthy system", st.Tag, l.Active)
	go func() {
		time.Sleep(wait)
		deadline := time.Now().Add(limit)
		good := 0
		for time.Now().Before(deadline) {
			if healthy() {
				good++
			} else {
				good = 0
			}
			if good >= 3 {
				s.mu.Lock()
				err := s.commit(l, *st)
				s.mu.Unlock()
				if err != nil {
					logf("slot: committing slot %d failed: %v", l.Active, err)
				} else {
					logf("slot: slot %d is now the normal boot partition", l.Active)
				}
				return
			}
			time.Sleep(s.poll())
		}
		logf("slot: system not healthy after %s, restarting into slot %d", limit, st.From)
		st.Phase, st.Message, st.Time = "failed", "the new system was not healthy, went back to the old slot", s.Now()
		_ = s.saveState(*st)
		_ = restart()
	}()
}
