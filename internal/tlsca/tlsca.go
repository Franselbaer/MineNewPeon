// Package tlsca verwaltet eine lokale CA und das Serverzertifikat der Weboberfläche.
package tlsca

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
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

const caValidity = 10 * 365 * 24 * time.Hour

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
	certPath, keyPath := m.CAPath(), filepath.Join(m.Dir, "ca.key")
	cert, key, err := loadCA(certPath, keyPath)
	if err == nil {
		m.ca, m.caKey = cert, key
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("CA laden: %w", err)
	}
	key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := newSerial()
	if err != nil {
		return err
	}
	now := m.now()
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "MineNewPeon Local CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(caValidity), KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	cert, err = x509.ParseCertificate(der)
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
	return nil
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
