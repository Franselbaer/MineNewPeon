// Package installer downloads miner versions from the releases of the fork, verifies them, unpacks them safely
// onto the data partition and switches between versions (with automatic fallback).
package installer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/fetch"
	"github.com/Franselbaer/MineNewPeon/internal/verify"
)

const (
	maxSums    = 1 << 20
	maxPackage = 200 << 20
	maxUnpack  = 400 << 20
	keepOld    = 3
)

var tagRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)

type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

type Release struct {
	Tag        string  `json:"tag_name"`
	Name       string  `json:"name"`
	Prerelease bool    `json:"prerelease"`
	Published  string  `json:"published_at"`
	Body       string  `json:"body"`
	Assets     []Asset `json:"assets"`
}

// Status describes the running or last operation for the web interface.
type Status struct {
	State    string `json:"state"` // idle, loading, verifying, installing, restarting, done, error
	Tag      string `json:"tag"`
	Message  string `json:"message"`
	Unsigned bool   `json:"unsigned"` // package was installed without a signature check
}

type Manager struct {
	APIBase string // z. B. https://api.github.com
	Repo    string // Franselbaer/bfgminer
	Dir     string // <state_dir>/miners/bfgminer
	Arch    string // amd64, arm64 or armhf
	Client  *http.Client
	// AllowURL decides which addresses packages may be downloaded from. Default: GitHub over https only.
	AllowURL func(*url.URL) bool
	Keys     []ed25519.PublicKey
	// RequireSig demands a valid signature (otherwise the package is installed unsigned and marked as such).
	RequireSig bool
	// Apply rewrites the miner configuration and restarts the miner.
	Apply func() error
	// Healthy returns nil when the miner answers after the start.
	Healthy func(ctx context.Context) error
	// HealthyWait is the time to wait for Healthy after switching (default 60 s).
	HealthyWait time.Duration

	mu  sync.Mutex // serialises Install and Activate
	smu sync.Mutex // protects only st, so that Status() answers during an install
	st  Status
}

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

// pkgSuffix is the end of the package name for this architecture.
func (m *Manager) pkgSuffix() string {
	if strings.HasPrefix(m.Arch, "alpine-") {
		return "-" + m.Arch + ".tar.gz"
	}
	return "-linux-" + m.Arch + ".tar.gz"
}

func (m *Manager) Status() Status {
	m.smu.Lock()
	defer m.smu.Unlock()
	return m.st
}

// Busy tells whether an Install or Activate is running.
func (m *Manager) Busy() bool {
	if m.mu.TryLock() {
		m.mu.Unlock()
		return false
	}
	return true
}

func (m *Manager) set(state, tag, msg string, unsigned bool) {
	m.smu.Lock()
	defer m.smu.Unlock()
	m.st = Status{State: state, Tag: tag, Message: msg, Unsigned: unsigned}
}

func (m *Manager) fetcher() *fetch.Fetcher {
	return &fetch.Fetcher{Client: m.Client, AllowURL: m.AllowURL}
}

func (m *Manager) get(ctx context.Context, raw string, limit int64) (io.ReadCloser, error) {
	return m.fetcher().Get(ctx, raw, limit)
}

func (m *Manager) readAll(ctx context.Context, raw string, limit int64) ([]byte, error) {
	return m.fetcher().ReadAll(ctx, raw, limit)
}

// Releases queries the releases of the fork (newest first, at most 15).
func (m *Manager) Releases(ctx context.Context) ([]Release, error) {
	b, err := m.readAll(ctx, fmt.Sprintf("%s/repos/%s/releases?per_page=15", strings.TrimRight(m.APIBase, "/"), m.Repo), 4<<20)
	if err != nil {
		return nil, err
	}
	var rel []Release
	if err := json.Unmarshal(b, &rel); err != nil {
		return nil, err
	}
	var out []Release
	for _, r := range rel {
		if tagRe.MatchString(r.Tag) && m.pkgAsset(r) != nil {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *Manager) pkgAsset(r Release) *Asset {
	suffix := m.pkgSuffix()
	for i, a := range r.Assets {
		if strings.HasPrefix(a.Name, "bfgminer-") && strings.HasSuffix(a.Name, suffix) {
			return &r.Assets[i]
		}
	}
	return nil
}

func findAsset(r Release, name string) *Asset {
	for i, a := range r.Assets {
		if a.Name == name {
			return &r.Assets[i]
		}
	}
	return nil
}

// Installed returns the installed versions (sorted) and the active one.
func (m *Manager) Installed() (tags []string, current string) {
	ents, _ := os.ReadDir(m.Dir)
	for _, e := range ents {
		if e.IsDir() && tagRe.MatchString(e.Name()) {
			tags = append(tags, e.Name())
		}
	}
	sort.Strings(tags)
	current = m.link("current")
	return tags, current
}

func (m *Manager) link(name string) string {
	t, err := os.Readlink(filepath.Join(m.Dir, name))
	if err != nil || !tagRe.MatchString(t) {
		return ""
	}
	return t
}

func (m *Manager) setLink(name, tag string) error {
	tmp := filepath.Join(m.Dir, "."+name+".tmp")
	_ = os.Remove(tmp)
	if err := os.Symlink(tag, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(m.Dir, name))
}

// Install downloads, verifies and installs the version tag and switches to it.
func (m *Manager) Install(ctx context.Context, tag string) (err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !tagRe.MatchString(tag) {
		return errors.New("invalid version name")
	}
	defer func() {
		if err != nil {
			m.set("error", tag, err.Error(), false)
		}
	}()
	m.set("loading", tag, "Querying the release", false)
	rels, err := m.Releases(ctx)
	if err != nil {
		return fmt.Errorf("querying releases: %w", err)
	}
	var rel *Release
	for i := range rels {
		if rels[i].Tag == tag {
			rel = &rels[i]
		}
	}
	if rel == nil {
		return fmt.Errorf("version %s not found (for %s)", tag, m.Arch)
	}
	pkg := m.pkgAsset(*rel)
	sumsA, sigA := findAsset(*rel, "SHA256SUMS"), findAsset(*rel, "SHA256SUMS.sig")
	if sumsA == nil {
		return errors.New("release contains no SHA256SUMS")
	}
	m.set("loading", tag, "Loading checksums", false)
	sums, err := m.readAll(ctx, sumsA.URL, maxSums)
	if err != nil {
		return fmt.Errorf("SHA256SUMS laden: %w", err)
	}
	unsigned := true
	if sigA != nil && len(m.Keys) > 0 {
		sig, err := m.readAll(ctx, sigA.URL, 4096)
		if err != nil {
			return fmt.Errorf("loading the signature: %w", err)
		}
		if err := verify.VerifySums(sums, sig, m.Keys); err != nil {
			return fmt.Errorf("invalid signature: %w", err)
		}
		unsigned = false
	} else if m.RequireSig {
		return errors.New("release is not signed but a signature is required")
	}

	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	m.set("loading", tag, "Paket laden", unsigned)
	tmpf, err := os.CreateTemp(m.Dir, ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmpf.Name())
	defer tmpf.Close()
	rc, err := m.get(ctx, pkg.URL, maxPackage)
	if err != nil {
		return fmt.Errorf("Paket laden: %w", err)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmpf, h), rc)
	rc.Close()
	if err != nil {
		return fmt.Errorf("Paket laden: %w", err)
	}
	if n > maxPackage {
		return errors.New("package too large")
	}
	m.set("verifying", tag, "Checking checksum", unsigned)
	if err := verify.CheckSum(sums, pkg.Name, hex.EncodeToString(h.Sum(nil))); err != nil {
		return err
	}

	m.set("installing", tag, "Unpacking", unsigned)
	final := filepath.Join(m.Dir, tag)
	stage := final + ".part"
	_ = os.RemoveAll(stage)
	if _, err := tmpf.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := extract(tmpf, stage); err != nil {
		_ = os.RemoveAll(stage)
		return fmt.Errorf("unpacking: %w", err)
	}
	if st, err := os.Stat(filepath.Join(stage, "bin", "bfgminer")); err != nil || st.Mode()&0o111 == 0 {
		_ = os.RemoveAll(stage)
		return errors.New("package contains no executable bin/bfgminer")
	}
	_ = os.RemoveAll(final)
	if err := os.Rename(stage, final); err != nil {
		return err
	}
	if err := m.activateLocked(ctx, tag, unsigned); err != nil {
		return err
	}
	m.prune()
	return nil
}

// Activate switches to an already installed version.
func (m *Manager) Activate(ctx context.Context, tag string) (err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !tagRe.MatchString(tag) {
		return errors.New("invalid version name")
	}
	defer func() {
		if err != nil {
			m.set("error", tag, err.Error(), false)
		}
	}()
	if st, e := os.Stat(filepath.Join(m.Dir, tag, "bin", "bfgminer")); e != nil || st.Mode()&0o111 == 0 {
		return fmt.Errorf("version %s is not installed", tag)
	}
	return m.activateLocked(ctx, tag, false)
}

func (m *Manager) activateLocked(ctx context.Context, tag string, unsigned bool) error {
	prev := m.link("current")
	if prev == tag {
		m.set("done", tag, "Version is already active", unsigned)
		return nil
	}
	m.set("restarting", tag, "Starting the miner with the new version", unsigned)
	if err := m.setLink("current", tag); err != nil {
		return err
	}
	if prev != "" {
		_ = m.setLink("previous", prev)
	}
	fail := func(reason error) error {
		// back to the previous version
		if prev != "" {
			_ = m.setLink("current", prev)
		} else {
			_ = os.Remove(filepath.Join(m.Dir, "current"))
		}
		if m.Apply != nil {
			_ = m.Apply()
		}
		return fmt.Errorf("%w (switched back to %q)", reason, prev)
	}
	if m.Apply != nil {
		if err := m.Apply(); err != nil {
			return fail(fmt.Errorf("restart: %w", err))
		}
	}
	if m.Healthy != nil {
		wait := m.HealthyWait
		if wait == 0 {
			wait = 60 * time.Second
		}
		dl := time.Now().Add(wait)
		var last error
		for time.Now().Before(dl) {
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			last = m.Healthy(cctx)
			cancel()
			if last == nil {
				break
			}
			select {
			case <-ctx.Done():
				return fail(ctx.Err())
			case <-time.After(2 * time.Second):
			}
		}
		if last != nil {
			return fail(fmt.Errorf("miner does not answer: %w", last))
		}
	}
	m.set("done", tag, "Version active", unsigned)
	return nil
}

// prune deletes the oldest versions and keeps the active one, the previous one and at most keepOld in total.
func (m *Manager) prune() {
	tags, cur := m.Installed()
	prev := m.link("previous")
	type v struct {
		tag string
		t   time.Time
	}
	var vs []v
	for _, t := range tags {
		if t == cur || t == prev {
			continue
		}
		if st, err := os.Stat(filepath.Join(m.Dir, t)); err == nil {
			vs = append(vs, v{t, st.ModTime()})
		}
	}
	sort.Slice(vs, func(i, j int) bool { return vs[i].t.After(vs[j].t) })
	free := keepOld - 2
	if free < 0 {
		free = 0
	}
	for i := free; i < len(vs); i++ {
		_ = os.RemoveAll(filepath.Join(m.Dir, vs[i].tag))
	}
}

// extract unpacks the package (paths opt/bfgminer/...) into dest and rejects unsafe entries.
func extract(r io.Reader, dest string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	const prefix = "opt/bfgminer/"
	var total int64
	var links []pendingLink
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return placeLinks(dest, links)
		}
		if err != nil {
			return err
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if name == "opt/bfgminer" || name == "opt" || name == "." {
			continue
		}
		if !strings.HasPrefix(name+"/", prefix) || strings.Contains(name, "..") || path.IsAbs(name) {
			return fmt.Errorf("path not allowed in the package: %q", h.Name)
		}
		rel := strings.TrimPrefix(name, prefix)
		target := filepath.Join(dest, filepath.FromSlash(rel))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			total += h.Size
			if total > maxUnpack {
				return errors.New("package too large unpacked")
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, io.LimitReader(tr, h.Size)); err != nil {
				f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if path.IsAbs(h.Linkname) {
				return fmt.Errorf("absolute link in the package: %q", h.Linkname)
			}
			// Links are created only after all files (see below), so nothing is ever written through a link.
			links = append(links, pendingLink{target: target, to: h.Linkname})
		default:
			// hard links, devices and other entries are skipped
		}
	}
}

// pendingLink is a link from the archive that is created only after all files.
type pendingLink struct{ target, to string }

// placeLinks creates the links and checks each one after resolution on the real file system:
// it must point to an existing place inside dest. A purely textual check is not enough,
// because chains like "sub/a -> .." and "b -> sub/a/.." end up inside textually but outside in fact.
func placeLinks(dest string, links []pendingLink) error {
	root, err := filepath.EvalSymlinks(dest)
	if err != nil {
		return err
	}
	inside := func(p string) bool { return p == root || strings.HasPrefix(p, root+string(filepath.Separator)) }
	for _, l := range links {
		// The nearest existing ancestor of the link location must lie inside (after resolving links created earlier),
		// before anything is created.
		anc := filepath.Dir(l.target)
		for {
			if _, err := os.Lstat(anc); err == nil {
				break
			}
			anc = filepath.Dir(anc)
		}
		realAnc, err := filepath.EvalSymlinks(anc)
		if err != nil || !inside(realAnc) {
			return fmt.Errorf("link %q lies outside the package", l.to)
		}
		if err := os.MkdirAll(filepath.Dir(l.target), 0o755); err != nil {
			return err
		}
		if err := os.Symlink(l.to, l.target); err != nil {
			return fmt.Errorf("creating link %q: %w", l.to, err)
		}
		// Check at once: the target must lie inside after resolution (further links that follow later are allowed,
		// so judge a dead target only at the end).
		if real, err := filepath.EvalSymlinks(l.target); err == nil && !inside(real) {
			_ = os.Remove(l.target)
			return fmt.Errorf("link %q leaves the package", l.to)
		}
	}
	for _, l := range links {
		real, err := filepath.EvalSymlinks(l.target)
		if err != nil {
			return fmt.Errorf("link %q points to nothing: %w", l.to, err)
		}
		if !inside(real) {
			return fmt.Errorf("link %q leaves the package", l.to)
		}
	}
	return nil
}

// ResolveBinary chooses the miner program: downloaded version, shipped version, otherwise fallback.
func ResolveBinary(minersDir, bundledDir, fallback string) string {
	for _, d := range []string{minersDir, bundledDir} {
		if d == "" {
			continue
		}
		p := filepath.Join(d, "current", "bin", "bfgminer")
		if st, err := os.Stat(p); err == nil && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return fallback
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
