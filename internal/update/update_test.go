package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func apkovl(t *testing.T, files ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		body := []byte("inhalt von " + f)
		if err := tw.WriteHeader(&tar.Header{Name: "./" + f, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write(body)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

var goodFiles = []string{"usr/local/bin/minenewpeon", "etc/init.d/minenewpeon", "etc/fstab"}

type fixture struct {
	priv     ed25519.PrivateKey // Schlüssel, mit dem der Test-Server signiert
	noSig    bool               // Release ohne Signaturdatei
	srv      *httptest.Server
	boot     string
	m        *Manager
	remounts []bool
	restarts int
}

// newFixture startet einen Release-Server; pkg ist der Inhalt des Pakets, sum die gemeldete Prüfsumme (leer: richtige).
func newFixture(t *testing.T, tag, current string, pkg []byte, sum string) *fixture {
	t.Helper()
	f := &fixture{boot: t.TempDir()}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	f.priv = priv
	name := "minenewpeon-" + tag + "-alpine-armv6.apkovl.tar.gz"
	if sum == "" {
		s := sha256.Sum256(pkg)
		sum = hex.EncodeToString(s[:])
	}
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	mux.HandleFunc("/repos/x/y/releases", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode([]Release{
			{Tag: "v0.0.1", Assets: []Asset{}},
			{Tag: tag, Body: "Hinweise", Assets: []Asset{
				{Name: name, URL: f.srv.URL + "/pkg"},
				{Name: "SHA256SUMS-alpine-armv6", URL: f.srv.URL + "/sum"},
				{Name: "SHA256SUMS-alpine-armv6.sig", URL: f.srv.URL + "/sig"},
			}[:map[bool]int{true: 2, false: 3}[f.noSig]]},
			{Tag: "v9.9.9", Prerelease: true, Assets: []Asset{{Name: "minenewpeon-v9.9.9-alpine-armv6.apkovl.tar.gz", URL: f.srv.URL + "/pkg"}}},
		})
	})
	mux.HandleFunc("/pkg", func(w http.ResponseWriter, r *http.Request) { w.Write(pkg) })
	sums := []byte(sum + "  " + name + "\n")
	mux.HandleFunc("/sum", func(w http.ResponseWriter, r *http.Request) { w.Write(sums) })
	mux.HandleFunc("/sig", func(w http.ResponseWriter, r *http.Request) { w.Write(f.sig(sums)) })
	if err := os.WriteFile(filepath.Join(f.boot, apkovlName), []byte("alt"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.m = &Manager{
		APIBase: f.srv.URL, Repo: "x/y", Arch: "armv6", Current: current, BootDir: f.boot, WorkDir: t.TempDir(),
		Keys: []ed25519.PublicKey{pub}, RequireSig: true,
		AllowURL: func(u *url.URL) bool { return strings.HasPrefix(u.String(), f.srv.URL) },
		Remount:  func(rw bool) error { f.remounts = append(f.remounts, rw); return nil },
		Restart:  func() error { f.restarts++; return nil },
	}
	return f
}

func (f *fixture) sig(b []byte) []byte { return ed25519.Sign(f.priv, b) }

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{{"v0.1.6", "v0.1.5", true}, {"v0.2.0", "v0.1.9", true}, {"v1.0.0", "v0.9.9", true}, {"v0.1.5", "v0.1.5", false},
		{"v0.1.4", "v0.1.5", false}, {"v0.1.10", "v0.1.9", true}, {"dev", "v0.1.0", false}, {"v0.1.1", "dev", false}, {"v0.1.1-rc1", "v0.1.0", false}}
	for _, c := range cases {
		if Newer(c.a, c.b) != c.want {
			t.Errorf("Newer(%s,%s) != %v", c.a, c.b, c.want)
		}
	}
}

func TestCheckAndInstall(t *testing.T) {
	pkg := apkovl(t, goodFiles...)
	f := newFixture(t, "v0.2.0", "v0.1.6", pkg, "")
	info, err := f.m.Check(context.Background())
	if err != nil || !info.Supported || !info.Available || info.Latest != "v0.2.0" || info.Notes != "Hinweise" {
		t.Fatalf("Check: %+v %v", info, err)
	}
	if err := f.m.Install(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	cur := filepath.Join(f.boot, apkovlName)
	if !bytes.Equal([]byte(read(t, cur)), pkg) {
		t.Fatal("neue Datei nicht übernommen")
	}
	if read(t, cur+".bak") != "alt" {
		t.Fatal("alte Datei nicht gesichert")
	}
	if _, err := os.Stat(cur + ".new"); err == nil {
		t.Fatal("Hilfsdatei übrig")
	}
	if len(f.remounts) != 2 || !f.remounts[0] || f.remounts[1] || f.restarts != 1 {
		t.Fatalf("remount %v, restarts %d", f.remounts, f.restarts)
	}
	if f.m.Status().State != "restarting" {
		t.Fatalf("Status %+v", f.m.Status())
	}
}

func TestNoUpdateWhenCurrent(t *testing.T) {
	f := newFixture(t, "v0.1.6", "v0.1.6", apkovl(t, goodFiles...), "")
	info, _ := f.m.Check(context.Background())
	if info.Available {
		t.Fatalf("keine neuere Version erwartet: %+v", info)
	}
	if err := f.m.Install(context.Background(), ""); err == nil || f.restarts != 0 {
		t.Fatal("Install muss ablehnen")
	}
}

func TestRejectsBadSumAndContent(t *testing.T) {
	good := apkovl(t, goodFiles...)
	f := newFixture(t, "v0.2.0", "v0.1.6", good, strings.Repeat("0", 64))
	if err := f.m.Install(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "Prüfsumme") {
		t.Fatalf("falsche Prüfsumme muss abgelehnt werden: %v", err)
	}
	if read(t, filepath.Join(f.boot, apkovlName)) != "alt" || f.restarts != 0 || len(f.remounts) != 0 {
		t.Fatal("Boot-Partition darf nicht angefasst werden")
	}

	f = newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, "etc/fstab"), "")
	if err := f.m.Install(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "fehlt") {
		t.Fatalf("unvollständiges Archiv muss abgelehnt werden: %v", err)
	}
	f = newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, append([]string{"../etc/passwd"}, goodFiles...)...), "")
	if err := f.m.Install(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "unzulässig") {
		t.Fatalf("Pfad nach oben muss abgelehnt werden: %v", err)
	}
	if read(t, filepath.Join(f.boot, apkovlName)) != "alt" {
		t.Fatal("Boot-Partition darf nicht angefasst werden")
	}
	f = newFixture(t, "v0.2.0", "v0.1.6", []byte("kein gzip"), "")
	if err := f.m.Install(context.Background(), ""); err == nil {
		t.Fatal("kein Archiv muss abgelehnt werden")
	}
}

func TestUnsupported(t *testing.T) {
	f := newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, goodFiles...), "")
	os.Remove(filepath.Join(f.boot, apkovlName))
	if info, _ := f.m.Check(context.Background()); info.Supported || info.Reason == "" {
		t.Fatalf("ohne apkovl nicht unterstützt: %+v", info)
	}
	f = newFixture(t, "v0.2.0", "dev", apkovl(t, goodFiles...), "")
	if info, _ := f.m.Check(context.Background()); info.Supported {
		t.Fatalf("Entwicklungsstand nicht unterstützt: %+v", info)
	}
}

func TestRemountFailureLeavesFile(t *testing.T) {
	f := newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, goodFiles...), "")
	f.m.Remount = func(rw bool) error {
		if rw {
			return os.ErrPermission
		}
		return nil
	}
	if err := f.m.Install(context.Background(), ""); err == nil || f.restarts != 0 {
		t.Fatal("Fehler beim Einhängen muss den Vorgang abbrechen")
	}
	if read(t, filepath.Join(f.boot, apkovlName)) != "alt" {
		t.Fatal("Datei darf unverändert bleiben")
	}
}

func TestRejectsMissingOrWrongSignature(t *testing.T) {
	pkg := apkovl(t, goodFiles...)
	// Release ohne Signaturdatei: bei vorgeschriebener Signatur ablehnen
	f := newFixture(t, "v0.2.0", "v0.1.6", pkg, "")
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	f.m.Keys = []ed25519.PublicKey{other} // Server signiert mit einem anderen Schlüssel
	if err := f.m.Install(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "Signatur") {
		t.Fatalf("falsche Signatur muss abgelehnt werden: %v", err)
	}
	if read(t, filepath.Join(f.boot, apkovlName)) != "alt" || f.restarts != 0 {
		t.Fatal("Boot-Partition darf nicht angefasst werden")
	}
}

func TestRejectsUnsignedWhenEnforced(t *testing.T) {
	f := newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, goodFiles...), "")
	f.noSig = true
	if err := f.m.Install(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "nicht signiert") {
		t.Fatalf("unsigniert muss abgelehnt werden: %v", err)
	}
	// ohne eingebaute Schlüssel (Übergangszustand) bleibt das Update möglich
	f.m.Keys, f.m.RequireSig = nil, false
	if err := f.m.Install(context.Background(), ""); err != nil {
		t.Fatalf("ohne Schlüssel erlaubt: %v", err)
	}
}

func stage(t *testing.T, f *fixture, data []byte) string {
	t.Helper()
	p, err := f.m.StageUpload(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUploadUnsignedWithoutKeys(t *testing.T) {
	pkg := apkovl(t, goodFiles...)
	f := newFixture(t, "v0.2.0", "dev", nil, "")
	f.m.Keys, f.m.RequireSig = nil, false
	if err := f.m.InstallStaged(stage(t, f, pkg), "x.apkovl.tar.gz", nil, nil); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(f.boot, apkovlName)) != string(pkg) || f.restarts != 1 {
		t.Fatal("uploaded file was not installed")
	}
}

func TestUploadRequiresSignatureWhenEnforced(t *testing.T) {
	pkg := apkovl(t, goodFiles...)
	f := newFixture(t, "v0.2.0", "v0.1.6", nil, "")
	name := "minenewpeon-v0.2.0-alpine-armv6.apkovl.tar.gz"
	p := stage(t, f, pkg)
	if err := f.m.InstallStaged(p, name, nil, nil); err == nil || f.restarts != 0 {
		t.Fatal("upload without signature must be rejected")
	}
	s := sha256.Sum256(pkg)
	sums := []byte(hex.EncodeToString(s[:]) + "  " + name + "\n")
	if err := f.m.InstallStaged(stage(t, f, pkg), name, sums, f.sig(sums)); err != nil {
		t.Fatalf("valid signed upload: %v", err)
	}
	if f.restarts != 1 {
		t.Fatal("restart expected")
	}
	// a signed list for a different file must not accept this one
	f2 := newFixture(t, "v0.2.0", "v0.1.6", nil, "")
	other := sha256.Sum256([]byte("other"))
	bad := []byte(hex.EncodeToString(other[:]) + "  " + name + "\n")
	if err := f2.m.InstallStaged(stage(t, f2, pkg), name, bad, f2.sig(bad)); err == nil || f2.restarts != 0 {
		t.Fatal("checksum mismatch must be rejected")
	}
	if read(t, filepath.Join(f2.boot, apkovlName)) != "alt" {
		t.Fatal("boot partition must stay untouched")
	}
}

func TestUploadRejectsBadArchive(t *testing.T) {
	f := newFixture(t, "v0.2.0", "dev", nil, "")
	f.m.Keys, f.m.RequireSig = nil, false
	if err := f.m.InstallStaged(stage(t, f, []byte("not a gzip")), "x", nil, nil); err == nil || f.restarts != 0 {
		t.Fatal("invalid archive must be rejected")
	}
	if read(t, filepath.Join(f.boot, apkovlName)) != "alt" {
		t.Fatal("boot partition must stay untouched")
	}
}

func TestUploadRejectsOtherArchAndDowngrade(t *testing.T) {
	pkg := apkovl(t, goodFiles...)
	s := sha256.Sum256(pkg)
	try := func(name, current string) (*fixture, error) {
		f := newFixture(t, "v0.2.0", current, nil, "")
		sums := []byte(hex.EncodeToString(s[:]) + "  " + name + "\n")
		return f, f.m.InstallStaged(stage(t, f, pkg), name, sums, f.sig(sums))
	}
	// validly signed, but built for another architecture
	if f, err := try("minenewpeon-v0.2.0-alpine-armv7.apkovl.tar.gz", "v0.1.6"); err == nil || f.restarts != 0 {
		t.Fatal("package for another architecture must be rejected")
	}
	// validly signed, but older than the installed version
	if f, err := try("minenewpeon-v0.1.0-alpine-armv6.apkovl.tar.gz", "v0.1.6"); err == nil || f.restarts != 0 {
		t.Fatal("downgrade must be rejected")
	}
	// same version (reinstall) and a newer one are fine
	if f, err := try("minenewpeon-v0.1.6-alpine-armv6.apkovl.tar.gz", "v0.1.6"); err != nil || f.restarts != 1 {
		t.Fatalf("reinstall of the same version: %v", err)
	}
	if f, err := try("minenewpeon-v0.3.0-alpine-armv6.apkovl.tar.gz", "v0.1.6"); err != nil || f.restarts != 1 {
		t.Fatalf("newer version: %v", err)
	}
}

func TestVersionsAndGoingBack(t *testing.T) {
	pkg := apkovl(t, goodFiles...)
	f := newFixture(t, "v0.2.0", "v0.2.0", pkg, "")
	// the fixture offers v0.2.0 only; serve a longer history instead
	names := []string{"v0.1.7", "v0.1.8", "v0.1.9", "v0.2.0"}
	s := sha256.Sum256(pkg)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	var rels []Release
	for _, tag := range names {
		n := "minenewpeon-" + tag + "-alpine-armv6.apkovl.tar.gz"
		rels = append(rels, Release{Tag: tag, Body: "notes " + tag, Assets: []Asset{
			{Name: n, URL: srv.URL + "/pkg/" + tag},
			{Name: "SHA256SUMS-alpine-armv6", URL: srv.URL + "/sum/" + tag},
			{Name: "SHA256SUMS-alpine-armv6.sig", URL: srv.URL + "/sig/" + tag},
		}})
	}
	mux.HandleFunc("/repos/x/y/releases", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(rels) })
	mux.HandleFunc("/pkg/", func(w http.ResponseWriter, r *http.Request) { w.Write(pkg) })
	sumFor := func(tag string) []byte {
		return []byte(hex.EncodeToString(s[:]) + "  minenewpeon-" + tag + "-alpine-armv6.apkovl.tar.gz\n")
	}
	mux.HandleFunc("/sum/", func(w http.ResponseWriter, r *http.Request) { w.Write(sumFor(strings.TrimPrefix(r.URL.Path, "/sum/"))) })
	mux.HandleFunc("/sig/", func(w http.ResponseWriter, r *http.Request) {
		w.Write(f.sig(sumFor(strings.TrimPrefix(r.URL.Path, "/sig/"))))
	})
	f.m.APIBase = srv.URL
	f.m.AllowURL = func(u *url.URL) bool { return strings.HasPrefix(u.String(), srv.URL) }

	info, err := f.m.Check(context.Background())
	if err != nil || len(info.Versions) != 3 || info.Versions[0].Tag != "v0.2.0" || !info.Versions[0].Current || info.Versions[2].Tag != "v0.1.8" {
		t.Fatalf("versions: %+v %v", info.Versions, err)
	}
	if info.Available {
		t.Fatal("nothing newer than v0.2.0")
	}
	// the newest cannot be installed again, a version outside the last three is refused
	if err := f.m.Install(context.Background(), "v0.2.0"); err == nil {
		t.Fatal("installed version must be refused")
	}
	if err := f.m.Install(context.Background(), "v0.1.7"); err == nil || f.restarts != 0 {
		t.Fatalf("version outside the last three must be refused: %v", err)
	}
	// going back to an offered older version works
	if err := f.m.Install(context.Background(), "v0.1.9"); err != nil || f.restarts != 1 {
		t.Fatalf("going back: %v", err)
	}
	if read(t, filepath.Join(f.boot, apkovlName)+".bak") != "alt" {
		t.Fatal("old file must be kept as .bak")
	}
}

// With a cache time the list of releases is asked for only once: the second check works even though the server is gone.
func TestCheckUsesCache(t *testing.T) {
	f := newFixture(t, "v0.2.0", "v0.1.6", []byte("x"), "")
	f.m.CacheTTL = time.Hour
	if _, err := f.m.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.srv.Close()
	info, err := f.m.Check(context.Background())
	if err != nil || info.Latest != "v0.2.0" {
		t.Fatalf("second check must come from the cache: %+v %v", info, err)
	}
	f.m.CacheTTL = 0
	if _, err := f.m.Check(context.Background()); err == nil {
		t.Fatal("without a cache the closed server must fail")
	}
}
