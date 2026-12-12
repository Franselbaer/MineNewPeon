package tlsca

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type sanSource struct {
	dns   []string
	ips   []net.IP
	calls int
}

func (s *sanSource) get() ([]string, []net.IP) {
	s.calls++
	return s.dns, s.ips
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newTest(t *testing.T) (*Manager, *sanSource, *clock) {
	t.Helper()
	src := &sanSource{dns: []string{"Pi.local", "minenewpeon.local"}, ips: []net.IP{net.ParseIP("192.168.1.5")}}
	clk := &clock{t: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)}
	m := New(filepath.Join(t.TempDir(), "tls"))
	m.SANs = src.get
	m.Now = clk.now
	if err := m.Init(); err != nil {
		t.Fatal(err)
	}
	return m, src, clk
}

func current(t *testing.T, m *Manager, name string) *x509.Certificate {
	t.Helper()
	c, err := m.GetCertificate(&tls.ClientHelloInfo{ServerName: name})
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

func TestIssueAndVerify(t *testing.T) {
	m, _, clk := newTest(t)
	leaf := current(t, m, "pi.local")
	if !slices.Equal(leaf.DNSNames, []string{"pi.local", "minenewpeon.local"}) {
		t.Fatalf("DNSNames: %v", leaf.DNSNames)
	}
	if len(leaf.IPAddresses) != 1 || !leaf.IPAddresses[0].Equal(net.ParseIP("192.168.1.5")) {
		t.Fatalf("IPAddresses: %v", leaf.IPAddresses)
	}
	if d := leaf.NotAfter.Sub(clk.t); d < 364*24*time.Hour || d > 366*24*time.Hour {
		t.Fatalf("Laufzeit: %v", d)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	for _, host := range []string{"pi.local", "minenewpeon.local", "192.168.1.5"} {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: host, CurrentTime: clk.t}); err != nil {
			t.Fatalf("Verify %s: %v", host, err)
		}
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "fremd.local", CurrentTime: clk.t}); err == nil {
		t.Fatal("fremder Name darf nicht passen")
	}
}

func TestRenewOnSANChange(t *testing.T) {
	m, src, _ := newTest(t)
	first := current(t, m, "pi.local")
	keyBefore, _ := os.ReadFile(filepath.Join(m.Dir, "server.key"))
	if renewed, err := m.Refresh(); err != nil || renewed {
		t.Fatalf("unverändert: renewed=%v err=%v", renewed, err)
	}
	src.ips = []net.IP{net.ParseIP("192.168.1.99")}
	renewed, err := m.Refresh()
	if err != nil || !renewed {
		t.Fatalf("geänderte IP: renewed=%v err=%v", renewed, err)
	}
	second := current(t, m, "pi.local")
	if second.SerialNumber.Cmp(first.SerialNumber) == 0 || !second.IPAddresses[0].Equal(net.ParseIP("192.168.1.99")) {
		t.Fatal("Zertifikat nicht ausgetauscht")
	}
	keyAfter, _ := os.ReadFile(filepath.Join(m.Dir, "server.key"))
	if string(keyBefore) != string(keyAfter) {
		t.Fatal("Schlüssel muss bei Neuausstellung bleiben")
	}
	if renewed, _ := m.Refresh(); renewed {
		t.Fatal("zweite Prüfung darf nicht erneuern")
	}
}

func TestRenewOnExpiry(t *testing.T) {
	m, _, clk := newTest(t)
	first := current(t, m, "pi.local")
	clk.t = clk.t.Add(334 * 24 * time.Hour)
	if renewed, _ := m.Refresh(); renewed {
		t.Fatal("bei 31 Tagen Restlaufzeit keine Erneuerung")
	}
	clk.t = clk.t.Add(2 * 24 * time.Hour)
	renewed, err := m.Refresh()
	if err != nil || !renewed {
		t.Fatalf("bei 29 Tagen Restlaufzeit Erneuerung erwartet: renewed=%v err=%v", renewed, err)
	}
	second := current(t, m, "pi.local")
	if !second.NotAfter.After(first.NotAfter) {
		t.Fatal("neues Zertifikat läuft nicht länger")
	}
}

func TestSNIRateLimit(t *testing.T) {
	m, src, clk := newTest(t)
	hello := &tls.ClientHelloInfo{ServerName: "neu.local"}
	base := src.calls
	_, _ = m.GetCertificate(hello)
	if src.calls != base+1 {
		t.Fatalf("erster Aufruf soll prüfen: %d", src.calls-base)
	}
	_, _ = m.GetCertificate(hello)
	clk.t = clk.t.Add(4 * time.Minute)
	_, _ = m.GetCertificate(hello)
	if src.calls != base+1 {
		t.Fatalf("innerhalb von 5 Minuten keine Prüfung: %d", src.calls-base)
	}
	src.dns = append(src.dns, "neu.local")
	clk.t = clk.t.Add(time.Minute)
	c, err := m.GetCertificate(hello)
	if err != nil {
		t.Fatal(err)
	}
	if src.calls != base+2 {
		t.Fatalf("nach 5 Minuten Prüfung erwartet: %d", src.calls-base)
	}
	if c.Leaf == nil || !slices.Contains(c.Leaf.DNSNames, "neu.local") {
		t.Fatal("neuer Name fehlt im Zertifikat")
	}
	// Bekannter Name löst keine Prüfung aus.
	clk.t = clk.t.Add(time.Hour)
	_, _ = m.GetCertificate(&tls.ClientHelloInfo{ServerName: "PI.local"})
	if src.calls != base+2 {
		t.Fatal("bekannter Name darf nicht prüfen")
	}
}

func TestKeyPermissions(t *testing.T) {
	m, _, _ := newTest(t)
	for _, f := range []string{"server.key"} {
		st, err := os.Stat(filepath.Join(m.Dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("%s hat Rechte %o", f, st.Mode().Perm())
		}
	}
}

func TestReuseOnRestart(t *testing.T) {
	m, src, clk := newTest(t)
	first := current(t, m, "pi.local")
	m2 := New(m.Dir)
	m2.SANs = src.get
	m2.Now = clk.now
	if err := m2.Init(); err != nil {
		t.Fatal(err)
	}
	second := current(t, m2, "pi.local")
	if first.SerialNumber.Cmp(second.SerialNumber) != 0 {
		t.Fatal("Zertifikat wurde ohne Anlass neu ausgestellt")
	}
}

func TestRunDaily(t *testing.T) {
	m, src, _ := newTest(t)
	tick := make(chan time.Time)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx, tick); close(done) }()
	src.dns = append(src.dns, "tag.local")
	tick <- time.Time{}
	tick <- time.Time{} // kommt erst an, wenn die erste Prüfung fertig ist
	if !slices.Contains(current(t, m, "").DNSNames, "tag.local") {
		t.Fatal("Tagesprüfung hat nicht erneuert")
	}
	cancel()
	<-done
}

func TestNames(t *testing.T) {
	dir := t.TempDir()
	sd := filepath.Join(dir, "sd")
	nm := filepath.Join(dir, "nm")
	if err := os.WriteFile(sd, []byte("ADDRESS=192.168.1.5\nHOSTNAME=Pi4\nDOMAINNAME=fritz.box\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nm, []byte("host_name='pi4'\nOTHER=x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	addrs := []net.Addr{
		&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)},
		&net.IPNet{IP: net.ParseIP("192.168.1.5"), Mask: net.CIDRMask(24, 32)},
		&net.IPNet{IP: net.ParseIP("192.168.1.5"), Mask: net.CIDRMask(24, 32)},
		&net.IPNet{IP: net.ParseIP("fe80::1"), Mask: net.CIDRMask(64, 128)},
		&net.IPNet{IP: net.ParseIP("::1"), Mask: net.CIDRMask(128, 128)},
	}
	dns, ips := Names("MyPi", []string{sd, nm, filepath.Join(dir, "fehlt")}, addrs)
	want := []string{"mypi", "minenewpeon.local", "localhost", "mypi.local", "pi4", "pi4.fritz.box"}
	if !slices.Equal(dns, want) {
		t.Fatalf("Namen: %v", dns)
	}
	if len(ips) != 2 || ips[0].String() != "192.168.1.5" || ips[1].String() != "fe80::1" {
		t.Fatalf("IPs: %v", ips)
	}
	dns, _ = Names("bad_name!", nil, nil)
	if !slices.Equal(dns, []string{"minenewpeon.local", "localhost"}) {
		t.Fatalf("ungültiger Hostname nicht verworfen: %v", dns)
	}
}

func TestFingerprint(t *testing.T) {
	m, _, _ := newTest(t)
	b, err := os.ReadFile(filepath.Join(m.Dir, "server.pem"))
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(b)
	want := fingerprint(blk.Bytes)
	fp, exp, names := m.Info()
	if fp != want || len(fp) != 95 || fp[2] != ':' {
		t.Fatalf("Info: %q, erwartet %q", fp, want)
	}
	if exp.IsZero() || !slices.Contains(names, "pi.local") || !slices.Contains(names, "192.168.1.5") {
		t.Fatalf("Info: %v %v", exp, names)
	}
	f, err := os.ReadFile(filepath.Join(m.Dir, "server.fingerprint"))
	if err != nil || strings.TrimSpace(string(f)) != want {
		t.Fatalf("server.fingerprint: %q %v", f, err)
	}
}
