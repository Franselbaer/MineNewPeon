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
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/slot"
)

func apkovl(t *testing.T, files ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		body := []byte("content of " + f)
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
	priv     ed25519.PrivateKey // key the test server signs with
	noSig    bool               // release without a signature file
	slot     []byte             // boot set offered by the release (nil: none)
	slotSum  string             // reported checksum of the boot set (empty: the right one)
	srv      *httptest.Server
	boot     string
	m        *Manager
	remounts []bool
	restarts int
}

// newFixture starts a release server; pkg is the package content, sum the reported checksum (empty: the right one).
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
			{Tag: tag, Body: "Notes", Assets: append([]Asset{
				{Name: name, URL: f.srv.URL + "/pkg"},
				{Name: "SHA256SUMS-alpine-armv6", URL: f.srv.URL + "/sum"},
				{Name: "SHA256SUMS-alpine-armv6.sig", URL: f.srv.URL + "/sig"},
			}[:map[bool]int{true: 2, false: 3}[f.noSig]], f.slotAssets(tag)...)},
			{Tag: "v9.9.9", Prerelease: true, Assets: []Asset{{Name: "minenewpeon-v9.9.9-alpine-armv6.apkovl.tar.gz", URL: f.srv.URL + "/pkg"}}},
		})
	})
	mux.HandleFunc("/pkg", func(w http.ResponseWriter, r *http.Request) { w.Write(pkg) })
	sums := func() []byte {
		out := sum + "  " + name + "\n"
		if f.slot != nil {
			ss := f.slotSum
			if ss == "" {
				h := sha256.Sum256(f.slot)
				ss = hex.EncodeToString(h[:])
			}
			out += ss + "  minenewpeon-" + tag + "-alpine-armv6.slot.tar.gz\n"
		}
		return []byte(out)
	}
	mux.HandleFunc("/sum", func(w http.ResponseWriter, r *http.Request) { w.Write(sums()) })
	mux.HandleFunc("/sig", func(w http.ResponseWriter, r *http.Request) { w.Write(f.sig(sums())) })
	mux.HandleFunc("/slot", func(w http.ResponseWriter, r *http.Request) { w.Write(f.slot) })
	if err := os.WriteFile(filepath.Join(f.boot, apkovlName), []byte("old"), 0o644); err != nil {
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

func (f *fixture) slotAssets(tag string) []Asset {
	if f.slot == nil {
		return nil
	}
	return []Asset{{Name: "minenewpeon-" + tag + "-alpine-armv6.slot.tar.gz", URL: f.srv.URL + "/slot", Size: int64(len(f.slot))}}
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
	if err != nil || !info.Supported || !info.Available || info.Latest != "v0.2.0" || info.Notes != "Notes" {
		t.Fatalf("Check: %+v %v", info, err)
	}
	if err := f.m.Install(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	cur := filepath.Join(f.boot, apkovlName)
	if !bytes.Equal([]byte(read(t, cur)), pkg) {
		t.Fatal("new file not taken over")
	}
	if read(t, cur+".bak") != "old" {
		t.Fatal("old file not backed up")
	}
	if _, err := os.Stat(cur + ".new"); err == nil {
		t.Fatal("temporary file left over")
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
		t.Fatalf("no newer version expected: %+v", info)
	}
	if err := f.m.Install(context.Background(), "", false); err == nil || f.restarts != 0 {
		t.Fatal("Install must refuse")
	}
}

func TestRejectsBadSumAndContent(t *testing.T) {
	good := apkovl(t, goodFiles...)
	f := newFixture(t, "v0.2.0", "v0.1.6", good, strings.Repeat("0", 64))
	if err := f.m.Install(context.Background(), "", false); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("a wrong checksum must be rejected: %v", err)
	}
	if read(t, filepath.Join(f.boot, apkovlName)) != "old" || f.restarts != 0 || len(f.remounts) != 0 {
		t.Fatal("the boot partition must not be touched")
	}

	f = newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, "etc/fstab"), "")
	if err := f.m.Install(context.Background(), "", false); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("an incomplete archive must be rejected: %v", err)
	}
	f = newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, append([]string{"../etc/passwd"}, goodFiles...)...), "")
	if err := f.m.Install(context.Background(), "", false); err == nil || !strings.Contains(err.Error(), "invalid path") {
		t.Fatalf("a path upwards must be rejected: %v", err)
	}
	if read(t, filepath.Join(f.boot, apkovlName)) != "old" {
		t.Fatal("the boot partition must not be touched")
	}
	f = newFixture(t, "v0.2.0", "v0.1.6", []byte("no gzip"), "")
	if err := f.m.Install(context.Background(), "", false); err == nil {
		t.Fatal("a non-archive must be rejected")
	}
}

func TestUnsupported(t *testing.T) {
	f := newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, goodFiles...), "")
	os.Remove(filepath.Join(f.boot, apkovlName))
	if info, _ := f.m.Check(context.Background()); info.Supported || info.Reason == "" {
		t.Fatalf("not supported without apkovl: %+v", info)
	}
	f = newFixture(t, "v0.2.0", "dev", apkovl(t, goodFiles...), "")
	if info, _ := f.m.Check(context.Background()); info.Supported {
		t.Fatalf("development build not supported: %+v", info)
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
	if err := f.m.Install(context.Background(), "", false); err == nil || f.restarts != 0 {
		t.Fatal("a mount error must abort the operation")
	}
	if read(t, filepath.Join(f.boot, apkovlName)) != "old" {
		t.Fatal("the file must stay unchanged")
	}
}

func TestRejectsMissingOrWrongSignature(t *testing.T) {
	pkg := apkovl(t, goodFiles...)
	// release without a signature file: reject when a signature is required
	f := newFixture(t, "v0.2.0", "v0.1.6", pkg, "")
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	f.m.Keys = []ed25519.PublicKey{other} // the server signs with another key
	if err := f.m.Install(context.Background(), "", false); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("a wrong signature must be rejected: %v", err)
	}
	if read(t, filepath.Join(f.boot, apkovlName)) != "old" || f.restarts != 0 {
		t.Fatal("the boot partition must not be touched")
	}
}

func TestRejectsUnsignedWhenEnforced(t *testing.T) {
	f := newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, goodFiles...), "")
	f.noSig = true
	if err := f.m.Install(context.Background(), "", false); err == nil || !strings.Contains(err.Error(), "not signed") {
		t.Fatalf("unsigned must be rejected: %v", err)
	}
	// without built-in keys (transition state) the update stays possible
	f.m.Keys, f.m.RequireSig = nil, false
	if err := f.m.Install(context.Background(), "", false); err != nil {
		t.Fatalf("allowed without keys: %v", err)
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
	if read(t, filepath.Join(f2.boot, apkovlName)) != "old" {
		t.Fatal("boot partition must stay untouched")
	}
}

func TestUploadRejectsBadArchive(t *testing.T) {
	f := newFixture(t, "v0.2.0", "dev", nil, "")
	f.m.Keys, f.m.RequireSig = nil, false
	if err := f.m.InstallStaged(stage(t, f, []byte("not a gzip")), "x", nil, nil); err == nil || f.restarts != 0 {
		t.Fatal("invalid archive must be rejected")
	}
	if read(t, filepath.Join(f.boot, apkovlName)) != "old" {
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
	if err := f.m.Install(context.Background(), "v0.2.0", false); err == nil {
		t.Fatal("installed version must be refused")
	}
	if err := f.m.Install(context.Background(), "v0.1.7", false); err == nil || f.restarts != 0 {
		t.Fatalf("version outside the last three must be refused: %v", err)
	}
	// going back to an offered older version works
	if err := f.m.Install(context.Background(), "v0.1.9", false); err != nil || f.restarts != 1 {
		t.Fatalf("going back: %v", err)
	}
	if read(t, filepath.Join(f.boot, apkovlName)+".bak") != "old" {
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

// serveReleases serves the given releases and a package for every tag that has one.
func serveReleases(t *testing.T, f *fixture, rels func(srvURL string) []Release, infos map[string]string) {
	t.Helper()
	pkg := apkovl(t, goodFiles...)
	s := sha256.Sum256(pkg)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	mux.HandleFunc("/repos/x/y/releases", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(rels(srv.URL)) })
	mux.HandleFunc("/pkg/", func(w http.ResponseWriter, r *http.Request) { w.Write(pkg) })
	mux.HandleFunc("/info/", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(infos[strings.TrimPrefix(r.URL.Path, "/info/")]))
	})
	sumFor := func(tag string) []byte {
		return []byte(hex.EncodeToString(s[:]) + "  minenewpeon-" + tag + "-alpine-armv6.apkovl.tar.gz\n")
	}
	mux.HandleFunc("/sum/", func(w http.ResponseWriter, r *http.Request) { w.Write(sumFor(strings.TrimPrefix(r.URL.Path, "/sum/"))) })
	mux.HandleFunc("/sig/", func(w http.ResponseWriter, r *http.Request) {
		w.Write(f.sig(sumFor(strings.TrimPrefix(r.URL.Path, "/sig/"))))
	})
	f.m.APIBase = srv.URL
	f.m.AllowURL = func(u *url.URL) bool { return strings.HasPrefix(u.String(), srv.URL) }
}

func pkgRelease(u, tag string, withInfo bool) Release {
	r := Release{Tag: tag, Body: "notes " + tag, Assets: []Asset{
		{Name: "minenewpeon-" + tag + "-alpine-armv6.apkovl.tar.gz", URL: u + "/pkg/" + tag},
		{Name: "SHA256SUMS-alpine-armv6", URL: u + "/sum/" + tag},
		{Name: "SHA256SUMS-alpine-armv6.sig", URL: u + "/sig/" + tag},
	}}
	if withInfo {
		r.Assets = append(r.Assets, Asset{Name: metaName(tag), URL: u + "/info/" + tag})
	}
	return r
}

func TestMetaParsing(t *testing.T) {
	if _, err := parseMeta([]byte(`{"base":0}`)); err == nil {
		t.Error("base 0 must be refused")
	}
	if _, err := parseMeta([]byte(`{"base":2,"breaking":["` + strings.Repeat("x", 401) + `"]}`)); err == nil {
		t.Error("long note must be refused")
	}
	m, err := parseMeta([]byte(`{"base":2,"breaking":["a"]}`))
	if err != nil || m.Base != 2 || len(m.Breaking) != 1 {
		t.Fatalf("%+v %v", m, err)
	}
}

func TestLocalBase(t *testing.T) {
	f := newFixture(t, "v0.2.0", "v0.1.6", []byte("x"), "")
	if f.m.LocalBase() != 1 {
		t.Fatal("no marker means generation 1")
	}
	os.WriteFile(filepath.Join(f.boot, baseName), []byte("3\n"), 0o644)
	if f.m.LocalBase() != 3 {
		t.Fatal("marker must be read")
	}
	os.WriteFile(filepath.Join(f.boot, baseName), []byte("junk"), 0o644)
	if f.m.LocalBase() != 1 {
		t.Fatal("broken marker means generation 1")
	}
}

// An image-only release (base 2, no package) is shown as "new image", never offered as an update.
func TestNewImageRelease(t *testing.T) {
	f := newFixture(t, "v0.1.12", "v0.1.12", apkovl(t, goodFiles...), "")
	serveReleases(t, f, func(u string) []Release {
		img := Release{Tag: "v0.1.13", Body: "Alpine 3.24", Assets: []Asset{
			{Name: "minenewpeon-v0.1.13-alpine-armv6.img.xz", URL: u + "/img"},
			{Name: metaName("v0.1.13"), URL: u + "/info/v0.1.13"},
		}}
		return []Release{img, pkgRelease(u, "v0.1.12", true)}
	}, map[string]string{"v0.1.13": `{"base":2,"breaking":["New partition layout"]}`, "v0.1.12": `{"base":1}`})
	info, err := f.m.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Available || info.Latest != "v0.1.12" {
		t.Fatalf("the image-only release must not be offered as an update: %+v", info)
	}
	if info.NewImage == nil || info.NewImage.Tag != "v0.1.13" || info.NewImage.Base != 2 || len(info.NewImage.Breaking) != 1 {
		t.Fatalf("new image: %+v", info.NewImage)
	}
	if err := f.m.Install(context.Background(), "v0.1.13", true); err == nil || !strings.Contains(err.Error(), "new image") || f.restarts != 0 {
		t.Fatalf("install of an image-only release must be refused: %v", err)
	}
	// device with generation 2 (new image written): nothing to do, no notice
	os.WriteFile(filepath.Join(f.boot, baseName), []byte("2"), 0o644)
	f.m.Current = "v0.1.13"
	info, _ = f.m.Check(context.Background())
	if info.NewImage != nil {
		t.Fatalf("no notice for the running generation: %+v", info.NewImage)
	}
}

// A package whose info file demands a higher base is refused even if it has all assets.
func TestPackageNeedsHigherBase(t *testing.T) {
	f := newFixture(t, "v0.1.12", "v0.1.12", apkovl(t, goodFiles...), "")
	serveReleases(t, f, func(u string) []Release {
		return []Release{pkgRelease(u, "v0.1.13", true), pkgRelease(u, "v0.1.12", false)}
	}, map[string]string{"v0.1.13": `{"base":2}`})
	info, _ := f.m.Check(context.Background())
	if info.Available || info.NewImage == nil {
		t.Fatalf("%+v", info)
	}
	if err := f.m.Install(context.Background(), "", false); err == nil {
		t.Fatal("no update may be installed")
	}
}

// Breaking changes are installed only after the user acknowledged them.
func TestBreakingNeedsAck(t *testing.T) {
	f := newFixture(t, "v0.1.12", "v0.1.11", apkovl(t, goodFiles...), "")
	serveReleases(t, f, func(u string) []Release {
		return []Release{pkgRelease(u, "v0.1.12", true), pkgRelease(u, "v0.1.11", false)}
	}, map[string]string{"v0.1.12": `{"base":1,"breaking":["The default port changed"]}`})
	info, _ := f.m.Check(context.Background())
	if !info.Available || len(info.Breaking) != 1 {
		t.Fatalf("%+v", info)
	}
	if err := f.m.Install(context.Background(), "", false); err == nil || !strings.Contains(err.Error(), "breaking") || f.restarts != 0 {
		t.Fatalf("without acknowledgement: %v", err)
	}
	if err := f.m.Install(context.Background(), "", true); err != nil || f.restarts != 1 {
		t.Fatalf("with acknowledgement: %v", err)
	}
}

type fakeSlots struct {
	notReady bool
	inTrial  bool // a trial boot is running
	writeErr error
	got      []byte
	base     int
	trial    string
	cleared  bool
	m        *Manager
	status   Status // status seen while the boot set was written
}

func (s *fakeSlots) Ready() (slot.Layout, error) {
	if s.notReady {
		return slot.Layout{}, errors.New("no A/B boot")
	}
	return slot.Layout{Active: 1, Other: 2, Trial: s.inTrial}, nil
}

func (s *fakeSlots) WriteSet(r io.Reader, base int) error {
	b, err := io.ReadAll(r)
	s.got, s.base = b, base
	if s.m != nil {
		s.status = s.m.Status()
	}
	if err != nil {
		return err
	}
	return s.writeErr
}

func (s *fakeSlots) Invalidate() error { s.cleared = true; return nil }

func (s *fakeSlots) Trial(tag string) error { s.trial = tag; return nil }

func (s *fakeSlots) Status() slot.Status { return slot.Status{Enabled: !s.notReady, Active: 1} }

func TestInstallIntoSlot(t *testing.T) {
	f := newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, goodFiles...), "")
	f.slot = []byte("pretend boot set")
	fs := &fakeSlots{}
	fs.m = f.m
	f.m.Slots = fs
	if err := f.m.Install(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	if fs.status.Total != int64(len(f.slot)) || fs.status.Done != int64(len(f.slot)) {
		t.Fatalf("progress %d of %d bytes", fs.status.Done, fs.status.Total)
	}
	if string(fs.got) != "pretend boot set" || fs.trial != "v0.2.0" {
		t.Fatalf("slot write %q, trial %q", fs.got, fs.trial)
	}
	if read(t, filepath.Join(f.boot, apkovlName)) != "old" || f.restarts != 0 || len(f.remounts) != 0 {
		t.Fatal("the running slot was touched or the plain restart was used")
	}
}

func TestSlotChecksumMismatchNoTrial(t *testing.T) {
	f := newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, goodFiles...), "")
	f.slot = []byte("pretend boot set")
	f.slotSum = strings.Repeat("0", 64)
	fs := &fakeSlots{}
	f.m.Slots = fs
	if err := f.m.Install(context.Background(), "", false); err == nil {
		t.Fatal("wrong checksum accepted")
	}
	if fs.trial != "" || !fs.cleared {
		t.Fatalf("wrong checksum: trial %q, slot cleared %v", fs.trial, fs.cleared)
	}
}

func TestSlotWriteErrorNoTrial(t *testing.T) {
	f := newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, goodFiles...), "")
	f.slot = []byte("pretend boot set")
	fs := &fakeSlots{writeErr: errors.New("disk full")}
	f.m.Slots = fs
	if err := f.m.Install(context.Background(), "", false); err == nil || fs.trial != "" || !fs.cleared {
		t.Fatalf("err %v, trial %q, cleared %v", err, fs.trial, fs.cleared)
	}
}

func TestNoSlotFallsBackToOverlay(t *testing.T) {
	for name, fs := range map[string]*fakeSlots{"not ready": {notReady: true}, "no boot set in the release": {}} {
		f := newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, goodFiles...), "")
		if name == "not ready" {
			f.slot = []byte("pretend boot set")
		}
		f.m.Slots = fs
		if err := f.m.Install(context.Background(), "", false); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if fs.trial != "" || f.restarts != 1 || read(t, filepath.Join(f.boot, apkovlName)) == "old" {
			t.Fatalf("%s: overlay not replaced in place (trial %q, restarts %d)", name, fs.trial, f.restarts)
		}
	}
}

func TestInPlaceUpdateOfSlotOverlay(t *testing.T) {
	f := newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, goodFiles...), "")
	if err := os.Rename(filepath.Join(f.boot, apkovlName), filepath.Join(f.boot, slot.OvlName)); err != nil {
		t.Fatal(err)
	}
	if err := f.m.Install(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(f.boot, slot.OvlName)) == "old" {
		t.Fatal("overlay of the slot not replaced")
	}
	if fileExists(filepath.Join(f.boot, apkovlName)) {
		t.Fatal("a second overlay appeared under the scanned name")
	}
}

func TestNoSlotUpdateDuringTrial(t *testing.T) {
	f := newFixture(t, "v0.2.0", "v0.1.6", apkovl(t, goodFiles...), "")
	f.slot = []byte("pretend boot set")
	fs := &fakeSlots{inTrial: true}
	f.m.Slots = fs
	if err := f.m.Install(context.Background(), "", false); err == nil {
		t.Fatal("update accepted during a trial boot")
	}
	if fs.cleared || fs.got != nil || fs.trial != "" {
		t.Fatalf("the way back was touched: cleared %v, written %v, trial %q", fs.cleared, fs.got != nil, fs.trial)
	}
}
