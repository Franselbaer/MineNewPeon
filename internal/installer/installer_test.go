package installer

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
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/fetch"
)

type entry struct {
	name string
	body string
	mode int64
	typ  byte
	link string
}

func tarball(t *testing.T, es []entry) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range es {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Mode: e.mode, Typeflag: typ, Linkname: e.link}
		if typ == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			tw.Write([]byte(e.body))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func goodPkg(t *testing.T) []byte {
	return tarball(t, []entry{
		{name: "opt/bfgminer/", typ: tar.TypeDir, mode: 0o755},
		{name: "opt/bfgminer/bin/bfgminer", body: "#!/bin/sh\n", mode: 0o755},
		{name: "opt/bfgminer/lib/libx.so.0", body: "x", mode: 0o644},
		{name: "opt/bfgminer/lib/libx.so", typ: tar.TypeSymlink, link: "libx.so.0"},
	})
}

type fixture struct {
	srv  *httptest.Server
	m    *Manager
	pkg  []byte
	sums string
	sig  []byte
	pub  ed25519.PublicKey
}

// newFixture baut einen Release-Server mit einem Paket je Tag.
func newFixture(t *testing.T, pkgs map[string][]byte, sign bool, badSum bool) *fixture {
	f := &fixture{}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	f.pub = pub
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	var rels []Release
	for tag, pkg := range pkgs {
		name := "bfgminer-" + tag + "-linux-amd64.tar.gz"
		sum := sha256.Sum256(pkg)
		hexs := hex.EncodeToString(sum[:])
		if badSum {
			hexs = strings.Repeat("0", 64)
		}
		sums := hexs + "  " + name + "\n"
		base := f.srv.URL + "/dl/" + tag
		mux.HandleFunc("/dl/"+tag+"/"+name, func(w http.ResponseWriter, r *http.Request) { w.Write(pkg) })
		mux.HandleFunc("/dl/"+tag+"/SHA256SUMS", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(sums)) })
		assets := []Asset{{Name: name, URL: base + "/" + name}, {Name: "SHA256SUMS", URL: base + "/SHA256SUMS"}}
		if sign {
			sig := ed25519.Sign(priv, []byte(sums))
			mux.HandleFunc("/dl/"+tag+"/SHA256SUMS.sig", func(w http.ResponseWriter, r *http.Request) { w.Write(sig) })
			assets = append(assets, Asset{Name: "SHA256SUMS.sig", URL: base + "/SHA256SUMS.sig"})
		}
		rels = append(rels, Release{Tag: tag, Name: tag, Published: "2026-12-12T00:00:00Z", Assets: assets})
	}
	mux.HandleFunc("/repos/o/r/releases", func(w http.ResponseWriter, r *http.Request) { json.NewEncoder(w).Encode(rels) })
	f.m = &Manager{
		APIBase: f.srv.URL, Repo: "o/r", Dir: filepath.Join(t.TempDir(), "bfgminer"), Arch: "amd64",
		AllowURL:    func(u *url.URL) bool { return u.Host == strings.TrimPrefix(f.srv.URL, "http://") },
		HealthyWait: time.Second,
	}
	return f
}

func TestInstallAndSwitch(t *testing.T) {
	f := newFixture(t, map[string][]byte{"v5.5.1": goodPkg(t), "v5.6.0": goodPkg(t)}, false, false)
	applied := 0
	f.m.Apply = func() error { applied++; return nil }
	ctx := context.Background()
	if err := f.m.Install(ctx, "v5.5.1"); err != nil {
		t.Fatal(err)
	}
	tags, cur := f.m.Installed()
	if cur != "v5.5.1" || len(tags) != 1 {
		t.Fatalf("tags=%v cur=%q", tags, cur)
	}
	if _, err := os.Stat(filepath.Join(f.m.Dir, "current", "bin", "bfgminer")); err != nil {
		t.Fatal(err)
	}
	if l, _ := os.Readlink(filepath.Join(f.m.Dir, "v5.5.1", "lib", "libx.so")); l != "libx.so.0" {
		t.Fatalf("Symlink fehlt: %q", l)
	}
	if err := f.m.Install(ctx, "v5.6.0"); err != nil {
		t.Fatal(err)
	}
	if _, cur = f.m.Installed(); cur != "v5.6.0" || f.m.link("previous") != "v5.5.1" {
		t.Fatalf("cur=%q prev=%q", cur, f.m.link("previous"))
	}
	if err := f.m.Activate(ctx, "v5.5.1"); err != nil {
		t.Fatal(err)
	}
	if _, cur = f.m.Installed(); cur != "v5.5.1" || applied < 3 {
		t.Fatalf("cur=%q applied=%d", cur, applied)
	}
	if st := f.m.Status(); st.State != "done" {
		t.Fatalf("Status %v", st)
	}
}

func TestChecksumMismatchRejected(t *testing.T) {
	f := newFixture(t, map[string][]byte{"v1": goodPkg(t)}, false, true)
	if err := f.m.Install(context.Background(), "v1"); err == nil {
		t.Fatal("falsche Prüfsumme muss abgelehnt werden")
	}
	if tags, cur := f.m.Installed(); len(tags) != 0 || cur != "" {
		t.Fatalf("nichts darf installiert sein: %v %q", tags, cur)
	}
	if f.m.Status().State != "error" {
		t.Fatal("Status muss error sein")
	}
}

func TestUnsafeArchivesRejected(t *testing.T) {
	cases := map[string][]entry{
		"Pfad nach oben":  {{name: "opt/bfgminer/../../evil", body: "x", mode: 0o644}},
		"fremder Pfad":    {{name: "etc/passwd", body: "x", mode: 0o644}},
		"absoluter Link":  {{name: "opt/bfgminer/bin/x", typ: tar.TypeSymlink, link: "/etc/passwd"}},
		"Link nach außen": {{name: "opt/bfgminer/bin/x", typ: tar.TypeSymlink, link: "../../../etc/passwd"}},
		"Linkkette nach außen": {
			{name: "opt/bfgminer/bin/bfgminer", body: "x", mode: 0o755},
			{name: "opt/bfgminer/sub/a", typ: tar.TypeSymlink, link: ".."},
			{name: "opt/bfgminer/b", typ: tar.TypeSymlink, link: "sub/a/.."},
		},
		"Link durch früheren Außenlink": {
			{name: "opt/bfgminer/bin/bfgminer", body: "x", mode: 0o755},
			{name: "opt/bfgminer/a", typ: tar.TypeSymlink, link: ".."},
			{name: "opt/bfgminer/a/x", typ: tar.TypeSymlink, link: "foo"},
		},
		"Link ins Leere": {
			{name: "opt/bfgminer/bin/bfgminer", body: "x", mode: 0o755},
			{name: "opt/bfgminer/lib/x", typ: tar.TypeSymlink, link: "gibtsnicht"},
		},
		"ohne bfgminer":    {{name: "opt/bfgminer/bin/other", body: "x", mode: 0o755}},
		"nicht ausführbar": {{name: "opt/bfgminer/bin/bfgminer", body: "x", mode: 0o644}},
	}
	for name, es := range cases {
		f := newFixture(t, map[string][]byte{"v1": tarball(t, es)}, false, false)
		if err := f.m.Install(context.Background(), "v1"); err == nil {
			t.Errorf("%s: Fehler erwartet", name)
		}
		if tags, _ := f.m.Installed(); len(tags) != 0 {
			t.Errorf("%s: nichts darf installiert bleiben, ist %v", name, tags)
		}
	}
}

func TestSignature(t *testing.T) {
	f := newFixture(t, map[string][]byte{"v1": goodPkg(t)}, true, false)
	f.m.Keys, f.m.RequireSig = []ed25519.PublicKey{f.pub}, true
	if err := f.m.Install(context.Background(), "v1"); err != nil {
		t.Fatal(err)
	}
	if f.m.Status().Unsigned {
		t.Fatal("signiertes Paket darf nicht als unsigniert gelten")
	}
	// anderer Schlüssel: Signatur passt nicht
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	g := newFixture(t, map[string][]byte{"v1": goodPkg(t)}, true, false)
	g.m.Keys, g.m.RequireSig = []ed25519.PublicKey{other}, true
	if g.m.Install(context.Background(), "v1") == nil {
		t.Fatal("falscher Schlüssel muss abgelehnt werden")
	}
	// unsigniertes Release bei vorgeschriebener Signatur
	h := newFixture(t, map[string][]byte{"v1": goodPkg(t)}, false, false)
	h.m.Keys, h.m.RequireSig = []ed25519.PublicKey{h.pub}, true
	if h.m.Install(context.Background(), "v1") == nil {
		t.Fatal("unsigniert muss bei RequireSig scheitern")
	}
	// ohne Pflicht: installiert und als unsigniert markiert
	u := newFixture(t, map[string][]byte{"v1": goodPkg(t)}, false, false)
	if err := u.m.Install(context.Background(), "v1"); err != nil || !u.m.Status().Unsigned {
		t.Fatalf("err=%v unsigned=%v", err, u.m.Status().Unsigned)
	}
}

func TestRollbackWhenUnhealthy(t *testing.T) {
	f := newFixture(t, map[string][]byte{"v1": goodPkg(t), "v2": goodPkg(t)}, false, false)
	f.m.Apply = func() error { return nil }
	f.m.Healthy = func(ctx context.Context) error { return nil }
	if err := f.m.Install(context.Background(), "v1"); err != nil {
		t.Fatal(err)
	}
	f.m.Healthy = func(ctx context.Context) error {
		if f.m.link("current") == "v2" {
			return errors.New("antwortet nicht")
		}
		return nil
	}
	f.m.HealthyWait = 3 * time.Second
	err := f.m.Install(context.Background(), "v2")
	if err == nil {
		t.Fatal("Fehlstart muss gemeldet werden")
	}
	if _, cur := f.m.Installed(); cur != "v1" {
		t.Fatalf("es muss auf v1 zurückgeschaltet sein, ist %q", cur)
	}
}

func TestValidationAndHelpers(t *testing.T) {
	m := &Manager{}
	for _, bad := range []string{"", "../x", "a/b", "-x", strings.Repeat("a", 41), "a b"} {
		if m.Install(context.Background(), bad) == nil || m.Activate(context.Background(), bad) == nil {
			t.Errorf("Tag %q muss abgelehnt werden", bad)
		}
	}
	if ArchName("arm") != "armhf" || ArchName("arm64") != "arm64" || ArchName("amd64") != "amd64" {
		t.Fatal("Architekturnamen")
	}
	if fetch.DefaultAllow(mustURL("http://github.com/x")) || fetch.DefaultAllow(mustURL("https://evil.example/x")) || !fetch.DefaultAllow(mustURL("https://objects.githubusercontent.com/x")) {
		t.Fatal("URL-Liste")
	}
	d := t.TempDir()
	if ResolveBinary(d, "", "bfgminer") != "bfgminer" {
		t.Fatal("Rückfall auf PATH")
	}
	bin := filepath.Join(d, "v1", "bin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "bfgminer"), []byte("x"), 0o755)
	os.Symlink("v1", filepath.Join(d, "current"))
	if got := ResolveBinary(d, "", "bfgminer"); got != filepath.Join(d, "current", "bin", "bfgminer") {
		t.Fatalf("%s", got)
	}
	os.MkdirAll(filepath.Join(d, "v1", "lib"), 0o755)
	if env := LibEnv(filepath.Join(d, "v1", "bin", "bfgminer")); len(env) != 1 || !strings.HasSuffix(env[0], "v1/lib") {
		t.Fatalf("%v", env)
	}
	if LibEnv("bfgminer") != nil {
		t.Fatal("relativer Name hat kein lib")
	}
}

func mustURL(s string) *url.URL { u, _ := url.Parse(s); return u }

var _ = fmt.Sprintf

func TestAlpineArch(t *testing.T) {
	// echte Ausgabe eines Pi 1 (BCM2835): "CPU architecture: 7" trotz ARMv6
	pi1 := "processor\t: 0\nmodel name\t: ARMv6-compatible processor rev 7 (v6l)\nBogoMIPS\t: 697.95\nCPU implementer\t: 0x41\nCPU architecture: 7\nHardware\t: BCM2835\n"
	if got := alpineArch("arm", pi1); got != "alpine-armv6" {
		t.Errorf("Pi 1: %s", got)
	}
	pi2 := "processor\t: 0\nmodel name\t: ARMv7 Processor rev 5 (v7l)\nCPU architecture: 7\nHardware\t: BCM2835\n"
	if got := alpineArch("arm", pi2); got != "alpine-armv7" {
		t.Errorf("Pi 2: %s", got)
	}
	if got := alpineArch("arm64", ""); got != "alpine-aarch64" {
		t.Errorf("arm64: %s", got)
	}
	if got := alpineArch("arm", ""); got != "alpine-armv6" {
		t.Errorf("unbekannt: %s", got)
	}
	m := &Manager{Arch: "alpine-armv6"}
	r := Release{Tag: "v5.5.4", Assets: []Asset{{Name: "bfgminer-v5.5.4-linux-armhf.tar.gz"}, {Name: "bfgminer-v5.5.4-alpine-armv6.tar.gz"}}}
	if a := m.pkgAsset(r); a == nil || a.Name != "bfgminer-v5.5.4-alpine-armv6.tar.gz" {
		t.Errorf("falsches Paket: %v", a)
	}
	m = &Manager{Arch: "armhf"}
	if a := m.pkgAsset(r); a == nil || a.Name != "bfgminer-v5.5.4-linux-armhf.tar.gz" {
		t.Errorf("falsches Paket: %v", a)
	}
}
