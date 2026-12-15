package system

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/sv2"
)

// ProbePool resolves the host of a pool URL and tries a TCP connection to every address (IPv4 and IPv6),
// so that a pool the miner cannot reach can be told apart: no name resolution, no route, or a dropped connection.
// It returns one line per step.
func ProbePool(ctx context.Context, rawURL string) []string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return []string{rawURL + ": not a valid pool address"}
	}
	port := u.Port()
	if port == "" {
		port = "3333"
		if sv2.IsV2(rawURL) {
			port = strconv.Itoa(sv2.DefaultPort)
		}
	}
	host := u.Hostname()
	out := []string{fmt.Sprintf("%s:%s", host, port)}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	addrs, err := net.DefaultResolver.LookupIPAddr(rctx, host)
	if err != nil {
		return append(out, fmt.Sprintf("  name lookup failed after %d ms: %v", time.Since(start).Milliseconds(), err))
	}
	out = append(out, fmt.Sprintf("  name lookup ok in %d ms: %d address(es)", time.Since(start).Milliseconds(), len(addrs)))
	lines := make([]string, len(addrs))
	var wg sync.WaitGroup
	for i, a := range addrs {
		wg.Add(1)
		go func(i int, a net.IPAddr) {
			defer wg.Done()
			kind := "IPv4"
			if a.IP.To4() == nil {
				kind = "IPv6"
			}
			d := net.Dialer{Timeout: 8 * time.Second}
			t0 := time.Now()
			c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(a.IP.String(), port))
			if err != nil {
				lines[i] = fmt.Sprintf("  %s %s: connect failed after %d ms: %v", kind, a.IP, time.Since(t0).Milliseconds(), shortErr(err))
				return
			}
			c.Close()
			lines[i] = fmt.Sprintf("  %s %s: connect ok in %d ms", kind, a.IP, time.Since(t0).Milliseconds())
		}(i, a)
	}
	wg.Wait()
	sort.Strings(lines)
	return append(out, lines...)
}

func shortErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 {
		return s[i+2:]
	}
	return s
}
