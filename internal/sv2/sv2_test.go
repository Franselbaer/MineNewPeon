package sv2

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

const key = "9auqWEzQDVyd2oe1JVGFLMLHZtCo2FFqZwtKA5gd9xbuEu7PH72"

func TestLocalURL(t *testing.T) {
	if !strings.Contains(LocalURL(), "#transparency=0") {
		t.Errorf("no transparency option: %s", LocalURL())
	}
	for _, u := range []string{LocalURL(), "stratum+tcp://127.0.0.1:34255", "stratum+tcp://127.0.0.1:34255#xnsub"} {
		if !IsLocalURL(u) {
			t.Errorf("%q is the proxy", u)
		}
	}
	for _, u := range []string{"", "stratum+tcp://127.0.0.1:3333", "stratum+tcp://pool.example:34255", "stratum+tcp://127.0.0.1:342550"} {
		if IsLocalURL(u) {
			t.Errorf("%q is not the proxy", u)
		}
	}
}

func TestParseURL(t *testing.T) {
	up, err := ParseURL("stratum2+tcp://pool.example.com:34254/" + key)
	if err != nil || up.Host != "pool.example.com" || up.Port != 34254 || up.Key != key {
		t.Fatalf("%+v %v", up, err)
	}
	up, err = ParseURL("stratum2+tcp://v2.example.org/" + key)
	if err != nil || up.Port != DefaultPort || up.Host != "v2.example.org" {
		t.Fatalf("default port: %+v %v", up, err)
	}
	up, err = ParseURL("stratum2+tcp://[2001:db8::1]:3336/" + key)
	if err != nil || up.Host != "2001:db8::1" || up.Port != 3336 {
		t.Fatalf("ipv6: %+v %v", up, err)
	}
	for _, bad := range []string{
		"stratum+tcp://pool.example.com:3333",
		"stratum2+tcp://pool.example.com:3336",
		"stratum2+tcp://pool.example.com:3336/",
		"stratum2+tcp://pool.example.com:3336/short",
		"stratum2+tcp://pool.example.com:3336/" + strings.Repeat("0", 50),
		"stratum2+tcp://pool.example.com:0/" + key,
		"stratum2+tcp://pool.example.com:99999/" + key,
		"stratum2+tcp://pool.example.com:abc/" + key,
		"stratum2+tcp:///" + key,
		"stratum2+tcp://po ol/" + key,
		"stratum2+tcp://pool\"x/" + key,
		"stratum2+tcp://a:b:c/" + key,
		"stratum2+tcp://pool.example.com:3336/" + key + "/x",
	} {
		if _, err := ParseURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestBuildPlan(t *testing.T) {
	v1 := Pool{URL: "stratum+tcp://a.example:3333", User: "u1", Pass: "x"}
	v2a := Pool{URL: "stratum2+tcp://b.example:3336/" + key, User: "u2.w", Pass: "ignored"}
	v2b := Pool{URL: "stratum2+tcp://c.example/" + key, User: "u3"}
	pl := Build([]Pool{v1, v2a, v1, v2b})
	if len(pl.Upstreams) != 2 || pl.Upstreams[0].User != "u2.w" || pl.Upstreams[1].Host != "c.example" {
		t.Fatalf("upstreams %+v", pl.Upstreams)
	}
	// V1, local proxy entry (first V2 place), V1: the second V2 pool does not appear for the miner
	if len(pl.Pools) != 3 || pl.Pools[1].URL != LocalURL() || pl.Pools[0] != v1 || pl.Pools[2] != v1 {
		t.Fatalf("pools %+v", pl.Pools)
	}
	// no V2: nothing for the proxy and the list is unchanged
	pl = Build([]Pool{v1})
	if len(pl.Upstreams) != 0 || len(pl.Pools) != 1 || pl.Pools[0] != v1 {
		t.Fatalf("v1 only: %+v", pl)
	}
	// a broken V2 pool is left out and reported
	pl = Build([]Pool{{URL: "stratum2+tcp://x/short"}, v1})
	if len(pl.Problems) != 1 || len(pl.Pools) != 1 || len(pl.Upstreams) != 0 {
		t.Fatalf("broken: %+v", pl)
	}
}

func TestConfig(t *testing.T) {
	pl := Build([]Pool{{URL: "stratum2+tcp://b.example:3336/" + key, User: `we"ird\name`}, {URL: "stratum2+tcp://c.example/" + key, User: "u3"}})
	c := pl.Config(5600)
	for _, want := range []string{
		`downstream_address = "127.0.0.1"`, "downstream_port = 34255", "min_individual_miner_hashrate = 5600000000.0",
		`address = "b.example"`, "port = 3336", `authority_pubkey = "` + key + `"`, `user_identity = "we\"ird\\name"`,
		`address = "c.example"`, `user_identity = "u3"`,
	} {
		if !strings.Contains(c, want) {
			t.Errorf("config lacks %q:\n%s", want, c)
		}
	}
	if strings.Count(c, "[[upstreams]]") != 2 {
		t.Errorf("upstreams:\n%s", c)
	}
	if !strings.Contains(pl.Config(0), "min_individual_miner_hashrate = 1000000000.0") {
		t.Error("default hashrate")
	}
	st := pl.Settings(5600)
	if st.Listen != "127.0.0.1:34255" || st.MinMinerHashrate != 5.6e9 || st.SharesPerMinute != 6 || !st.Vardiff || !st.AggregateChannels || st.Extranonce2Size != 4 || st.KeepaliveSecs != 60 {
		t.Errorf("settings %+v", st)
	}
	if got := tomlString("a\nb\x00"); got != `"a\u000Ab\u0000"` {
		t.Errorf("escape: %s", got)
	}
}

// freePort returns a port nothing listens on.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestWaitListeningSeesAPortThatOpensLate(t *testing.T) {
	port := freePort(t)
	opened := make(chan net.Listener, 1)
	go func() {
		time.Sleep(400 * time.Millisecond)
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			t.Error(err)
			opened <- nil
			return
		}
		opened <- l
	}()
	start := time.Now()
	ok := WaitListening("127.0.0.1", port, 5*time.Second)
	if l := <-opened; l != nil {
		defer l.Close()
	}
	if !ok {
		t.Fatal("the port opened, WaitListening did not see it")
	}
	if d := time.Since(start); d < 300*time.Millisecond || d > 3*time.Second {
		t.Errorf("waited %v, expected about 400ms", d)
	}
}

func TestWaitListeningGivesUpAtTheTimeout(t *testing.T) {
	start := time.Now()
	if WaitListening("127.0.0.1", freePort(t), 300*time.Millisecond) {
		t.Fatal("nothing listens, but WaitListening says yes")
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("waited %v for a 300ms timeout", d)
	}
}

func TestWaitListeningReturnsAtOnceWhenOpen(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	start := time.Now()
	if !WaitListening("127.0.0.1", l.Addr().(*net.TCPAddr).Port, 5*time.Second) {
		t.Fatal("open port not seen")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v for an open port", d)
	}
}
