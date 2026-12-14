// Package tlsca manages the self-signed server certificate of the web interface.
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

// The certificate is renewed when it expires in less than 30 days.
const renewBefore = 30 * 24 * time.Hour

// A connection with an unknown name or address triggers a re-check at most every 5 minutes.
const sniInterval = 5 * time.Minute

const validity = 365 * 24 * time.Hour

// Manager holds the key and the current self-signed certificate.
type Manager struct {
	// Dir contains server.key, server.pem and server.fingerprint.
	Dir string
	// SANs returns the wanted names and IP addresses (default: SystemNames).
	SANs func() ([]string, []net.IP)
	// Now returns the current time (default: time.Now).
	Now func() time.Time

	mu      sync.Mutex
	key     *ecdsa.PrivateKey
	cert    *tls.Certificate
	leaf    *x509.Certificate
	lastSNI time.Time
}

// New creates a Manager for the directory dir.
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

// Init loads key and certificate or creates them and checks the SAN list (check at start).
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

// Refresh compares the SAN list and the remaining lifetime with the certificate and issues a new one if needed.
// It returns true when a new certificate was issued.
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
	if m.cert != nil && sansCover(m.leaf, dns, ips) && m.now().Add(renewBefore).Before(m.leaf.NotAfter) {
		return false, nil
	}
	if err := m.issueLocked(dns, ips); err != nil {
		return false, err
	}
	return true, nil
}

// Run checks the SAN list and the lifetime on every tick (daily in operation) until ctx ends.
func (m *Manager) Run(ctx context.Context, tick <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			if _, err := m.Refresh(); err != nil {
				log.Printf("TLS: certificate check failed: %v", err)
			}
		}
	}
}

// GetCertificate is meant for tls.Config.GetCertificate. If the connection asks for a name or
// a local address that is not in the certificate, a re-check follows (at most every 5 minutes).
func (m *Manager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	if m.missing(hello) && m.allowSNI() {
		if _, err := m.Refresh(); err != nil {
			log.Printf("TLS: re-check failed: %v", err)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cert == nil {
		return nil, errors.New("no certificate available")
	}
	return m.cert, nil
}

// missing reports whether the name (SNI) or the local destination address is missing in the certificate.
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

// allowSNI allows a re-check triggered by a connection at most every 5 minutes.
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

// Info returns the SHA-256 fingerprint, the expiry date and the names and addresses of the certificate.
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

// CertPEM returns the current certificate in PEM form (nil before the first certificate exists). Clients that want to
// check the connection can use it as their trusted certificate.
func (m *Manager) CertPEM() []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leaf == nil {
		return nil
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: m.leaf.Raw})
}

// fingerprint returns the SHA-256 fingerprint of the DER certificate as openssl shows it (hex, colons).
func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// sansCover tells whether the certificate already holds every wanted name and address. Names and addresses
// that are no longer wanted do not matter: a missing address right after boot (the network is not up yet)
// must not replace the certificate, because a new certificate makes the browser warn again. Stale entries
// disappear at the next renewal.
func sansCover(leaf *x509.Certificate, dns []string, ips []net.IP) bool {
	for _, n := range dns {
		if !slices.Contains(leaf.DNSNames, n) {
			return false
		}
	}
	have := ipStrings(leaf.IPAddresses)
	for _, s := range ipStrings(ips) {
		if !slices.Contains(have, s) {
			return false
		}
	}
	return true
}

func ipStrings(ips []net.IP) []string {
	var out []string
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	slices.Sort(out)
	return out
}

// loadKey loads the existing key (if it is missing, a new one is created when issuing).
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

// loadServer loads an existing certificate if it matches the key.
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

// ensureFingerprint creates server.fingerprint if the file is missing.
func (m *Manager) ensureFingerprint() error {
	p := filepath.Join(m.Dir, "server.fingerprint")
	if _, err := os.Stat(p); err == nil || m.leaf == nil {
		return nil
	}
	return writeFile(p, []byte(fingerprint(m.leaf.Raw)+"\n"), 0o644)
}

// writeFile writes the file and sets the permissions even if it already existed.
func writeFile(path string, data []byte, mode os.FileMode) error {
	if err := os.WriteFile(path, data, mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}
