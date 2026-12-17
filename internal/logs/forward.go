package logs

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// maxQueue is how many lines wait for the remote host. If it is down, the oldest lines are dropped, so the memory
	// stays small.
	maxQueue = 500
	// dialTimeout and writeTimeout limit one connection attempt and one write.
	dialTimeout  = 5 * time.Second
	writeTimeout = 5 * time.Second
	// maxBackoff is the longest pause between two connection attempts.
	maxBackoff = 30 * time.Second
)

// ForwardConfig is the setting of the remote syslog host.
type ForwardConfig struct {
	Enabled bool
	// Host is a name or an address; Port defaults to 514; Proto is "udp" (default) or "tcp".
	Host  string
	Port  int
	Proto string
	// Shares: also send the lines of the miner for accepted shares. They show that the miner is alive, but they are most
	// of what the miner prints.
	Shares bool
	// Name is the HOSTNAME field of the messages. Empty: the IP address of this device on the way to the host.
	Name string
}

// ForwardStatus is what the web interface shows about the remote syslog host.
type ForwardStatus struct {
	Enabled bool
	// Target is "host:port (udp)" (empty while off).
	Target string
	// Connected is true after a line was sent and until the next error (always true for UDP once a line went out).
	Connected bool
	Sent      uint64
	// Dropped counts lines that were thrown away because the host did not take them fast enough or was not reachable.
	Dropped   uint64
	LastSent  time.Time
	LastError string
}

type fwdMsg struct {
	seq    uint64
	t      time.Time
	pri    int
	source string
	line   string
}

// Forwarder sends log lines to a remote syslog host (RFC 5424; UDP one datagram per line, TCP one line per message).
// Send never blocks: the lines wait in a short queue for a goroutine that connects and writes.
type Forwarder struct {
	now      func() time.Time
	dial     func(network, addr string, timeout time.Duration) (net.Conn, error)

	mu     sync.Mutex
	cfg    ForwardConfig
	gen    int
	q      []fwdMsg
	seq    uint64
	st     ForwardStatus
	closed bool

	wake chan struct{} // a line is waiting, or the setting changed
	cfgc chan struct{} // the setting changed: ends a pause after a failed connection
	done chan struct{}
}

// NewForwarder starts a forwarder that is switched off until Configure turns it on.
func NewForwarder() *Forwarder {
	f := &Forwarder{
		now:      time.Now,
		dial:     net.DialTimeout,
		wake:     make(chan struct{}, 1),
		cfgc:     make(chan struct{}, 1),
		done:     make(chan struct{}),
	}
	go f.run()
	return f
}

// Close stops the forwarder. Lines that are waiting are lost.
func (f *Forwarder) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		close(f.done)
	}
}

// Configure applies a new setting at once. Lines that waited for the old target are dropped.
func (f *Forwarder) Configure(c ForwardConfig) {
	if c.Port == 0 {
		c.Port = 514
	}
	if c.Proto != "tcp" {
		c.Proto = "udp"
	}
	c.Host = strings.TrimSpace(c.Host)
	c.Name = strings.TrimSpace(c.Name)
	f.mu.Lock()
	f.cfg = c
	f.gen++
	f.q = nil
	f.st.Enabled = c.Enabled && c.Host != ""
	f.st.Connected, f.st.LastError = false, ""
	f.st.Target = ""
	if f.st.Enabled {
		f.st.Target = fmt.Sprintf("%s (%s)", net.JoinHostPort(c.Host, strconv.Itoa(c.Port)), c.Proto)
	}
	f.mu.Unlock()
	select {
	case f.cfgc <- struct{}{}:
	default:
	}
	f.kick()
}

func (f *Forwarder) kick() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// Status returns the state of the forwarding.
func (f *Forwarder) Status() ForwardStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}

// Send queues one line of the log named source (see Set.Forward). pri is the syslog priority it came with, -1 for none.
func (f *Forwarder) Send(source string, pri int, line string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.st.Enabled {
		return
	}
	if !f.cfg.Shares && source == "miner" && strings.Contains(line, "] Accepted ") {
		return
	}
	if pri < 0 || pri >= 192 {
		pri = defaultPri(source, line)
	}
	line = RedactLine(line) // what a program prints may carry a secret; it does not leave the device
	f.seq++
	f.q = append(f.q, fwdMsg{seq: f.seq, t: f.now(), pri: pri, source: source, line: line})
	if over := len(f.q) - maxQueue; over > 0 {
		f.q = append([]fwdMsg(nil), f.q[over:]...)
		f.st.Dropped += uint64(over)
	}
	f.kick()
}

// defaultPri is the priority of a line that came without one: a facility (local0 to local2) per program, and for the
// proxy the level of its own log lines.
func defaultPri(source, line string) int {
	switch source {
	case "minenewpeon":
		return 16*8 + 6
	case "miner":
		return 17*8 + 6
	case "proxy":
		switch {
		case strings.Contains(line, " ERROR "):
			return 18*8 + 3
		case strings.Contains(line, " WARN "):
			return 18*8 + 4
		}
		return 18*8 + 6
	case "kernel":
		return 6 // kern.info
	}
	return 3*8 + 6 // daemon.info
}

// appName is the APP-NAME field: the program that wrote the line.
func appName(source string) string {
	switch source {
	case "miner":
		return "bfgminer"
	case "proxy":
		return "translator_sv2"
	}
	return source
}

// format5424 builds the message "<pri>1 time host app - - - text". host identifies the device.
func format5424(m fwdMsg, host string) string {
	return fmt.Sprintf("<%d>1 %s %s %s - - - %s", m.pri, m.t.UTC().Format("2006-01-02T15:04:05.000Z"), host, appName(m.source), m.line)
}

// senderName is the HOSTNAME field: the name from the setting, else the address of this device on the way to the syslog
// host (RFC 5424: the name of the device, else its IP address). With several devices this tells them apart.
func senderName(name string, c net.Conn) string {
	if name != "" {
		return name
	}
	if c != nil {
		if h, _, err := net.SplitHostPort(c.LocalAddr().String()); err == nil && h != "" {
			if i := strings.IndexByte(h, '%'); i >= 0 {
				h = h[:i] // no zone of a link-local address
			}
			return h
		}
	}
	return "-"
}

func (f *Forwarder) run() {
	var conn net.Conn
	var connGen, seenGen int
	backoff := time.Second
	closeConn := func() {
		if conn != nil {
			_ = conn.Close()
			conn = nil
		}
	}
	defer closeConn()
	for {
		select {
		case <-f.wake:
		case <-f.done:
			return
		}
		for {
			f.mu.Lock()
			cfg, gen := f.cfg, f.gen
			if gen != seenGen { // a new setting: try at once
				seenGen, backoff = gen, time.Second
			}
			enabled := f.st.Enabled
			var m fwdMsg
			have := enabled && len(f.q) > 0
			if have {
				m = f.q[0]
			}
			f.mu.Unlock()
			if !have {
				if !enabled || (conn != nil && connGen != gen) {
					closeConn()
				}
				break
			}
			if conn != nil && connGen != gen {
				closeConn()
			}
			if conn == nil {
				c, err := f.dial(cfg.Proto, net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), dialTimeout)
				if err != nil {
					f.fail(gen, err)
					if !f.pause(backoff) {
						return
					}
					backoff = min(backoff*2, maxBackoff)
					continue
				}
				conn, connGen = c, gen
			}
			msg := format5424(m, senderName(cfg.Name, conn))
			if cfg.Proto == "tcp" {
				msg += "\n"
			}
			_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
			if _, err := conn.Write([]byte(msg)); err != nil {
				closeConn()
				f.fail(gen, err)
				if !f.pause(backoff) {
					return
				}
				backoff = min(backoff*2, maxBackoff)
				continue
			}
			backoff = time.Second
			f.sent(gen, m.seq)
		}
	}
}

// pause waits for the backoff time. It ends early when the setting changes (false: the forwarder was closed). New lines
// do not end it: with the host down, every line would otherwise start a connection attempt.
func (f *Forwarder) pause(d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-f.cfgc:
		return true
	case <-f.done:
		return false
	}
}

// fail records an error, unless the setting changed meanwhile.
func (f *Forwarder) fail(gen int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if gen == f.gen {
		f.st.Connected, f.st.LastError = false, err.Error()
	}
}

// sent removes the line that went out and counts it, unless the setting changed meanwhile.
func (f *Forwarder) sent(gen int, seq uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if gen != f.gen {
		return
	}
	if len(f.q) > 0 && f.q[0].seq == seq {
		f.q = f.q[1:]
	}
	f.st.Sent++
	f.st.Connected, f.st.LastError, f.st.LastSent = true, "", f.now()
}
