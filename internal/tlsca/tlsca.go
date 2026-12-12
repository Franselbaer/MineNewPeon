// Package tlsca verwaltet eine lokale CA und das Serverzertifikat der Weboberfläche.
package tlsca

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Das Serverzertifikat wird erneuert, wenn es in weniger als 30 Tagen abläuft.
const renewBefore = 30 * 24 * time.Hour

// Ein Verbindungsaufbau mit unbekanntem Namen oder unbekannter Adresse löst höchstens alle 5 Minuten eine Neuprüfung aus.
const sniInterval = 5 * time.Minute

const serverValidity = 90 * 24 * time.Hour

const caValidity = 5 * 365 * 24 * time.Hour

// baseDomains und baseRanges begrenzen, wofür die CA Zertifikate ausstellen darf (kritische Name Constraints).
// Ein gestohlener CA-Schlüssel taugt damit nicht für beliebige Webseiten.
var baseDomains = []string{"local", "localhost", "lan", "home.arpa", "fritz.box", "internal", "home", "localdomain"}

var baseRanges = []string{"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "::1/128", "fc00::/7", "fe80::/10"}

func permittedRanges() []*net.IPNet {
	var out []*net.IPNet
	for _, c := range baseRanges {
		if _, n, err := net.ParseCIDR(c); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func permittedDNS(name string, domains []string) bool {
	if len(domains) == 0 {
		return true
	}
	for _, d := range domains {
		if name == d || strings.HasSuffix(name, "."+d) {
			return true
		}
	}
	return false
}

func permittedIP(ip net.IP, ranges []*net.IPNet) bool {
	if len(ranges) == 0 {
		return true
	}
	for _, r := range ranges {
		if r.Contains(ip) {
			return true
		}
	}
	return false
}

// Manager hält die CA und das aktuelle Serverzertifikat.
type Manager struct {
	// Dir enthält ca.pem, ca.key, server.pem und server.key.
	Dir string
	// SANs liefert die gewünschten Namen und IP-Adressen (Standard: SystemNames).
	SANs func() ([]string, []net.IP)
	// Now liefert die aktuelle Zeit (Standard: time.Now).
	Now func() time.Time

	mu      sync.Mutex
	ca      *x509.Certificate
	caKey   *ecdsa.PrivateKey
	cert    *tls.Certificate
	leaf    *x509.Certificate
	lastSNI time.Time
	dropped int
}

// New legt einen Manager für das Verzeichnis dir an.
func New(dir string) *Manager {
	return &Manager{Dir: dir, SANs: SystemNames, Now: time.Now}
}

// CAPath ist der Pfad der öffentlichen CA-Datei.
func (m *Manager) CAPath() string { return filepath.Join(m.Dir, "ca.pem") }

func (m *Manager) now() time.Time {
	if m.Now == nil {
		return time.Now()
	}
	return m.Now()
}

func (m *Manager) rawSans() ([]string, []net.IP) {
	f := m.SANs
	if f == nil {
		f = SystemNames
	}
	return normalize(f())
}

// sans liefert die gewünschten Namen und Adressen ohne die, die außerhalb der CA-Beschränkung liegen.
func (m *Manager) sans() ([]string, []net.IP) {
	rawDNS, rawIPs := m.rawSans()
	var dns []string
	var ips []net.IP
	drop := 0
	for _, n := range rawDNS {
		if permittedDNS(n, m.ca.PermittedDNSDomains) {
			dns = append(dns, n)
		} else {
			drop++
		}
	}
	for _, ip := range rawIPs {
		if permittedIP(ip, m.ca.PermittedIPRanges) {
			ips = append(ips, ip)
		} else {
			drop++
		}
	}
	if drop != m.dropped && drop > 0 {
		log.Printf("TLS: %d Name(n) oder Adresse(n) liegen außerhalb der CA-Beschränkung und fehlen im Zertifikat; CA auf der Seite HTTPS neu erzeugen", drop)
	}
	m.dropped = drop
	if len(dns) == 0 && len(ips) == 0 {
		dns = []string{"minenewpeon.local"}
	}
	return dns, ips
}

// Dropped liefert die Zahl der Namen und Adressen, die wegen der CA-Beschränkung nicht im Zertifikat stehen.
func (m *Manager) Dropped() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dropped
}

// RegenerateCA erzeugt eine neue CA (mit den aktuellen Namen in der Beschränkung) und stellt das Zertifikat neu aus.
// Die CA muss danach in den Browsern neu importiert werden.
func (m *Manager) RegenerateCA() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.MkdirAll(m.Dir, 0o750); err != nil {
		return err
	}
	if err := m.createCA(); err != nil {
		return err
	}
	m.cert, m.leaf = nil, nil
	_ = os.Remove(filepath.Join(m.Dir, "server.pem"))
	_, err := m.refreshLocked()
	return err
}

// Init lädt oder erzeugt die CA und prüft das Serverzertifikat (Prüfung beim Start).
func (m *Manager) Init() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.MkdirAll(m.Dir, 0o750); err != nil {
		return err
	}
	if err := m.loadOrCreateCA(); err != nil {
		return err
	}
	if err := m.ensureFingerprint(); err != nil {
		return err
	}
	_, err := m.refreshLocked()
	return err
}

// Refresh vergleicht die SAN-Liste und die Restlaufzeit mit dem Zertifikat und stellt bei Bedarf ein neues aus.
// Es liefert true, wenn ein neues Zertifikat ausgestellt wurde.
func (m *Manager) Refresh() (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refreshLocked()
}

func (m *Manager) refreshLocked() (bool, error) {
	if m.ca == nil {
		return false, errors.New("CA nicht geladen")
	}
	dns, ips := m.sans()
	if m.cert == nil {
		m.loadServer()
	}
	if m.cert != nil && sansMatch(m.leaf, dns, ips) && m.now().Add(renewBefore).Before(m.leaf.NotAfter) {
		return false, nil
	}
	if err := m.issueLocked(dns, ips); err != nil {
		return false, err
	}
	return true, nil
}

// Run prüft bei jedem Tick (im Betrieb täglich) die SAN-Liste und die Laufzeit, bis ctx endet.
func (m *Manager) Run(ctx context.Context, tick <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			if _, err := m.Refresh(); err != nil {
				log.Printf("TLS: Prüfung des Zertifikats fehlgeschlagen: %v", err)
			}
		}
	}
}

// GetCertificate ist für tls.Config.GetCertificate gedacht. Verlangt der Verbindungsaufbau einen Namen oder
// eine lokale Adresse, die nicht im Zertifikat steht, folgt (höchstens alle 5 Minuten) eine Neuprüfung.
func (m *Manager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if m.missing(hello) && m.allowSNI() {
		if _, err := m.Refresh(); err != nil {
			log.Printf("TLS: Neuprüfung fehlgeschlagen: %v", err)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cert == nil {
		return nil, errors.New("kein Zertifikat vorhanden")
	}
	return m.cert, nil
}

// missing meldet, ob der Name (SNI) oder die lokale Zieladresse im Zertifikat fehlt.
func (m *Manager) missing(hello *tls.ClientHelloInfo) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leaf == nil {
		return true
	}
	name := strings.ToLower(strings.TrimSuffix(hello.ServerName, "."))
	if name != "" && net.ParseIP(name) == nil && !slices.Contains(m.leaf.DNSNames, name) {
		return true
	}
	if hello.Conn != nil {
		if ta, ok := hello.Conn.LocalAddr().(*net.TCPAddr); ok && !ta.IP.IsLoopback() {
			for _, ip := range m.leaf.IPAddresses {
				if ip.Equal(ta.IP) {
					return false
				}
			}
			return true
		}
	}
	return false
}

// allowSNI erlaubt höchstens alle 5 Minuten eine durch Verbindungsaufbau ausgelöste Neuprüfung.
func (m *Manager) allowSNI() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if !m.lastSNI.IsZero() && now.Sub(m.lastSNI) < sniInterval {
		return false
	}
	m.lastSNI = now
	return true
}

// sansMatch vergleicht die Namen und Adressen im Zertifikat mit den gewünschten.
func sansMatch(leaf *x509.Certificate, dns []string, ips []net.IP) bool {
	a, b := slices.Clone(leaf.DNSNames), slices.Clone(dns)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b) && slices.Equal(ipStrings(leaf.IPAddresses), ipStrings(ips))
}

func ipStrings(ips []net.IP) []string {
	var out []string
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	slices.Sort(out)
	return out
}

func (m *Manager) loadOrCreateCA() error {
	cert, key, err := loadCA(m.CAPath(), filepath.Join(m.Dir, "ca.key"))
	if err == nil {
		m.ca, m.caKey = cert, key
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("CA laden: %w", err)
	}
	return m.createCA()
}

func (m *Manager) createCA() error {
	certPath, keyPath := m.CAPath(), filepath.Join(m.Dir, "ca.key")
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := newSerial()
	if err != nil {
		return err
	}
	now := m.now()
	domains := slices.Clone(baseDomains)
	names, _ := m.rawSans()
	for _, n := range names {
		if !slices.Contains(domains, n) {
			domains = append(domains, n)
		}
	}
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "MineNewPeon Local CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(caValidity), KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, BasicConstraintsValid: true, IsCA: true, MaxPathLen: 0, MaxPathLenZero: true, PermittedDNSDomainsCritical: true, PermittedDNSDomains: domains, PermittedIPRanges: permittedRanges()}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err := writeFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return err
	}
	if err := writeFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return err
	}
	m.ca, m.caKey = cert, key
	return writeFile(filepath.Join(m.Dir, "ca.fingerprint"), []byte(fingerprint(der)+"\n"), 0o644)
}

// ensureFingerprint legt ca.fingerprint an, falls die Datei fehlt.
func (m *Manager) ensureFingerprint() error {
	p := filepath.Join(m.Dir, "ca.fingerprint")
	if _, err := os.Stat(p); err == nil {
		return nil
	}
	return writeFile(p, []byte(fingerprint(m.ca.Raw)+"\n"), 0o644)
}

// fingerprint liefert den SHA-256-Fingerabdruck des DER-Zertifikats wie openssl ihn zeigt (Hex, Doppelpunkte).
func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// Info liefert den Fingerabdruck der CA und die Ablaufdaten von CA und Serverzertifikat.
func (m *Manager) Info() (fp string, caExpires, serverExpires time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ca == nil {
		return "", time.Time{}, time.Time{}
	}
	if m.leaf != nil {
		serverExpires = m.leaf.NotAfter
	}
	return fingerprint(m.ca.Raw), m.ca.NotAfter, serverExpires
}

func loadCA(certPath, keyPath string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	cb, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, err
	}
	kb, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, err
	}
	cp, _ := pem.Decode(cb)
	kp, _ := pem.Decode(kb)
	if cp == nil || kp == nil {
		return nil, nil, errors.New("kein PEM in CA-Dateien")
	}
	cert, err := x509.ParseCertificate(cp.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, err := x509.ParseECPrivateKey(kp.Bytes)
	if err != nil {
		return nil, nil, err
	}
	return cert, key, nil
}

// loadServer lädt ein vorhandenes Serverzertifikat, sofern die CA es signiert hat.
func (m *Manager) loadServer() {
	c, err := tls.LoadX509KeyPair(filepath.Join(m.Dir, "server.pem"), filepath.Join(m.Dir, "server.key"))
	if err != nil {
		return
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil || leaf.CheckSignatureFrom(m.ca) != nil {
		return
	}
	c.Leaf = leaf
	m.cert, m.leaf = &c, leaf
}

func (m *Manager) issueLocked(dns []string, ips []net.IP) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := newSerial()
	if err != nil {
		return err
	}
	now := m.now()
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "MineNewPeon"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(serverValidity), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: dns, IPAddresses: ips}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, m.ca, &key.PublicKey, m.caKey)
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(m.Dir, "server.key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(m.Dir, "server.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return err
	}
	m.cert = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
	m.leaf = leaf
	return nil
}

func newSerial() (*big.Int, error) {
	return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
}

// writeFile schreibt die Datei und setzt die Rechte auch dann, wenn sie schon existierte.
func writeFile(path string, data []byte, mode os.FileMode) error {
	if err := os.WriteFile(path, data, mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}
