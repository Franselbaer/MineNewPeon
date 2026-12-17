package logs

import (
	"bufio"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func newTestForwarder(t *testing.T) *Forwarder {
	t.Helper()
	f := NewForwarder()
	t.Cleanup(f.Close)
	return f
}

// udpTarget listens on loopback and returns the setting that points to it.
func udpTarget(t *testing.T) (net.PacketConn, ForwardConfig) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	return pc, ForwardConfig{Enabled: true, Host: "127.0.0.1", Port: pc.LocalAddr().(*net.UDPAddr).Port, Proto: "udp", Shares: true}
}

func readDatagram(t *testing.T, pc net.PacketConn) string {
	t.Helper()
	_ = pc.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 4096)
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		t.Fatalf("nothing arrived: %v", err)
	}
	return string(buf[:n])
}

func TestForwardUDPFormat(t *testing.T) {
	pc, cfg := udpTarget(t)
	f := newTestForwarder(t)
	f.now = func() time.Time { return time.Date(2026, 12, 17, 6, 0, 1, 250e6, time.UTC) }
	f.Configure(cfg)
	f.Send("miner", -1, " [2026-12-17 06:00:01] Pool 0 alive")
	got := readDatagram(t, pc)
	want := "<142>1 2026-12-17T06:00:01.250Z 127.0.0.1 bfgminer - - -  [2026-12-17 06:00:01] Pool 0 alive"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	f.Send("system", 30, "Dec 17 06:00:02 udevd[1]: x")
	if got := readDatagram(t, pc); !strings.HasPrefix(got, "<30>1 ") || !strings.Contains(got, " 127.0.0.1 system - - - Dec 17 06:00:02 udevd[1]: x") {
		t.Errorf("a line with its own priority: %q", got)
	}
	deadline := time.Now().Add(5 * time.Second) // the count is updated just after the write
	for f.Status().Sent < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if st := f.Status(); !st.Enabled || !st.Connected || st.Sent != 2 || st.LastError != "" || st.Target != "127.0.0.1:"+strconv.Itoa(cfg.Port)+" (udp)" {
		t.Errorf("status %+v", st)
	}
}

func TestForwardSharesCanBeLeftOut(t *testing.T) {
	pc, cfg := udpTarget(t)
	f := newTestForwarder(t)
	cfg.Shares = false
	f.Configure(cfg)
	f.Send("miner", -1, " [2026-12-17 06:00:01] Accepted 0df09dd8 BES 5  pool 0 Diff 18/8")
	f.Send("miner", -1, " [2026-12-17 06:00:02] Rejected 0df09dd8 BES 5  pool 0 Diff 18/8")
	if got := readDatagram(t, pc); !strings.Contains(got, "Rejected") {
		t.Errorf("the first line that arrives should be the rejected share: %q", got)
	}
	cfg.Shares = true
	f.Configure(cfg)
	f.Send("miner", -1, " [2026-12-17 06:00:03] Accepted 0df09dd9 BES 5  pool 0 Diff 18/8")
	if got := readDatagram(t, pc); !strings.Contains(got, "Accepted") {
		t.Errorf("with the switch on, shares go out: %q", got)
	}
}

func TestForwardOffSendsNothing(t *testing.T) {
	pc, cfg := udpTarget(t)
	f := newTestForwarder(t)
	f.Send("miner", -1, "before any setting")
	cfg.Enabled = false
	f.Configure(cfg)
	f.Send("miner", -1, "switched off")
	_ = pc.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	if n, _, err := pc.ReadFrom(make([]byte, 100)); err == nil {
		t.Errorf("%d bytes arrived while it is off", n)
	}
	if st := f.Status(); st.Enabled || st.Target != "" || st.Sent != 0 {
		t.Errorf("status %+v", st)
	}
	cfg.Enabled, cfg.Host = true, "  "
	f.Configure(cfg)
	if f.Status().Enabled {
		t.Error("an empty host must not switch it on")
	}
}

func TestForwardTCPSendsLines(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	lines := make(chan string, 4)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	f := newTestForwarder(t)
	f.Configure(ForwardConfig{Enabled: true, Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Proto: "tcp", Shares: true})
	f.Send("proxy", -1, "2026-12-17T06:00:00Z  ERROR translator_sv2: boom")
	f.Send("minenewpeon", -1, "2026/12/17 06:00:01 slot: ok")
	for i, want := range []string{"<147>1 ", "<134>1 "} {
		select {
		case got := <-lines:
			if !strings.HasPrefix(got, want) {
				t.Errorf("line %d: %q, want the start %q", i, got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("line %d did not arrive", i)
		}
	}
}

func TestForwardTCPHostDownAtFirstThenUp(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	port := l.Addr().(*net.TCPAddr).Port
	l.Close() // nobody listens now
	f := newTestForwarder(t)
	f.Configure(ForwardConfig{Enabled: true, Host: "127.0.0.1", Port: port, Proto: "tcp", Shares: true})
	f.Send("minenewpeon", -1, "waits for the host")
	deadline := time.Now().Add(5 * time.Second)
	for f.Status().LastError == "" {
		if time.Now().After(deadline) {
			t.Fatal("no error recorded for a host that is down")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st := f.Status(); st.Connected || st.Sent != 0 {
		t.Errorf("status while down: %+v", st)
	}
	l2, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("the port was taken meanwhile: %v", err)
	}
	defer l2.Close()
	got := make(chan string, 1)
	go func() {
		c, err := l2.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		line, _ := bufio.NewReader(c).ReadString('\n')
		got <- line
	}()
	select {
	case line := <-got:
		if !strings.Contains(line, "waits for the host") {
			t.Errorf("line %q", line)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the waiting line did not arrive after the host came back")
	}
}

func TestForwardQueueIsBounded(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	f := newTestForwarder(t)
	f.Configure(ForwardConfig{Enabled: true, Host: "127.0.0.1", Port: port, Proto: "tcp", Shares: true})
	for i := 0; i < 1200; i++ {
		f.Send("miner", -1, "line "+strconv.Itoa(i))
	}
	f.mu.Lock()
	n, dropped := len(f.q), f.st.Dropped
	newest := f.q[len(f.q)-1].line
	f.mu.Unlock()
	if n > maxQueue || dropped < 700 || newest != "line 1199" {
		t.Errorf("queue %d, dropped %d, newest %q", n, dropped, newest)
	}
}

func TestDefaultPri(t *testing.T) {
	for _, c := range []struct {
		source, line string
		want         int
	}{
		{"minenewpeon", "x", 134}, {"miner", "x", 142}, {"proxy", "x INFO y", 150},
		{"proxy", "t ERROR y", 147}, {"proxy", "t WARN y", 148}, {"kernel", "x", 6}, {"system", "x", 30},
	} {
		if got := defaultPri(c.source, c.line); got != c.want {
			t.Errorf("defaultPri(%q, %q) = %d, want %d", c.source, c.line, got, c.want)
		}
	}
}

func TestSetForwardGetsEveryLineWithItsPriority(t *testing.T) {
	s, _ := testSet(t)
	s.MaxSize = 1 << 20
	type got struct {
		source string
		pri    int
		line   string
	}
	var seen []got
	s.Forward = func(source string, pri int, line string) { seen = append(seen, got{source, pri, line}) }
	miner, kernel := openLog(t, s, "miner"), openLog(t, s, "kernel")
	miner.Write([]byte("one\nsame\nsame\n"))
	kernel.WritePri(4, "[    1.000000] warn")
	want := []got{{"miner", -1, "one"}, {"miner", -1, "same"}, {"kernel", 4, "[    1.000000] warn"}}
	if len(seen) != len(want) {
		t.Fatalf("seen %v", seen)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Errorf("line %d: %v, want %v", i, seen[i], want[i])
		}
	}
}

func TestForwardKeepsSecretsOffTheNetwork(t *testing.T) {
	pc, cfg := udpTarget(t)
	f := newTestForwarder(t)
	f.Configure(cfg)
	f.Send("system", 30, "Dec 17 06:00:01 login: password=hunter2")
	f.Send("miner", -1, " [2026-12-17 06:00:02] API Token: abc")
	for i := 0; i < 2; i++ {
		got := readDatagram(t, pc)
		if strings.Contains(got, "hunter2") || strings.Contains(got, "abc") || !strings.HasSuffix(got, " - - - (line removed)") {
			t.Errorf("datagram %d: %q", i, got)
		}
	}
}

func TestRedact(t *testing.T) {
	in := "ok\nPassword=x\nthe Token is y\nclient_secret=z\nwpa PSK=w\nroot passwd\nende"
	want := "ok\n(line removed)\n(line removed)\n(line removed)\n(line removed)\n(line removed)\nende"
	if got := Redact(in); got != want {
		t.Errorf("got %q", got)
	}
	if RedactLine("fine") != "fine" {
		t.Error("a line without a secret word changed")
	}
}

// The sender is the name from the setting, else the address of this device on the way to the host.
func TestForwardSenderNameIsTheNameOrTheAddress(t *testing.T) {
	pc, cfg := udpTarget(t)
	f := newTestForwarder(t)
	f.Configure(cfg)
	f.Send("miner", -1, "one")
	if got := readDatagram(t, pc); !strings.Contains(got, "Z 127.0.0.1 bfgminer ") {
		t.Errorf("without a name: %q", got)
	}
	cfg.Name = " pi-keller "
	f.Configure(cfg)
	f.Send("miner", -1, "two")
	if got := readDatagram(t, pc); !strings.Contains(got, "Z pi-keller bfgminer ") {
		t.Errorf("with a name: %q", got)
	}
	if senderName("", nil) != "-" {
		t.Error("no connection and no name: the NILVALUE")
	}
}
