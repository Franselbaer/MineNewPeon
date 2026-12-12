// Package update tauscht auf dem Alpine-Image die Konfigurationsdatei der Boot-Partition (minenewpeon.apkovl.tar.gz)
// gegen die einer neuen Version. Sie enthält Daemon, BFGMiner und Systemeinstellungen. Die Datenpartition
// (Passwort, Pools, Einstellungen) bleibt unberührt. Kernel und Firmware ändert dieser Weg nicht.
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
	"github.com/Franselbaer/MineNewPeon/internal/verify"
)

const (
	apkovlName = "minenewpeon.apkovl.tar.gz"
	maxApkovl  = 120 << 20
	maxUnpack  = 400 << 20
	maxSum     = 4096
)

var tagRe = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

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
}

// Status beschreibt den laufenden oder letzten Vorgang für die Oberfläche.
type Status struct {
	State   string `json:"state"` // idle, loading, verifying, writing, restarting, error
	Tag     string `json:"tag"`
	Message string `json:"message"`
}

// Info ist die Antwort auf "gibt es eine neue Version?".
type Info struct {
	Current     string `json:"current"`
	Latest      string `json:"latest"`
	Available   bool   `json:"available"`
	Notes       string `json:"notes"`
	SigEnforced bool   `json:"sig_enforced"` // Update wird nur mit gültiger Signatur installiert
	Supported   bool   `json:"supported"`    // false: kein Alpine-Image mit Boot-Partition, Update nicht möglich
	Reason      string `json:"reason,omitempty"`
	// Versions are the last releases (newest first) that can be installed on this device, including the
	// installed one. Older entries allow going back.
	Versions []Version `json:"versions"`
}

// Version is one installable release.
type Version struct {
	Tag     string `json:"tag"`
	Current bool   `json:"current"`
	Notes   string `json:"notes"`
}

// keepVersions is how many releases are offered (the installed one counts).
const keepVersions = 3

type Manager struct {
	APIBase string // https://api.github.com
	Repo    string // Franselbaer/MineNewPeon
	Arch    string // armv6, armv7 oder aarch64
	Current string // laufende Version, zum Beispiel v0.1.6; "dev" für Entwicklungsstände
	BootDir string // /media/mmcblk0p1
	WorkDir string // Zwischenspeicher auf der Datenpartition
	Client  *http.Client
	// AllowURL: siehe fetch.Fetcher.
	AllowURL func(*url.URL) bool
	// Keys sind die fest eingebauten Release-Schlüssel. RequireSig verlangt eine gültige Signatur der Prüfsummen
	// (gilt, sobald Schlüssel eingebaut sind); sonst wird unsigniert installiert und das angezeigt.
	Keys       []ed25519.PublicKey
	RequireSig bool
	// Remount hängt die Boot-Partition beschreibbar (true) oder schreibgeschützt (false) ein.
	Remount func(rw bool) error
	// Restart startet das Gerät neu.
	Restart func() error

	// CacheTTL keeps the list of releases for this long, so that opening the page repeatedly does not use up the
	// unauthenticated GitHub limit (60 requests per hour and address). Zero: no cache.
	CacheTTL time.Duration

	cmu      sync.Mutex
	cached   []Release
	cachedAt time.Time

	mu  sync.Mutex // serialisiert Install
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

// MarkStarted resets the status before a background update starts, so that the interface
// does not show the error of an earlier attempt while the new one begins.
func (m *Manager) MarkStarted() { m.set("loading", "", "Starting") }

// Busy sagt, ob gerade ein Update läuft.
func (m *Manager) Busy() bool {
	if !m.mu.TryLock() {
		return true
	}
	m.mu.Unlock()
	return false
}

// parseTag zerlegt "v1.2.3" in Zahlen.
func parseTag(t string) ([3]int, bool) {
	var v [3]int
	if !tagRe.MatchString(t) {
		return v, false
	}
	for i, p := range strings.Split(t[1:], ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// Newer sagt, ob a eine höhere Version als b ist. Ungültige Namen sind nie neuer.
func Newer(a, b string) bool {
	x, ok1 := parseTag(a)
	y, ok2 := parseTag(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

func (m *Manager) assetName(tag string) string {
	return fmt.Sprintf("minenewpeon-%s-alpine-%s.apkovl.tar.gz", tag, m.Arch)
}

// sumsName ist die Prüfsummendatei zum Paket (Format von sha256sum), die signiert wird.
func (m *Manager) sumsName() string { return "SHA256SUMS-alpine-" + m.Arch }

// supported prüft, ob dieses System aktualisiert werden kann.
func (m *Manager) supported() (bool, string) {
	if ok, why := m.bootReady(); !ok {
		return false, why
	}
	if _, ok := parseTag(m.Current); !ok {
		return false, "Entwicklungsstand ohne Versionsnummer"
	}
	return true, ""
}

// bootReady prüft, ob die Boot-Partition des Alpine-Images vorhanden ist (Voraussetzung für Update und Upload).
func (m *Manager) bootReady() (bool, string) {
	if m.Arch == "" || m.BootDir == "" || m.Remount == nil || m.Restart == nil {
		return false, "Update ist hier nicht eingerichtet"
	}
	if _, err := os.Stat(filepath.Join(m.BootDir, apkovlName)); err != nil {
		return false, "Dieses System startet nicht von einem MineNewPeon-Image (Boot-Partition ohne " + apkovlName + ")"
	}
	return true, ""
}

// releases returns the installable releases for this architecture, newest first. A release is installable if it has
// the package and the checksum list. Drafts and pre-releases are skipped.
func (m *Manager) releases(ctx context.Context) ([]Release, error) {
	m.cmu.Lock()
	defer m.cmu.Unlock()
	if m.CacheTTL > 0 && m.cached != nil && time.Since(m.cachedAt) < m.CacheTTL {
		return m.cached, nil
	}
	out, err := m.fetchReleases(ctx)
	if err == nil && m.CacheTTL > 0 {
		m.cached, m.cachedAt = out, time.Now()
	}
	return out, err
}

func (m *Manager) fetchReleases(ctx context.Context) ([]Release, error) {
	b, err := m.fetcher().ReadAll(ctx, fmt.Sprintf("%s/repos/%s/releases?per_page=10", strings.TrimRight(m.APIBase, "/"), m.Repo), 4<<20)
	if err != nil {
		return nil, err
	}
	var rel []Release
	if err := json.Unmarshal(b, &rel); err != nil {
		return nil, err
	}
	var out []Release
	for _, r := range rel {
		if r.Draft || r.Prerelease || !tagRe.MatchString(r.Tag) || findAsset(r, m.assetName(r.Tag)) == nil || findAsset(r, m.sumsName()) == nil {
			continue
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return Newer(out[i].Tag, out[j].Tag) })
	return out, nil
}

// latest returns the newest installable release (nil if there is none).
func (m *Manager) latest(ctx context.Context) (*Release, error) {
	rels, err := m.releases(ctx)
	if err != nil || len(rels) == 0 {
		return nil, err
	}
	return &rels[0], nil
}

func findAsset(r Release, name string) *Asset {
	for i := range r.Assets {
		if r.Assets[i].Name == name {
			return &r.Assets[i]
		}
	}
	return nil
}

// Check fragt die neueste Version ab.
func (m *Manager) Check(ctx context.Context) (Info, error) {
	ok, why := m.supported()
	info := Info{Current: m.Current, Supported: ok, Reason: why, SigEnforced: len(m.Keys) > 0 && m.RequireSig}
	if !ok {
		return info, nil
	}
	rels, err := m.releases(ctx)
	if err != nil {
		return info, err
	}
	if len(rels) == 0 {
		return info, nil
	}
	for i, x := range rels {
		if i >= keepVersions {
			break
		}
		notes := x.Body
		if len(notes) > 1500 {
			notes = notes[:1500] + "..."
		}
		info.Versions = append(info.Versions, Version{Tag: x.Tag, Current: x.Tag == m.Current, Notes: notes})
	}
	r := &rels[0]
	info.Latest = r.Tag
	info.Available = Newer(r.Tag, m.Current)
	info.Notes = r.Body
	if len(info.Notes) > 1500 {
		info.Notes = info.Notes[:1500] + "..."
	}
	return info, nil
}

// Install downloads a version, checks it, replaces the boot configuration and restarts the device.
// wantTag is the version to install; empty means the newest one (only if it is newer than the installed one).
// A named version must be among the last offered releases and may be older (going back).
func (m *Manager) Install(ctx context.Context, wantTag string) (err error) {
	if !m.mu.TryLock() {
		return errors.New("ein Update läuft bereits")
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
	m.set("loading", "", "Release abfragen")
	rels, err := m.releases(ctx)
	if err != nil {
		return fmt.Errorf("Release abfragen: %w", err)
	}
	var r *Release
	switch {
	case wantTag == "":
		if len(rels) > 0 && Newer(rels[0].Tag, m.Current) {
			r = &rels[0]
		} else {
			return errors.New("keine neuere Version vorhanden")
		}
	case wantTag == m.Current:
		return errors.New("diese Version läuft bereits")
	default:
		for i := range rels {
			if i < keepVersions && rels[i].Tag == wantTag {
				r = &rels[i]
			}
		}
		if r == nil {
			return fmt.Errorf("Version %s steht nicht zur Auswahl", wantTag)
		}
	}
	tag = r.Tag
	pkg := findAsset(*r, m.assetName(tag))
	sumA, sigA := findAsset(*r, m.sumsName()), findAsset(*r, m.sumsName()+".sig")
	if sumA == nil {
		return errors.New("Release enthält keine Prüfsummen (" + m.sumsName() + ") für das Update")
	}
	sums, err := m.fetcher().ReadAll(ctx, sumA.URL, maxSum)
	if err != nil {
		return fmt.Errorf("Prüfsummen laden: %w", err)
	}
	switch {
	case sigA != nil && len(m.Keys) > 0:
		sig, err := m.fetcher().ReadAll(ctx, sigA.URL, 4096)
		if err != nil {
			return fmt.Errorf("Signatur laden: %w", err)
		}
		if err := verify.VerifySums(sums, sig, m.Keys); err != nil {
			return fmt.Errorf("Signatur ungültig: %w", err)
		}
	case m.RequireSig && len(m.Keys) > 0:
		return errors.New("Update ist nicht signiert, die Signatur ist aber vorgeschrieben")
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
		return errors.New("Update zu groß")
	}
	m.set("verifying", tag, "Prüfsumme und Inhalt prüfen")
	want := hex.EncodeToString(h.Sum(nil))
	if err := verify.CheckSum(sums, m.assetName(tag), want); err != nil {
		return fmt.Errorf("Prüfsumme des Updates stimmt nicht: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := checkApkovl(tmp); err != nil {
		return fmt.Errorf("Inhalt ungültig: %w", err)
	}

	m.set("writing", tag, "Auf die Boot-Partition schreiben")
	if err := m.swap(tmp, want); err != nil {
		return err
	}
	m.set("restarting", tag, "Gerät startet neu")
	return m.Restart()
}

// checkApkovl prüft, ob das Archiv lesbar ist und das Nötigste enthält. Entpackt wird nichts.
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
			return fmt.Errorf("unzulässiger Pfad %q", h.Name)
		}
		n, err := io.Copy(io.Discard, tr)
		if err != nil {
			return err
		}
		if total += n; total > maxUnpack {
			return errors.New("entpackt zu groß")
		}
		if _, ok := need[name]; ok {
			need[name] = true
		}
	}
	for k, v := range need {
		if !v {
			return fmt.Errorf("%s fehlt", k)
		}
	}
	return nil
}

// swap schreibt die neue Datei unter Hilfsnamen, sichert die alte als .bak und tauscht per Umbenennen.
// Die Boot-Partition ist danach wieder schreibgeschützt (auch im Fehlerfall).
func (m *Manager) swap(src *os.File, wantSum string) (err error) {
	if err := m.Remount(true); err != nil {
		return fmt.Errorf("Boot-Partition beschreibbar einhängen: %w", err)
	}
	defer func() {
		if e := m.Remount(false); e != nil && err == nil {
			err = fmt.Errorf("Boot-Partition wieder schreibgeschützt einhängen: %w", e)
		}
	}()
	cur := filepath.Join(m.BootDir, apkovlName)
	nw := cur + ".new"
	bak := cur + ".bak"
	_ = os.Remove(nw)
	if err := copyFile(cur, bak); err != nil {
		return fmt.Errorf("Sicherung der alten Datei: %w", err)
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
		return fmt.Errorf("Schreiben: %w", err)
	}
	if hex.EncodeToString(h.Sum(nil)) != wantSum {
		_ = os.Remove(nw)
		return errors.New("Prüfsumme nach dem Schreiben stimmt nicht")
	}
	if err := os.Rename(nw, cur); err != nil {
		_ = os.Remove(nw)
		return fmt.Errorf("Umbenennen: %w", err)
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
