package tlsca

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// leaseGlobs are the places where network services store DHCP leases.
var leaseGlobs = []string{
	"/run/systemd/netif/leases/*",
	"/var/lib/dhcpcd/*.lease",
	"/var/lib/NetworkManager/*.lease",
}

// SystemNames reads the host name, leases and interface addresses of the system.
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

// Names determines the names (DNS) and IP addresses for the certificate.
// Host name, lease files and addresses come as parameters so the call stays testable.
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
	return normalize(dns, stableIPs(ips))
}

// parseLease reads HOSTNAME=/DOMAINNAME= (systemd-networkd) or host_name=/domain_name= (dhcpcd, NetworkManager).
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

// stableIPs keeps the IPv4 addresses that can be used to reach the device. IPv6 addresses are left out:
// link-local ones differ per interface and privacy addresses change every day, and every change would
// mean a new certificate and a new browser warning. IPv6 users reach the device by its name.
func stableIPs(ips []net.IP) []net.IP {
	var out []net.IP
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil && !v4.IsLinkLocalUnicast() {
			out = append(out, v4)
		}
	}
	return out
}

// normalize lowercases names, drops invalid and duplicate entries and leaves out loopback and
// unspecified addresses.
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
