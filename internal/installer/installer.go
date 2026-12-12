// Package installer lädt Miner-Versionen aus den Releases des Forks, prüft sie, entpackt sie sicher
// auf die Datenpartition und schaltet zwischen Versionen um (mit automatischem Rückfall).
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

// Status beschreibt den laufenden oder letzten Vorgang für die Oberfläche.
type Status struct {
	State    string `json:"state"` // idle, loading, verifying, installing, restarting, done, error
	Tag      string `json:"tag"`
	Message  string `json:"message"`
	Unsigned bool   `json:"unsigned"` // Paket wurde ohne Signaturprüfung installiert
}

type Manager struct {
	APIBase string // z. B. https://api.github.com
	Repo    string // Franselbaer/bfgminer
	Dir     string // <state_dir>/miners/bfgminer
	Arch    string // amd64, arm64 oder armhf
	Client  *http.Client
	// AllowURL entscheidet, von welchen Adressen Pakete geladen werden dürfen. Standard: nur GitHub über https.
	AllowURL func(*url.URL) bool
	Keys     []ed25519.PublicKey
	// RequireSig verlangt eine gültige Signatur (sonst wird unsigniert installiert und markiert).
	RequireSig bool
	// Apply schreibt die Miner-Konfiguration neu und startet den Miner neu.
	Apply func() error
	// Healthy liefert nil, wenn der Miner nach dem Start antwortet.
	Healthy func(ctx context.Context) error
	// HealthyWait ist die Wartezeit auf Healthy nach dem Umschalten (Standard 60 s).
	HealthyWait time.Duration

	mu  sync.Mutex // serialisiert Install und Activate
	smu sync.Mutex // schützt nur st, damit Status() während eines Installs antwortet
	st  Status
}

// ArchName übersetzt GOARCH in den Paketnamen (arm heißt bei Raspberry Pi OS armhf).
func ArchName(goarch string) string {
	if goarch == "arm" {
		return "armhf"
	}
	return goarch
}

// PackageArch bestimmt, welche BFGMiner-Pakete zum laufenden System passen: auf Alpine (musl) die Pakete
// "alpine-<arch>", sonst "linux-<arch>" (Debian/Pi OS, glibc). Pakete der falschen Sorte starten nicht.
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

// alpineArch wählt den Alpine-Paketnamen; cpuinfo ist der Inhalt von /proc/cpuinfo. Achtung: Der Prozessor des Pi 1
// (ARM1176, ARMv6) meldet bei "CPU architecture" den Wert 7. Verlässlich ist nur "model name" ("ARMv6-compatible ... (v6l)").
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
		return "alpine-armv6" // unbekannt: das ältere Paket läuft auch auf neueren Geräten
	}
	return "alpine-" + goarch
}

// pkgSuffix ist das Ende des Paketnamens für diese Architektur.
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

// Busy sagt, ob gerade ein Install oder Activate läuft.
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

func (m *Manager) client() *http.Client {
	if m.Client != nil {
		return m.Client
	}
	return &http.Client{Timeout: 5 * time.Minute}
}

func defaultAllow(u *url.URL) bool {
	if u.Scheme != "https" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "github.com" || h == "api.github.com" || strings.HasSuffix(h, ".githubusercontent.com")
}

func (m *Manager) allow(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	ok := defaultAllow
	if m.AllowURL != nil {
		ok = m.AllowURL
	}
	if !ok(u) {
		return nil, fmt.Errorf("Adresse nicht erlaubt: %s", u.Host)
	}
	return u, nil
}

func (m *Manager) get(ctx context.Context, raw string, limit int64) (io.ReadCloser, error) {
	if _, err := m.allow(raw); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/octet-stream, application/vnd.github+json")
	c := *m.client()
	// Weiterleitungen (GitHub leitet Downloads auf githubusercontent.com um) gegen dieselbe Liste prüfen.
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return errors.New("zu viele Weiterleitungen")
		}
		if _, err := m.allow(r.URL.String()); err != nil {
			return err
		}
		return nil
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %d von %s", resp.StatusCode, req.URL.Host)
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(resp.Body, limit+1), resp.Body}, nil
}

func (m *Manager) readAll(ctx context.Context, raw string, limit int64) ([]byte, error) {
	rc, err := m.get(ctx, raw, limit)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("Antwort zu groß")
	}
	return b, nil
}

// Releases fragt die Releases des Forks ab (neueste zuerst, höchstens 15).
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

// Installed liefert die installierten Versionen (sortiert) und die aktive.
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

// Install lädt, prüft und installiert die Version tag und schaltet darauf um.
func (m *Manager) Install(ctx context.Context, tag string) (err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !tagRe.MatchString(tag) {
		return errors.New("ungültiger Versionsname")
	}
	defer func() {
		if err != nil {
			m.set("error", tag, err.Error(), false)
		}
	}()
	m.set("loading", tag, "Release wird abgefragt", false)
	rels, err := m.Releases(ctx)
	if err != nil {
		return fmt.Errorf("Releases abfragen: %w", err)
	}
	var rel *Release
	for i := range rels {
		if rels[i].Tag == tag {
			rel = &rels[i]
		}
	}
	if rel == nil {
		return fmt.Errorf("Version %s nicht gefunden (für %s)", tag, m.Arch)
	}
	pkg := m.pkgAsset(*rel)
	sumsA, sigA := findAsset(*rel, "SHA256SUMS"), findAsset(*rel, "SHA256SUMS.sig")
	if sumsA == nil {
		return errors.New("Release enthält keine SHA256SUMS")
	}
	m.set("loading", tag, "Prüfsummen laden", false)
	sums, err := m.readAll(ctx, sumsA.URL, maxSums)
	if err != nil {
		return fmt.Errorf("SHA256SUMS laden: %w", err)
	}
	unsigned := true
	if sigA != nil && len(m.Keys) > 0 {
		sig, err := m.readAll(ctx, sigA.URL, 4096)
		if err != nil {
			return fmt.Errorf("Signatur laden: %w", err)
		}
		if err := verify.VerifySums(sums, sig, m.Keys); err != nil {
			return fmt.Errorf("Signatur ungültig: %w", err)
		}
		unsigned = false
	} else if m.RequireSig {
		return errors.New("Release ist nicht signiert, Signatur ist aber vorgeschrieben")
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
		return errors.New("Paket zu groß")
	}
	m.set("verifying", tag, "Prüfsumme prüfen", unsigned)
	if err := verify.CheckSum(sums, pkg.Name, hex.EncodeToString(h.Sum(nil))); err != nil {
		return err
	}

	m.set("installing", tag, "Entpacken", unsigned)
	final := filepath.Join(m.Dir, tag)
	stage := final + ".part"
	_ = os.RemoveAll(stage)
	if _, err := tmpf.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := extract(tmpf, stage); err != nil {
		_ = os.RemoveAll(stage)
		return fmt.Errorf("Entpacken: %w", err)
	}
	if st, err := os.Stat(filepath.Join(stage, "bin", "bfgminer")); err != nil || st.Mode()&0o111 == 0 {
		_ = os.RemoveAll(stage)
		return errors.New("Paket enthält kein ausführbares bin/bfgminer")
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

// Activate schaltet auf eine bereits installierte Version um.
func (m *Manager) Activate(ctx context.Context, tag string) (err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !tagRe.MatchString(tag) {
		return errors.New("ungültiger Versionsname")
	}
	defer func() {
		if err != nil {
			m.set("error", tag, err.Error(), false)
		}
	}()
	if st, e := os.Stat(filepath.Join(m.Dir, tag, "bin", "bfgminer")); e != nil || st.Mode()&0o111 == 0 {
		return fmt.Errorf("Version %s ist nicht installiert", tag)
	}
	return m.activateLocked(ctx, tag, false)
}

func (m *Manager) activateLocked(ctx context.Context, tag string, unsigned bool) error {
	prev := m.link("current")
	if prev == tag {
		m.set("done", tag, "Version ist bereits aktiv", unsigned)
		return nil
	}
	m.set("restarting", tag, "Miner wird mit der neuen Version gestartet", unsigned)
	if err := m.setLink("current", tag); err != nil {
		return err
	}
	if prev != "" {
		_ = m.setLink("previous", prev)
	}
	fail := func(reason error) error {
		// zurück auf die vorherige Version
		if prev != "" {
			_ = m.setLink("current", prev)
		} else {
			_ = os.Remove(filepath.Join(m.Dir, "current"))
		}
		if m.Apply != nil {
			_ = m.Apply()
		}
		return fmt.Errorf("%w (zurückgeschaltet auf %q)", reason, prev)
	}
	if m.Apply != nil {
		if err := m.Apply(); err != nil {
			return fail(fmt.Errorf("Neustart: %w", err))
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
			return fail(fmt.Errorf("Miner antwortet nicht: %w", last))
		}
	}
	m.set("done", tag, "Version aktiv", unsigned)
	return nil
}

// prune löscht die ältesten Versionen, behält aktive, vorherige und insgesamt höchstens keepOld.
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

// extract entpackt das Paket (Pfade opt/bfgminer/...) nach dest und weist unsichere Einträge ab.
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
			return fmt.Errorf("unerlaubter Pfad im Paket: %q", h.Name)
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
				return errors.New("Paket entpackt zu groß")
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
				return fmt.Errorf("absoluter Link im Paket: %q", h.Linkname)
			}
			// Links werden erst nach allen Dateien angelegt (siehe unten), damit nie durch einen Link geschrieben wird.
			links = append(links, pendingLink{target: target, to: h.Linkname})
		default:
			// Hardlinks, Geräte und anderes werden übersprungen
		}
	}
}

// pendingLink ist ein Link aus dem Archiv, der erst nach allen Dateien angelegt wird.
type pendingLink struct{ target, to string }

// placeLinks legt die Links an und prüft jeden nach der Auflösung auf dem echten Dateisystem:
// er muss auf eine existierende Stelle innerhalb von dest zeigen. Eine rein textuelle Prüfung genügt nicht,
// weil Ketten wie "sub/a -> .." und "b -> sub/a/.." textuell innen, tatsächlich aber außen enden.
func placeLinks(dest string, links []pendingLink) error {
	root, err := filepath.EvalSymlinks(dest)
	if err != nil {
		return err
	}
	inside := func(p string) bool { return p == root || strings.HasPrefix(p, root+string(filepath.Separator)) }
	for _, l := range links {
		// Der nächste existierende Vorfahre des Link-Orts muss (nach Auflösung früher angelegter Links) innerhalb liegen,
		// bevor irgendetwas angelegt wird.
		anc := filepath.Dir(l.target)
		for {
			if _, err := os.Lstat(anc); err == nil {
				break
			}
			anc = filepath.Dir(anc)
		}
		realAnc, err := filepath.EvalSymlinks(anc)
		if err != nil || !inside(realAnc) {
			return fmt.Errorf("Link %q liegt außerhalb des Pakets", l.to)
		}
		if err := os.MkdirAll(filepath.Dir(l.target), 0o755); err != nil {
			return err
		}
		if err := os.Symlink(l.to, l.target); err != nil {
			return fmt.Errorf("Link %q anlegen: %w", l.to, err)
		}
		// Sofort prüfen: das Ziel muss nach Auflösung innerhalb liegen (dabei sind weitere Links erlaubt, die später folgen,
		// deshalb ein totes Ziel erst am Ende bewerten).
		if real, err := filepath.EvalSymlinks(l.target); err == nil && !inside(real) {
			_ = os.Remove(l.target)
			return fmt.Errorf("Link %q verlässt das Paket", l.to)
		}
	}
	for _, l := range links {
		real, err := filepath.EvalSymlinks(l.target)
		if err != nil {
			return fmt.Errorf("Link %q zeigt ins Leere: %w", l.to, err)
		}
		if !inside(real) {
			return fmt.Errorf("Link %q verlässt das Paket", l.to)
		}
	}
	return nil
}

// ResolveBinary wählt das Programm des Miners: nachgeladene Version, mitgelieferte Version, sonst fallback.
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

// LibEnv liefert LD_LIBRARY_PATH für Pakete, die ihre Bibliotheken unter ../lib mitbringen (libbase58).
func LibEnv(binary string) []string {
	lib := filepath.Join(filepath.Dir(filepath.Dir(binary)), "lib")
	if filepath.IsAbs(binary) {
		if st, err := os.Stat(lib); err == nil && st.IsDir() {
			return []string{"LD_LIBRARY_PATH=" + lib}
		}
	}
	return nil
}
