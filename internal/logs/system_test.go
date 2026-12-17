package logs

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 7, 6, 0, 1, 0, time.UTC)

func TestParseSyslog(t *testing.T) {
	for _, c := range []struct {
		in   string
		pri  int
		line string
		ok   bool
	}{
		{"<30>Dec 17 06:00:01 daemon.info udevd[1855]: started\n", 30, "Dec 17 06:00:01 daemon.info udevd[1855]: started", true},
		{"<13>login: root logged in", 13, "Dec  7 06:00:01 login: root logged in", true}, // no time stamp: ours
		{"no priority at all", -1, "Dec  7 06:00:01 no priority at all", true},
		{"<999>not a priority", -1, "Dec  7 06:00:01 <999>not a priority", true},
		{"<14>Dec  7 06:00:01 a\nb\x00c", 14, "Dec  7 06:00:01 a b c", true}, // one message, one line
		{"<14>   \n", 14, "", false},
		{"", -1, "", false},
	} {
		pri, line, ok := ParseSyslog([]byte(c.in), testNow)
		if pri != c.pri || line != c.line || ok != c.ok {
			t.Errorf("ParseSyslog(%q) = %d, %q, %v; want %d, %q, %v", c.in, pri, line, ok, c.pri, c.line, c.ok)
		}
	}
}

func TestParseKmsg(t *testing.T) {
	for _, c := range []struct {
		in   string
		pri  int
		line string
		ok   bool
	}{
		{"6,1203,54594574,-;NET: Registered PF_INET6 protocol family\n", 6, "[   54.594574] NET: Registered PF_INET6 protocol family", true},
		{"4,7,123,-,caller=T1;semicolon; inside\n", 4, "[    0.000123] semicolon; inside", true},
		{"6,1203,x,-;broken time", 0, "", false},
		{"x,1203,5,-;broken priority", 0, "", false},
		{"999,1203,5,-;priority out of range", 0, "", false},
		{"no semicolon", 0, "", false},
		{"6,1;too few fields", 0, "", false},
		{"", 0, "", false},
	} {
		pri, line, ok := ParseKmsg(c.in)
		if pri != c.pri || line != c.line || ok != c.ok {
			t.Errorf("ParseKmsg(%q) = %d, %q, %v; want %d, %q, %v", c.in, pri, line, ok, c.pri, c.line, c.ok)
		}
	}
}

// waitFor polls until the log has the wanted text.
func waitFor(t *testing.T, s *Set, name, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(s.Last(name, 20), want) {
		if time.Now().After(deadline) {
			t.Fatalf("%s log lacks %q: %q", name, want, s.Last(name, 20))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestServeSyslogWritesTheDatagramsToTheLog(t *testing.T) {
	s, _ := testSet(t)
	s.MaxSize = 1 << 20
	l := openLog(t, s, "system")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr, err := ServeSyslog(ctx, "127.0.0.1:0", l)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("udp", addr.String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Write([]byte("<30>Dec 17 06:00:01 udevd[1]: hello\n")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, "system", "udevd[1]: hello")
}

func TestServeSyslogFailsWhenThePortIsTaken(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	s, _ := testSet(t)
	if _, err := ServeSyslog(context.Background(), pc.LocalAddr().String(), openLog(t, s, "system")); err == nil {
		t.Error("expected an error")
	}
}

const kmsgSample = "6,1,1000,-;first\n SUBSYSTEM=usb\n4,2,2500000,-;second\n"

func TestReadKmsgReadsTheRecordsAndSkipsTheDetails(t *testing.T) {
	s, _ := testSet(t)
	s.MaxSize = 1 << 20
	l := openLog(t, s, "kernel")
	p := filepath.Join(t.TempDir(), "kmsg")
	if err := os.WriteFile(p, []byte(kmsgSample), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReadKmsg(context.Background(), p, l, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, "kernel", "second")
	if got := s.Last("kernel", 10); got != "[    0.001000] first\n[    2.500000] second" {
		t.Errorf("kernel log %q", got)
	}
}

func TestReadKmsgCanSkipTheHistory(t *testing.T) {
	s, _ := testSet(t)
	l := openLog(t, s, "kernel")
	p := filepath.Join(t.TempDir(), "kmsg")
	if err := os.WriteFile(p, []byte(kmsgSample), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ReadKmsg(context.Background(), p, l, true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if got := s.Last("kernel", 10); got != "" {
		t.Errorf("history was not skipped: %q", got)
	}
}

func TestReadKmsgMissingFile(t *testing.T) {
	s, _ := testSet(t)
	if err := ReadKmsg(context.Background(), filepath.Join(t.TempDir(), "none"), openLog(t, s, "kernel"), false); err == nil {
		t.Error("expected an error")
	}
}

func TestNotifyWritesOneLineToTheSystemLogger(t *testing.T) {
	old := DevLog
	defer func() { DevLog = old }()
	DevLog = filepath.Join(t.TempDir(), "log")
	l, err := net.ListenPacket("unixgram", DevLog)
	if err != nil {
		t.Skipf("no unix datagram sockets here: %v", err)
	}
	defer l.Close()
	Notify("started\nsecond")
	_ = l.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 512)
	n, _, err := l.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(buf[:n]), "<30>minenewpeon: started second"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	DevLog = filepath.Join(t.TempDir(), "missing")
	Notify("nobody listens") // must not block or fail
}
