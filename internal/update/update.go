// Package update replaces, on the Alpine image, the overlay file of the boot partition (minenewpeon.apkovl.tar.gz)
// with that of a new version. It contains the daemon, BFGMiner and system settings. The data partition
// (password, pools, settings) stays untouched. This way does not change the kernel or the firmware.
//
// On an image with A/B boot (see package slot) a release that carries a boot set is written into the second boot
// slot instead, as a complete system including kernel and firmware, and started once as a trial boot.
package update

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
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/fetch"
	"github.com/Franselbaer/MineNewPeon/internal/slot"
	"github.com/Franselbaer/MineNewPeon/internal/verify"
)

const (
	apkovlName = "minenewpeon.apkovl.tar.gz"
	maxApkovl  = 120 << 20
	maxSlotPkg = 200 << 20 // boot set of a slot (about 80 MB)
	maxUnpack  = 400 << 20
	maxSum     = 4096
	maxMeta    = 16 << 10
	// baseName is the marker on the boot partition. The image build writes it; updates never replace it.
	baseName = "minenewpeon-base"
)

// tagRe matches a release tag: vX.Y.Z, or a pre-release vX.Y.Z-beta.N or vX.Y.Z-rc.N.
var tagRe = regexp.MustCompile(`^v([0-9]+)\.([0-9]+)\.([0-9]+)(?:-(beta|rc)\.([0-9]+))?$`)

type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

type Release struct {
	Tag        string  `json:"tag_name"`
	Prerelease bool    `json:"prerelease"`
	Draft      bool    `json:"draft"`
	Body       string  `json:"body"`
	Assets     []Asset `json:"assets"`
	// Meta is the content of the release info file (nil for releases without one: base generation 1, no notes).
	Meta *Meta `json:"-"`
}

// Meta is the per-release info file (minenewpeon-<tag>-info.json).
//
// Base is the generation of the system underneath the daemon (Alpine, kernel, partition layout). An update
// package can only be installed on a device whose base marker is at least this high. A higher value means:
// write a new image. Breaking lists changes the user has to acknowledge before installing.
type Meta struct {
	Base     int      `json:"base"`
	Breaking []string `json:"breaking,omitempty"`
}

func metaName(tag string) string { return "minenewpeon-" + tag + "-info.json" }

// parseMeta reads and validates an info file.
func parseMeta(b []byte) (*Meta, error) {
	var m Meta
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m.Base < 1 || m.Base > 1000 {
		return nil, fmt.Errorf("invalid base generation %d", m.Base)
	}
	if len(m.Breaking) > 20 {
		return nil, errors.New("too many breaking notes")
	}
	for _, t := range m.Breaking {
		if len(t) > 400 {
			return nil, errors.New("breaking note too long")
		}
	}
	return &m, nil
}

// base returns the base generation of the release (1 without an info file).
func (r Release) base() int {
	if r.Meta == nil {
		return 1
	}
	return r.Meta.Base
}

// Status describes the running or last operation for the web interface.
type Status struct {
	State   string `json:"state"` // idle, loading, verifying, writing, restarting, error
	Tag     string `json:"tag"`
	Message string `json:"message"`
	// Done and Total are bytes of the boot set that went into the second slot (Total 0: no progress known).
	Done  int64 `json:"done,omitempty"`
	Total int64 `json:"total,omitempty"`
}

// SlotOps is the A/B boot support (package slot); nil or not ready means: replace the overlay in place.
type SlotOps interface {
	Ready() (slot.Layout, error)
	WriteSet(r io.Reader, base int) error
	Trial(tag string) error
	Invalidate() error
	Status() slot.Status
}

// Info is the answer to "is there a new version?".
type Info struct {
	Current     string `json:"current"`
	Latest      string `json:"latest"`
	Available   bool   `json:"available"`
	Notes       string `json:"notes"`
	SigEnforced bool   `json:"sig_enforced"` // the update is installed only with a valid signature
	Supported   bool   `json:"supported"`    // false: no Alpine image with a boot partition, update not possible
	Reason      string `json:"reason,omitempty"`
	// Versions are the last releases (newest first) that can be installed on this device, including the
	// installed one. Older entries allow going back.
	Versions []Version `json:"versions"`
	// Beta tells whether beta and rc releases are offered (setting of the device).
	Beta bool `json:"beta"`
	// Base is the base generation of this device (marker file on the boot partition, 1 if there is none).
	Base int `json:"base"`
	// Breaking are the notes of the newest installable release that the user must acknowledge.
	Breaking []string `json:"breaking,omitempty"`
	// NewImage is set when a newer release exists that cannot be installed as an update because the base
	// system changed. The user has to write a new image (backup first).
	NewImage *NewImage `json:"new_image,omitempty"`
	// Slot is the state of the A/B boot (nil without A/B support in this build).
	Slot *slot.Status `json:"slot,omitempty"`
}

// NewImage describes a release that needs a freshly written boot medium.
type NewImage struct {
	Tag      string   `json:"tag"`
	Base     int      `json:"base"`
	Notes    string   `json:"notes"`
	Breaking []string `json:"breaking,omitempty"`
}

// Version is one installable release.
type Version struct {
	Tag     string `json:"tag"`
	Current bool   `json:"current"`
	// Pre: beta or release candidate. Older: lower than the running version (going back).
	Pre      bool     `json:"pre,omitempty"`
	Older    bool     `json:"older,omitempty"`
	Notes    string   `json:"notes"`
	Breaking []string `json:"breaking,omitempty"`
}

// keepVersions is how many releases are offered (the installed one counts).
const keepVersions = 3

type Manager struct {
	APIBase string // https://api.github.com
	Repo    string // Franselbaer/MineNewPeon
	Arch    string // armv6, armv7 or aarch64
	Current string // running version, for example v0.1.6; "dev" for development builds
	BootDir string // /media/mmcblk0p1
	WorkDir string // scratch space on the data partition
	Client  *http.Client
	// AllowURL: see fetch.Fetcher.
	AllowURL func(*url.URL) bool
	// Keys are the built-in release keys. RequireSig demands a valid signature of the checksums
	// (applies as soon as keys are built in); otherwise the update is installed unsigned and that is shown.
	Keys       []ed25519.PublicKey
	RequireSig bool
	// Remount mounts the boot partition writable (true) or read-only (false).
	Remount func(rw bool) error
	// Restart reboots the device.
	Restart func() error
	// Slots is the A/B boot support (optional).
	Slots SlotOps

	// CacheTTL keeps the list of releases for this long, so that opening the page repeatedly does not use up the
	// unauthenticated GitHub limit (60 requests per hour and address). Zero: no cache.
	CacheTTL time.Duration

	// Beta tells whether beta and rc releases are offered (nil: no). It is read on every query, so a change
	// takes effect at once.
	Beta func() bool

	cmu   sync.Mutex
	cache [2]struct { // index 0: without, 1: with beta and rc releases
		rels []Release
		at   time.Time
	}

	mu  sync.Mutex // serialises Install
	smu sync.Mutex
	st  Status
}

func (m *Manager) fetcher() *fetch.Fetcher {
	return &fetch.Fetcher{Client: m.Client, AllowURL: m.AllowURL}
}

func (m *Manager) Status() Status {
	m.smu.Lock()
	defer m.smu.Unlock()
	if m.st.State == "" {
		return Status{State: "idle"}
	}
	return m.st
}

func (m *Manager) set(state, tag, msg string) {
	m.smu.Lock()
	defer m.smu.Unlock()
	m.st = Status{State: state, Tag: tag, Message: msg}
}

// setProgress records how many bytes of total are done (same state as before).
func (m *Manager) setProgress(done, total int64) {
	m.smu.Lock()
	defer m.smu.Unlock()
	m.st.Done, m.st.Total = done, total
}

// MarkStarted resets the status before a background update starts, so that the interface
// does not show the error of an earlier attempt while the new one begins.
func (m *Manager) MarkStarted() { m.set("loading", "", "Starting") }

// Busy tells whether an update is running.
func (m *Manager) Busy() bool {
	if !m.mu.TryLock() {
		return true
	}
	m.mu.Unlock()
	return false
}

// tagVersion is a parsed release tag. Rank orders the stages of one version: beta (1), rc (2), final (3).
type tagVersion struct {
	num  [3]int
	rank int
	pre  int // number of the beta or rc
}

// parseTag splits "v1.2.3" or "v1.2.3-beta.4" into its parts.
func parseTag(t string) (tagVersion, bool) {
	var v tagVersion
	m := tagRe.FindStringSubmatch(t)
	if m == nil {
		return v, false
	}
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return v, false
		}
		v.num[i] = n
	}
	v.rank = 3
	if m[4] != "" {
		n, err := strconv.Atoi(m[5])
		if err != nil {
			return v, false
		}
		v.rank, v.pre = 1, n
		if m[4] == "rc" {
			v.rank = 2
		}
	}
	return v, true
}

// IsPre tells whether the tag is a beta or release candidate (vX.Y.Z-beta.N, vX.Y.Z-rc.N).
func IsPre(tag string) bool {
	v, ok := parseTag(tag)
	return ok && v.rank < 3
}

// Newer tells whether a is a higher version than b. Invalid names are never newer. Before the final release the
// order is beta, then rc: v0.2.0-beta.2 < v0.2.0-rc.1 < v0.2.0.
func Newer(a, b string) bool {
	x, ok1 := parseTag(a)
	y, ok2 := parseTag(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range x.num {
		if x.num[i] != y.num[i] {
			return x.num[i] > y.num[i]
		}
	}
	if x.rank != y.rank {
		return x.rank > y.rank
	}
	return x.pre > y.pre
}

func (m *Manager) assetName(tag string) string {
	return fmt.Sprintf("minenewpeon-%s-alpine-%s.apkovl.tar.gz", tag, m.Arch)
}

// slotName is the boot set of a release (all files of a boot partition), for A/B boot.
func (m *Manager) slotName(tag string) string {
	return fmt.Sprintf("minenewpeon-%s-alpine-%s.slot.tar.gz", tag, m.Arch)
}

// ovlPath is the overlay file of the running slot: the one written with the image, or the one of a slot that an
// update wrote.
func (m *Manager) ovlPath() string {
	cur := filepath.Join(m.BootDir, apkovlName)
	if _, err := os.Stat(cur); err != nil {
		if alt := filepath.Join(m.BootDir, slot.OvlName); fileExists(alt) {
			return alt
		}
	}
	return cur
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// sumsName is the checksum file of the package (sha256sum format) that is signed.
func (m *Manager) sumsName() string { return "SHA256SUMS-alpine-" + m.Arch }

// supported checks whether this system can be updated.
func (m *Manager) supported() (bool, string) {
	if ok, why := m.bootReady(); !ok {
		return false, why
	}
	if _, ok := parseTag(m.Current); !ok {
		return false, "Development build without a version number"
	}
	return true, ""
}

// LocalBase returns the base generation of this device. Without a marker (images before the marker existed)
// it is 1.
func (m *Manager) LocalBase() int {
	b, err := os.ReadFile(filepath.Join(m.BootDir, baseName))
	if err != nil {
		return 1
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n < 1 || n > 1000 {
		return 1
	}
	return n
}

// installable tells whether the release can be installed here as an update: it has the package and the
// checksums, and the base generation fits.
func (m *Manager) installable(r Release) bool {
	return findAsset(r, m.assetName(r.Tag)) != nil && findAsset(r, m.sumsName()) != nil && r.base() <= m.LocalBase()
}

// bootReady checks whether the boot partition of the Alpine image is present (precondition for the update).
func (m *Manager) bootReady() (bool, string) {
	if m.Arch == "" || m.BootDir == "" || m.Remount == nil || m.Restart == nil {
		return false, "Update is not set up here"
	}
	if !fileExists(m.ovlPath()) {
		return false, "This system does not boot from a MineNewPeon image (boot partition without " + apkovlName + ")"
	}
	return true, ""
}

// releases returns the installable releases for this architecture, newest first. A release is installable if it has
// the package and the checksum list. Drafts are skipped; beta and rc releases only with the beta setting.
func (m *Manager) releases(ctx context.Context) ([]Release, error) {
	beta := m.Beta != nil && m.Beta()
	i := 0
	if beta {
		i = 1
	}
	m.cmu.Lock()
	defer m.cmu.Unlock()
	if c := &m.cache[i]; m.CacheTTL > 0 && c.rels != nil && time.Since(c.at) < m.CacheTTL {
		return c.rels, nil
	}
	out, err := m.fetchReleases(ctx, beta)
	if err == nil && m.CacheTTL > 0 {
		m.cache[i].rels, m.cache[i].at = out, time.Now()
	}
	return out, err
}

func (m *Manager) fetchReleases(ctx context.Context, beta bool) ([]Release, error) {
	b, err := m.fetcher().ReadAll(ctx, fmt.Sprintf("%s/repos/%s/releases?per_page=30", strings.TrimRight(m.APIBase, "/"), m.Repo), 4<<20)
	if err != nil {
		return nil, err
	}
	var rel []Release
	if err := json.Unmarshal(b, &rel); err != nil {
		return nil, err
	}
	var out []Release
	for _, r := range rel {
		if r.Draft || !tagRe.MatchString(r.Tag) {
			continue
		}
		// A pre-release is a tag with a beta or rc suffix. A final tag that GitHub marks as pre-release stays hidden.
		if IsPre(r.Tag) && !beta || !IsPre(r.Tag) && r.Prerelease {
			continue
		}
		// A release is listed if it holds the update package, or an info file (image-only releases, which
		// the interface shows as "new image needed").
		pkg := findAsset(r, m.assetName(r.Tag)) != nil && findAsset(r, m.sumsName()) != nil
		if !pkg && findAsset(r, metaName(r.Tag)) == nil {
			continue
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return Newer(out[i].Tag, out[j].Tag) })
	for i := range out {
		if i >= keepVersions+2 {
			break
		}
		out[i].Meta = m.loadMeta(ctx, out[i])
	}
	// An image-only release without a readable info file cannot be judged: drop it.
	kept := out[:0]
	for _, r := range out {
		if findAsset(r, m.assetName(r.Tag)) == nil && r.Meta == nil {
			continue
		}
		kept = append(kept, r)
	}
	return kept, nil
}

// loadMeta fetches the info file of a release. Failure gives nil (treated as base generation 1 without notes).
func (m *Manager) loadMeta(ctx context.Context, r Release) *Meta {
	a := findAsset(r, metaName(r.Tag))
	if a == nil {
		return nil
	}
	b, err := m.fetcher().ReadAll(ctx, a.URL, maxMeta)
	if err != nil {
		return nil
	}
	meta, err := parseMeta(b)
	if err != nil {
		return nil
	}
	return meta
}

func findAsset(r Release, name string) *Asset {
	for i := range r.Assets {
		if r.Assets[i].Name == name {
			return &r.Assets[i]
		}
	}
	return nil
}

// Check asks for the newest version.
func (m *Manager) Check(ctx context.Context) (Info, error) {
	ok, why := m.supported()
	info := Info{Current: m.Current, Supported: ok, Reason: why, SigEnforced: len(m.Keys) > 0 && m.RequireSig, Beta: m.Beta != nil && m.Beta()}
	if !ok {
		return info, nil
	}
	info.Base = m.LocalBase()
	if m.Slots != nil {
		st := m.Slots.Status()
		info.Slot = &st
	}
	rels, err := m.releases(ctx)
	if err != nil {
		return info, err
	}
	shorten := func(t string) string {
		if len(t) > 1500 {
			return t[:1500] + "..."
		}
		return t
	}
	var inst []Release
	for _, x := range rels {
		if m.installable(x) {
			inst = append(inst, x)
		} else if info.NewImage == nil && Newer(x.Tag, m.Current) && x.base() > info.Base {
			info.NewImage = &NewImage{Tag: x.Tag, Base: x.base(), Notes: shorten(x.Body)}
			if x.Meta != nil {
				info.NewImage.Breaking = x.Meta.Breaking
			}
		}
	}
	for i, x := range inst {
		if i >= keepVersions {
			break
		}
		v := Version{Tag: x.Tag, Current: x.Tag == m.Current, Pre: IsPre(x.Tag), Older: Newer(m.Current, x.Tag), Notes: shorten(x.Body)}
		if x.Meta != nil {
			v.Breaking = x.Meta.Breaking
		}
		info.Versions = append(info.Versions, v)
	}
	if len(inst) == 0 {
		return info, nil
	}
	r := &inst[0]
	info.Latest = r.Tag
	info.Available = Newer(r.Tag, m.Current)
	info.Notes = shorten(r.Body)
	if r.Meta != nil {
		info.Breaking = r.Meta.Breaking
	}
	return info, nil
}

// Install downloads a version, checks it, replaces the boot configuration and restarts the device.
// wantTag is the version to install; empty means the newest one (only if it is newer than the installed one).
// A named version must be among the last offered releases and may be older (going back).
// A release with breaking changes is installed only with ack set (the user saw the notes).
func (m *Manager) Install(ctx context.Context, wantTag string, ack bool) (err error) {
	if !m.mu.TryLock() {
		return errors.New("an update is already running")
	}
	defer m.mu.Unlock()
	tag := ""
	defer func() {
		if err != nil {
			m.set("error", tag, err.Error())
		}
	}()
	if ok, why := m.supported(); !ok {
		return errors.New(why)
	}
	m.set("loading", "", "Querying the release")
	all, err := m.releases(ctx)
	if err != nil {
		return fmt.Errorf("querying the release: %w", err)
	}
	var rels []Release
	for _, x := range all {
		if m.installable(x) {
			rels = append(rels, x)
		} else if x.Tag == wantTag {
			return fmt.Errorf("%s needs a new image (base generation %d, this device has %d): write the image and restore a backup", x.Tag, x.base(), m.LocalBase())
		}
	}
	var r *Release
	switch {
	case wantTag == "":
		if len(rels) > 0 && Newer(rels[0].Tag, m.Current) {
			r = &rels[0]
		} else {
			return errors.New("no newer version available")
		}
	case wantTag == m.Current:
		return errors.New("this version is already running")
	default:
		for i := range rels {
			if i < keepVersions && rels[i].Tag == wantTag {
				r = &rels[i]
			}
		}
		if r == nil {
			return fmt.Errorf("version %s is not among the choices", wantTag)
		}
	}
	tag = r.Tag
	if r.Meta != nil && len(r.Meta.Breaking) > 0 && !ack {
		return fmt.Errorf("%s has breaking changes: acknowledge them first", tag)
	}
	pkg := findAsset(*r, m.assetName(tag))
	sumA, sigA := findAsset(*r, m.sumsName()), findAsset(*r, m.sumsName()+".sig")
	if sumA == nil {
		return errors.New("release contains no checksums (" + m.sumsName() + ") for the update")
	}
	sums, err := m.fetcher().ReadAll(ctx, sumA.URL, maxSum)
	if err != nil {
		return fmt.Errorf("loading checksums: %w", err)
	}
	switch {
	case sigA != nil && len(m.Keys) > 0:
		sig, err := m.fetcher().ReadAll(ctx, sigA.URL, 4096)
		if err != nil {
			return fmt.Errorf("loading the signature: %w", err)
		}
		if err := verify.VerifySums(sums, sig, m.Keys); err != nil {
			return fmt.Errorf("invalid signature: %w", err)
		}
	case m.RequireSig && len(m.Keys) > 0:
		return errors.New("update is not signed but a signature is required")
	}

	// A/B boot: a release with a boot set goes into the second slot (complete system, trial boot).
	if m.Slots != nil {
		if _, rerr := m.Slots.Ready(); rerr == nil {
			if sl := findAsset(*r, m.slotName(tag)); sl != nil {
				return m.installSlot(ctx, tag, sl, sums)
			}
		}
	}

	if err := os.MkdirAll(m.WorkDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.WorkDir, ".update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	m.set("loading", tag, "Update laden")
	rc, err := m.fetcher().Get(ctx, pkg.URL, maxApkovl)
	if err != nil {
		return fmt.Errorf("Update laden: %w", err)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), rc)
	rc.Close()
	if err != nil {
		return fmt.Errorf("Update laden: %w", err)
	}
	if n > maxApkovl {
		return errors.New("update too large")
	}
	m.set("verifying", tag, "Checking checksum and content")
	want := hex.EncodeToString(h.Sum(nil))
	if err := verify.CheckSum(sums, m.assetName(tag), want); err != nil {
		return fmt.Errorf("checksum of the update does not match: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := checkApkovl(tmp); err != nil {
		return fmt.Errorf("invalid content: %w", err)
	}

	m.set("writing", tag, "Writing to the boot partition")
	if err := m.swap(tmp, want); err != nil {
		return err
	}
	m.set("restarting", tag, "Device is rebooting")
	return m.Restart()
}

// counter counts the bytes that pass through a writer.
type counter struct {
	n  int64
	fn func(int64) // called with the running total (optional)
}

func (c *counter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	if c.fn != nil {
		c.fn(c.n)
	}
	return len(p), nil
}

// installSlot streams the boot set into the second slot (nothing is kept in memory or on the data partition),
// checks the checksum of the whole stream and starts the trial boot. The running slot stays untouched. A boot set
// with a wrong checksum never becomes bootable: autoboot.txt is only changed after the check.
func (m *Manager) installSlot(ctx context.Context, tag string, a *Asset, sums []byte) error {
	// During a trial boot the other slot is the way back: do not touch it.
	if l, err := m.Slots.Ready(); err != nil || l.Trial {
		return errors.New("a trial boot is running or A/B boot is not ready: restart the device first")
	}
	m.set("loading", tag, "Writing the new system into the second boot slot")
	rc, err := m.fetcher().Get(ctx, a.URL, maxSlotPkg)
	if err != nil {
		return fmt.Errorf("loading the boot set: %w", err)
	}
	defer rc.Close()
	h := sha256.New()
	n := counter{fn: func(done int64) { m.setProgress(done, a.Size) }}
	// Whatever fails from here on, the second slot is cleared again: content that was not verified must not stay
	// bootable (the next trial boot would start it).
	fail := func(err error) error {
		if e := m.Slots.Invalidate(); e != nil {
			return fmt.Errorf("%w (and clearing the slot failed: %v)", err, e)
		}
		return err
	}
	if err := m.Slots.WriteSet(io.TeeReader(rc, io.MultiWriter(h, &n)), m.LocalBase()); err != nil {
		return fail(fmt.Errorf("writing the boot slot: %w", err))
	}
	if n.n > maxSlotPkg {
		return fail(errors.New("boot set too large"))
	}
	m.set("verifying", tag, "Checking the checksum of the boot set")
	if err := verify.CheckSum(sums, a.Name, hex.EncodeToString(h.Sum(nil))); err != nil {
		return fail(fmt.Errorf("checksum of the boot set does not match: %w", err))
	}
	m.set("restarting", tag, "Device restarts into the new system (trial boot)")
	if err := m.Slots.Trial(tag); err != nil {
		return fmt.Errorf("starting the trial boot: %w", err)
	}
	return nil
}

// checkApkovl checks that the archive is readable and holds the essentials. Nothing is unpacked.
func checkApkovl(r io.Reader) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	need := map[string]bool{"usr/local/bin/minenewpeon": false, "etc/init.d/minenewpeon": false, "etc/fstab": false}
	var total int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(h.Name)), "./")
		if name == ".." || strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") {
			return fmt.Errorf("invalid path %q", h.Name)
		}
		n, err := io.Copy(io.Discard, tr)
		if err != nil {
			return err
		}
		if total += n; total > maxUnpack {
			return errors.New("too large unpacked")
		}
		if _, ok := need[name]; ok {
			need[name] = true
		}
	}
	for k, v := range need {
		if !v {
			return fmt.Errorf("%s missing", k)
		}
	}
	return nil
}

// swap writes the new file under a temporary name, keeps the old one as .bak and swaps by renaming.
// Afterwards the boot partition is read-only again (also on failure).
func (m *Manager) swap(src *os.File, wantSum string) (err error) {
	if err := m.Remount(true); err != nil {
		return fmt.Errorf("mounting the boot partition writable: %w", err)
	}
	defer func() {
		if e := m.Remount(false); e != nil && err == nil {
			err = fmt.Errorf("mounting the boot partition read-only again: %w", e)
		}
	}()
	cur := m.ovlPath()
	nw := cur + ".new"
	bak := cur + ".bak"
	_ = os.Remove(nw)
	if err := copyFile(cur, bak); err != nil {
		return fmt.Errorf("backing up the old file: %w", err)
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	dst, err := os.OpenFile(nw, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(dst, h), src)
	if err == nil {
		err = dst.Sync()
	}
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(nw)
		return fmt.Errorf("writing: %w", err)
	}
	if hex.EncodeToString(h.Sum(nil)) != wantSum {
		_ = os.Remove(nw)
		return errors.New("checksum does not match after writing")
	}
	if err := os.Rename(nw, cur); err != nil {
		_ = os.Remove(nw)
		return fmt.Errorf("renaming: %w", err)
	}
	syncDir(m.BootDir)
	return nil
}

func syncDir(d string) {
	if f, err := os.Open(d); err == nil {
		_ = f.Sync()
		f.Close()
	}
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
