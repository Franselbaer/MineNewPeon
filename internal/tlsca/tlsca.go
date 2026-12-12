// Package tlsca verwaltet das selbstsignierte Serverzertifikat der Weboberfläche.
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

// Das Zertifikat wird erneuert, wenn es in weniger als 30 Tagen abläuft.
const renewBefore = 30 * 24 * time.Hour

// Ein Verbindungsaufbau mit unbekanntem Namen oder unbekannter Adresse löst höchstens alle 5 Minuten eine Neuprüfung aus.
const sniInterval = 5 * time.Minute

const validity = 365 * 24 * time.Hour

// Manager hält den Schlüssel und das aktuelle selbstsignierte Zertifikat.
type Manager struct {
	// Dir enthält server.key, server.pem und server.fingerprint.
	Dir string
	// SANs liefert die gewünschten Namen und IP-Adressen (Standard: SystemNames).
	SANs func() ([]string, []net.IP)
	// Now liefert die aktuelle Zeit (Standard: time.Now).
	Now func() time.Time

	mu      sync.Mutex
	key     *ecdsa.PrivateKey
	cert    *tls.Certificate
	leaf    *x509.Certificate
	lastSNI time.Time
}

// New legt einen Manager für das Verzeichnis dir an.
func New(dir string) *Manager {
	return &Manager{Dir: dir, SANs: SystemNames, Now: time.Now}
}

func (m *Manager) now() time.Time {
	if m.Now == nil {
		return time.Now()
	}
	return m.Now()
}

func (m *Manager) sans() ([]string, []net.IP) {
	f := m.SANs
	if f == nil {
		f = SystemNames
	}
	dns, ips := normalize(f())
	if len(dns) == 0 && len(ips) == 0 {
		dns = []string{"minenewpeon.local"}
	}
	return dns, ips
}

// Init lädt Schlüssel und Zertifikat oder erzeugt sie und prüft die SAN-Liste (Prüfung beim Start).
func (m *Manager) Init() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.MkdirAll(m.Dir, 0o750); err != nil {
		return err
	}
	m.loadKey()
	if _, err := m.refreshLocked(); err != nil {
		return err
	}
	return m.ensureFingerprint()
}

// Refresh vergleicht die SAN-Liste und die Restlaufzeit mit dem Zertifikat und stellt bei Bedarf ein neues aus.
// Es liefert true, wenn ein neues Zertifikat ausgestellt wurde.
func (m *Manager) Refresh() (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.refreshLocked()
}

func (m *Manager) refreshLocked() (bool, error) {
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

// Info liefert den SHA-256-Fingerabdruck, das Ablaufdatum und die Namen und Adressen des Zertifikats.
func (m *Manager) Info() (fp string, expires time.Time, names []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leaf == nil {
		return "", time.Time{}, nil
	}
	names = slices.Clone(m.leaf.DNSNames)
	for _, ip := range m.leaf.IPAddresses {
		names = append(names, ip.String())
	}
	return fingerprint(m.leaf.Raw), m.leaf.NotAfter, names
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

// loadKey lädt den vorhandenen Schlüssel (fehlt er, entsteht beim Ausstellen ein neuer).
func (m *Manager) loadKey() {
	b, err := os.ReadFile(filepath.Join(m.Dir, "server.key"))
	if err != nil {
		return
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return
	}
	if key, err := x509.ParseECPrivateKey(blk.Bytes); err == nil {
		m.key = key
	}
}

// loadServer lädt ein vorhandenes Zertifikat, sofern es zum Schlüssel passt.
func (m *Manager) loadServer() {
	if m.key == nil {
		return
	}
	b, err := os.ReadFile(filepath.Join(m.Dir, "server.pem"))
	if err != nil {
		return
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return
	}
	leaf, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return
	}
	pub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok || !pub.Equal(&m.key.PublicKey) {
		return
	}
	m.cert = &tls.Certificate{Certificate: [][]byte{leaf.Raw}, PrivateKey: m.key, Leaf: leaf}
	m.leaf = leaf
}

func (m *Manager) issueLocked(dns []string, ips []net.IP) error {
	if m.key == nil {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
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
		m.key = key
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return err
	}
	now := m.now()
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "MineNewPeon"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(validity), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, DNSNames: dns, IPAddresses: ips}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &m.key.PublicKey, m.key)
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(m.Dir, "server.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return err
	}
	m.cert = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: m.key, Leaf: leaf}
	m.leaf = leaf
	return writeFile(filepath.Join(m.Dir, "server.fingerprint"), []byte(fingerprint(der)+"\n"), 0o644)
}

// ensureFingerprint legt server.fingerprint an, falls die Datei fehlt.
func (m *Manager) ensureFingerprint() error {
	p := filepath.Join(m.Dir, "server.fingerprint")
	if _, err := os.Stat(p); err == nil || m.leaf == nil {
		return nil
	}
	return writeFile(p, []byte(fingerprint(m.leaf.Raw)+"\n"), 0o644)
}

// writeFile schreibt die Datei und setzt die Rechte auch dann, wenn sie schon existierte.
func writeFile(path string, data []byte, mode os.FileMode) error {
	if err := os.WriteFile(path, data, mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}
