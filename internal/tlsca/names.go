package tlsca

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// leaseGlobs sind die Orte, an denen Netzwerkdienste DHCP-Leases ablegen.
var leaseGlobs = []string{
	"/run/systemd/netif/leases/*",
	"/var/lib/dhcpcd/*.lease",
	"/var/lib/NetworkManager/*.lease",
}

// SystemNames liest Hostname, Leases und Schnittstellenadressen des Systems.
func SystemNames() ([]string, []net.IP) {
	host, _ := os.Hostname()
	var files []string
	for _, g := range leaseGlobs {
		m, _ := filepath.Glob(g)
		files = append(files, m...)
	}
	addrs, _ := net.InterfaceAddrs()
	return Names(host, files, addrs)
}

// Names bestimmt die Namen (DNS) und IP-Adressen für das Zertifikat.
// Hostname, Lease-Dateien und Adressen kommen als Parameter, damit der Aufruf testbar bleibt.
func Names(hostname string, leaseFiles []string, addrs []net.Addr) ([]string, []net.IP) {
	dns := []string{hostname, "minenewpeon.local", "localhost"}
	if hostname != "" && !strings.Contains(hostname, ".") {
		dns = append(dns, hostname+".local")
	}
	for _, f := range leaseFiles {
		h, d := parseLease(f)
		if h == "" {
			continue
		}
		dns = append(dns, h)
		if d != "" {
			dns = append(dns, h+"."+d)
		}
	}
	var ips []net.IP
	for _, a := range addrs {
		switch v := a.(type) {
		case *net.IPNet:
			ips = append(ips, v.IP)
		case *net.IPAddr:
			ips = append(ips, v.IP)
		}
	}
	return normalize(dns, ips)
}

// parseLease liest HOSTNAME=/DOMAINNAME= (systemd-networkd) bzw. host_name=/domain_name= (dhcpcd, NetworkManager).
func parseLease(path string) (host, domain string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimPrefix(strings.TrimSpace(sc.Text()), "option ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch strings.TrimSpace(k) {
		case "HOSTNAME", "host_name":
			host = v
		case "DOMAINNAME", "domain_name":
			domain = v
		}
	}
	return host, domain
}

// normalize schreibt Namen klein, verwirft ungültige und doppelte Einträge und lässt Loopback- und
// unspezifizierte Adressen weg.
func normalize(dns []string, ips []net.IP) ([]string, []net.IP) {
	var outDNS []string
	seen := map[string]bool{}
	for _, n := range dns {
		n = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(n), "."))
		if !validName(n) || seen[n] {
			continue
		}
		seen[n] = true
		outDNS = append(outDNS, n)
	}
	var outIPs []net.IP
	seenIP := map[string]bool{}
	for _, ip := range ips {
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
			continue
		}
		k := ip.String()
		if seenIP[k] {
			continue
		}
		seenIP[k] = true
		outIPs = append(outIPs, ip)
	}
	return outDNS, outIPs
}

func validName(s string) bool {
	if s == "" || len(s) > 253 || net.ParseIP(s) != nil {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
