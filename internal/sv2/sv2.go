// Package sv2 prepares Stratum V2 pools. BFGMiner only speaks Stratum V1, so pools with a stratum2+tcp:// URL are served
// by the translator proxy of the Stratum reference implementation (translator_sv2): the miner connects to the proxy on
// the loopback address (V1), and the proxy talks to the pools (V2, encrypted). This package turns the pool list into
// the pool list for the miner and into the configuration file of the proxy. It does not start anything.
package sv2

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

const (
	// Scheme starts the URL of a Stratum V2 pool: stratum2+tcp://host[:port]/<authority key of the pool>.
	Scheme = "stratum2+tcp://"
	// DefaultPort is the Stratum V2 port when the URL has none.
	DefaultPort = 3336
	// LocalHost and LocalPort are where the proxy listens for the miner. Loopback only: Stratum V1 is not encrypted.
	LocalHost = "127.0.0.1"
	LocalPort = 34255
)

// Pool is a pool entry (the fields the plan needs).
type Pool struct {
	URL, User, Pass string
}

// Upstream is one Stratum V2 pool for the proxy.
type Upstream struct {
	Host string
	Port int
	// Key is the public key of the pool authority (Base58, as the pool publishes it). The proxy checks it fully.
	Key  string
	User string
}

// IsV2 reports whether the URL is a Stratum V2 pool URL.
func IsV2(u string) bool { return strings.HasPrefix(u, Scheme) }

// localBase is the address of the proxy without the BFGMiner options.
func localBase() string { return fmt.Sprintf("stratum+tcp://%s:%d", LocalHost, LocalPort) }

// LocalURL is the pool URL the miner uses to reach the proxy. "#transparency=0" tells BFGMiner (5.5.7 and newer) not to
// send mining.get_transactions: the proxy does not know it and closes the connection, which sent BFGMiner into a loop of
// reconnects.
func LocalURL() string { return localBase() + "#transparency=0" }

// IsLocalURL reports whether the pool URL (as the miner shows it, with or without the options) is the proxy.
func IsLocalURL(u string) bool {
	if i := strings.IndexByte(u, '#'); i >= 0 {
		u = u[:i]
	}
	return u == localBase()
}

const base58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// ParseURL splits stratum2+tcp://host[:port]/<key>. The key is required because the proxy only talks to a pool whose
// authority key it knows. The check here only catches typos early (characters and length); the proxy validates the key.
func ParseURL(raw string) (Upstream, error) {
	var up Upstream
	if !IsV2(raw) {
		return up, fmt.Errorf("not a Stratum V2 pool address")
	}
	hostport, key, ok := strings.Cut(raw[len(Scheme):], "/")
	if !ok || key == "" {
		return up, fmt.Errorf("the key of the pool is missing: use %shost:port/<key>", Scheme)
	}
	if len(key) < 40 || len(key) > 60 || strings.Trim(key, base58) != "" {
		return up, fmt.Errorf("the key of the pool does not look like a Base58 public key")
	}
	up.Key = key
	up.Host, up.Port = hostport, DefaultPort
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return up, fmt.Errorf("invalid port %q", p)
		}
		up.Host, up.Port = h, n
	} else if strings.ContainsAny(hostport, ":[]") && !strings.HasPrefix(hostport, "[") {
		return up, fmt.Errorf("invalid address %q", hostport)
	} else {
		up.Host = strings.Trim(hostport, "[]")
	}
	if up.Host == "" || strings.Trim(strings.ToLower(up.Host), "abcdefghijklmnopqrstuvwxyz0123456789.-:") != "" {
		return up, fmt.Errorf("invalid host name %q", up.Host)
	}
	return up, nil
}

// Plan is the result for a pool list.
type Plan struct {
	// Pools is the list for the miner: Stratum V1 pools unchanged, and one local entry in the place of the first
	// Stratum V2 pool (the proxy hands the V2 pools over to each other itself, in the order of the list).
	Pools []Pool
	// Upstreams are the Stratum V2 pools for the proxy, in priority order. Empty: the proxy is not needed.
	Upstreams []Upstream
	// Problems lists pools that were left out (should not happen, the web interface validates the URLs).
	Problems []string
}

// Build makes the plan for the enabled pools in priority order.
func Build(pools []Pool) Plan {
	var pl Plan
	for _, p := range pools {
		if !IsV2(p.URL) {
			pl.Pools = append(pl.Pools, p)
			continue
		}
		up, err := ParseURL(p.URL)
		if err != nil {
			pl.Problems = append(pl.Problems, fmt.Sprintf("%s: %v", p.URL, err))
			continue
		}
		up.User = p.User
		if len(pl.Upstreams) == 0 {
			// The proxy ignores the user name of the miner (each pool has its own identity in the proxy file).
			pl.Pools = append(pl.Pools, Pool{URL: LocalURL(), User: "minenewpeon", Pass: "x"})
		}
		pl.Upstreams = append(pl.Upstreams, up)
	}
	return pl
}

// tomlString quotes s as a TOML basic string.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, "\\u%04X", r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Settings are the values the daemon sets for the proxy (not changeable in the web interface; shown by the status line
// and the monitoring interface).
type Settings struct {
	// Listen is where the miner connects (loopback only).
	Listen string `json:"listen"`
	// Extranonce2Size is the size of the part of the extranonce the miner may roll, in bytes.
	Extranonce2Size int `json:"extranonce2_size"`
	// AggregateChannels: all miners share one channel to the pool.
	AggregateChannels bool `json:"aggregate_channels"`
	// MinMinerHashrate is the hashrate in H/s that sets the starting difficulty (from the expected hashrate of the device).
	MinMinerHashrate float64 `json:"min_miner_hashrate_hps"`
	// SharesPerMinute is the aim of the difficulty adjustment.
	SharesPerMinute float64 `json:"shares_per_minute"`
	// Vardiff: the proxy adjusts the difficulty by itself.
	Vardiff bool `json:"vardiff"`
	// KeepaliveSecs: a miner that gets no new job for this long receives a refreshed one.
	KeepaliveSecs int `json:"keepalive_secs"`
}

// Settings returns the values for a device with the given expected hashrate in MH/s (0: unknown, 1 GH/s is assumed).
func (p Plan) Settings(expectedMHs float64) Settings {
	hash := 1e9
	if expectedMHs > 0 {
		hash = expectedMHs * 1e6
	}
	return Settings{
		Listen: fmt.Sprintf("%s:%d", LocalHost, LocalPort), Extranonce2Size: 4, AggregateChannels: true,
		MinMinerHashrate: hash, SharesPerMinute: 6, Vardiff: true, KeepaliveSecs: 60,
	}
}

// Config writes the configuration file of the proxy (TOML). expectedMHs is the expected hashrate of the whole device
// in MH/s (0: unknown); it sets the starting difficulty, which the proxy then adjusts by itself.
func (p Plan) Config(expectedMHs float64) string {
	st := p.Settings(expectedMHs)
	var b strings.Builder
	fmt.Fprintf(&b, "# Written by minenewpeon, changes are overwritten at the next start.\n")
	fmt.Fprintf(&b, "downstream_address = %s\ndownstream_port = %d\n", tomlString(LocalHost), LocalPort)
	b.WriteString("max_supported_version = 2\nmin_supported_version = 2\n")
	fmt.Fprintf(&b, "downstream_extranonce2_size = %d\nverify_payout = false\naggregate_channels = %t\n\n", st.Extranonce2Size, st.AggregateChannels)
	b.WriteString("[downstream_difficulty_config]\n")
	fmt.Fprintf(&b, "min_individual_miner_hashrate = %.1f\nshares_per_minute = %.1f\nenable_vardiff = %t\njob_keepalive_interval_secs = %d\n",
		st.MinMinerHashrate, st.SharesPerMinute, st.Vardiff, st.KeepaliveSecs)
	for _, u := range p.Upstreams {
		fmt.Fprintf(&b, "\n[[upstreams]]\naddress = %s\nport = %d\nauthority_pubkey = %s\nuser_identity = %s\n",
			tomlString(u.Host), u.Port, tomlString(u.Key), tomlString(u.User))
	}
	return b.String()
}

// WaitListening waits until something accepts connections on host:port, at most timeout. It reports whether it does.
// The proxy opens its local port only after it has set up the encrypted connection to the pool (a second or more on a
// small device). A miner that starts earlier finds the port closed, drops to the next pool and comes back only after
// its retry pause and a stability period.
func WaitListening(host string, port int, timeout time.Duration) bool {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	deadline := time.Now().Add(timeout)
	for {
		if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			_ = c.Close()
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
}
