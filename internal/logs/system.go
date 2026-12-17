package logs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// SyslogAddr is where the daemon listens for the messages that syslogd forwards (syslogd -R, see the file
// /etc/conf.d/syslog of the image). Loopback only.
const SyslogAddr = "127.0.0.1:5514"

// KmsgPath is the kernel message buffer.
const KmsgPath = "/dev/kmsg"

// syslogTime is the time stamp at the start of a classic syslog message: "Dec 17 06:00:01 ".
var syslogTime = regexp.MustCompile(`^[A-Z][a-z]{2} [ 0-9][0-9] [0-9]{2}:[0-9]{2}:[0-9]{2} `)

// ParseSyslog turns a syslog datagram ("<pri>Dec 17 06:00:01 host tag: text") into one log line. The priority is
// returned (-1 if the datagram has none); a message without a time stamp gets the current time. ok is false for an
// empty message.
func ParseSyslog(b []byte, now time.Time) (pri int, line string, ok bool) {
	s := string(b)
	pri = -1
	if strings.HasPrefix(s, "<") {
		if i := strings.IndexByte(s, '>'); i > 1 && i <= 4 {
			if n, err := strconv.Atoi(s[1:i]); err == nil && n >= 0 && n < 192 {
				pri, s = n, s[i+1:]
			}
		}
	}
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' ' // one message is one line; control characters stay out of the file
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if s == "" {
		return pri, "", false
	}
	if !syslogTime.MatchString(s) {
		s = now.Format("Jan _2 15:04:05") + " " + s
	}
	return pri, s, true
}

// ServeSyslog listens on the UDP address addr until ctx ends and writes every message to l. It returns the address it
// listens on (useful for ":0").
func ServeSyslog(ctx context.Context, addr string, l *Log) (net.Addr, error) {
	pc, err := net.ListenPacket("udp", addr)
	if err != nil {
		return nil, err
	}
	go func() {
		<-ctx.Done()
		_ = pc.Close()
	}()
	go func() {
		buf := make([]byte, 8192)
		for {
			n, _, err := pc.ReadFrom(buf)
			if err != nil {
				if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
					return
				}
				time.Sleep(100 * time.Millisecond)
				continue
			}
			if pri, line, ok := ParseSyslog(buf[:n], time.Now()); ok {
				l.WritePri(pri, line)
			}
		}
	}()
	return pc.LocalAddr(), nil
}

// ParseKmsg turns one record of the kernel message buffer ("pri,seq,usec,flags;message") into its syslog priority and a
// log line in the form of dmesg: "[   54.594574] message". ok is false for a line that is no record.
func ParseKmsg(rec string) (pri int, line string, ok bool) {
	head, msg, found := strings.Cut(strings.TrimRight(rec, "\r\n"), ";")
	if !found {
		return 0, "", false
	}
	f := strings.Split(head, ",")
	if len(f) < 3 {
		return 0, "", false
	}
	pri, err := strconv.Atoi(f[0])
	if err != nil || pri < 0 || pri >= 192 {
		return 0, "", false
	}
	usec, err := strconv.ParseInt(f[2], 10, 64)
	if err != nil || usec < 0 {
		return 0, "", false
	}
	return pri, fmt.Sprintf("[%5d.%06d] %s", usec/1e6, usec%1e6, msg), true
}

// ReadKmsg reads the kernel messages from path (/dev/kmsg) until ctx ends and writes them to l. The buffer holds
// everything since the boot, so the first read brings the messages of the whole boot. With skipHistory the old records are
// skipped: use it when the log already has them (the daemon was restarted).
func ReadKmsg(ctx context.Context, path string, l *Log, skipHistory bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	if skipHistory {
		_, _ = f.Seek(0, io.SeekEnd)
	}
	go func() {
		<-ctx.Done()
		_ = f.Close()
	}()
	go func() {
		// One read returns one record; the buffer must be larger than the biggest record or read fails with EINVAL.
		buf := make([]byte, 16384)
		for {
			n, err := f.Read(buf)
			for _, rec := range strings.Split(string(buf[:n]), "\n") {
				if strings.HasPrefix(rec, " ") {
					continue // continuation lines carry key=value details
				}
				if pri, line, ok := ParseKmsg(rec); ok {
					l.WritePri(pri, line)
				}
			}
			switch {
			case err == nil, errors.Is(err, syscall.EPIPE): // EPIPE: records were overwritten before we read them
			case ctx.Err() != nil, errors.Is(err, io.EOF), errors.Is(err, os.ErrClosed):
				return
			default:
				log.Printf("logs: kernel messages: %v", err)
				return
			}
		}
	}()
	return nil
}

// DevLog is the socket of the system logger.
var DevLog = "/dev/log"

// Notify sends one line to the system logger (daemon.info). The line takes the way of every other system message:
// syslogd, the listener of the daemon, system.log and the remote syslog host. So it shows that this way works, also on a
// device where no other program writes to the system log. It is best effort: without a system logger nothing happens.
func Notify(msg string) {
	c, err := net.DialTimeout("unixgram", DevLog, time.Second)
	if err != nil {
		return
	}
	defer c.Close()
	_ = c.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = fmt.Fprintf(c, "<30>minenewpeon: %s", strings.NewReplacer("\n", " ", "\r", " ").Replace(msg))
}
