// Package logs writes the logs of the daemon and of the programs it supervises to files below /var/log.
//
// /var/log lives in RAM (the system is diskless), so nothing may grow without limit. Every log is one file that is
// rotated when it reaches MaxSize or is MaxAge old: the file is compressed (gzip) and kept as name.log.1.gz, older
// generations move up to name.log.<Keep>.gz and the oldest one is deleted. All logs of a Set together may not exceed
// TotalCap: when they do, the oldest compressed files go first.
package logs

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// MaxSize is the size at which a log file is rotated.
	MaxSize = 1 << 20
	// MaxAge is the age at which a log file with content is rotated.
	MaxAge = 24 * time.Hour
	// Keep is the number of rotated (compressed) generations that are kept.
	Keep = 5
	// TotalCap is the most all files of a Set may use together. A little more than 5 logs of 1 MB plus their generations.
	TotalCap = 8 << 20

	// maxLine is the longest line that is written; longer lines are cut.
	maxLine = 2000
	// tailBytes is how much of the end of a file Tail reads.
	tailBytes = 256 << 10
	// maxUnpacked limits what Tail reads from a compressed generation.
	maxUnpacked = 8 << 20
)

// Dir is the directory of the logs.
var Dir = "/var/log"

// Set is a group of logs in one directory. They share the total cap.
type Set struct {
	Dir      string
	MaxSize  int64
	MaxAge   time.Duration
	Keep     int
	TotalCap int64

	// Forward, if set, gets every line that is written to a log: the name of the log, the syslog priority the line came
	// with (-1: none) and the line. It must not block. Set it before the first Open.
	Forward func(source string, pri int, line string)

	now func() time.Time
	// mu serialises the rotation of all logs of the set and the check of the total cap.
	mu    sync.Mutex
	names []string
}

// NewSet returns a set for dir with the default limits.
func NewSet(dir string) *Set {
	return &Set{Dir: dir, MaxSize: MaxSize, MaxAge: MaxAge, Keep: Keep, TotalCap: TotalCap, now: time.Now}
}

// Log is one log file. It is an io.Writer: it takes any chunks and writes whole lines.
type Log struct {
	set  *Set
	name string

	mu      sync.Mutex
	f       *os.File
	size    int64
	born    time.Time // when the current file was started
	partial []byte    // the beginning of a line that is not complete yet
	prev    string    // the last line written: an immediate repeat is dropped
}

// Open opens (and creates) the log name.log in the directory of the set.
func (s *Set) Open(name string) (*Log, error) {
	if name == "" || strings.ContainsAny(name, "/.") {
		return nil, fmt.Errorf("invalid log name %q", name)
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return nil, err
	}
	l := &Log{set: s, name: name}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.openFile(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.names = append(s.names, name)
	s.mu.Unlock()
	return l, nil
}

// path is the file of the log name.
func (s *Set) path(name string) string { return filepath.Join(s.Dir, name+".log") }

// Last returns the last n lines of the log name, joined by newlines (see Tail).
func (s *Set) Last(name string, n int) string { return Tail(s.path(name), n) }

func (l *Log) openFile() error {
	f, err := os.OpenFile(l.set.path(l.name), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o640)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	l.f, l.size, l.born = f, st.Size(), l.set.now()
	return nil
}

// Write takes the bytes, cuts them into lines and appends every complete line to the file. It never fails because of
// the file: a log that cannot be written must not stop the program that writes it.
func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.partial = append(l.partial, p...)
	for {
		i := bytes.IndexByte(l.partial, '\n')
		if i < 0 {
			break
		}
		rec := strings.TrimRight(string(l.partial[:i]), "\r")
		l.partial = l.partial[i+1:]
		if RedactLine(rec) != rec {
			l.writeLine(-1, rec) // a secret word: keep the record in one piece, so that the redaction removes all of it
			continue
		}
		for _, part := range strings.Split(rec, "\r") { // the miner redraws its status line with a carriage return
			l.writeLine(-1, part)
		}
	}
	if len(l.partial) > 4*maxLine { // no newline for a long time: write what there is, do not grow without limit
		l.writeLine(-1, string(l.partial))
		l.partial = nil
	} else if len(l.partial) > 0 {
		l.partial = append([]byte(nil), l.partial...) // do not hold on to the old buffer
	} else {
		l.partial = nil
	}
	return len(p), nil
}

// WritePri writes one line that came with a syslog priority (system and kernel messages). Write has no priority.
func (l *Log) WritePri(pri int, line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.writeLine(pri, strings.TrimRight(line, "\r\n"))
}

func (l *Log) writeLine(pri int, line string) {
	if t := strings.TrimSpace(line); t == "" || t == l.prev {
		return // empty lines are of no use; the miner prints some messages on stdout and stderr: write them once
	} else {
		l.prev = t
	}
	if len(line) > maxLine {
		line = strings.ToValidUTF8(line[:maxLine], "") + "..."
	}
	b := []byte(line + "\n")
	now := l.set.now()
	if l.size == 0 {
		l.born = now // the age counts from the first line, not from the time the empty file was opened
	}
	if l.f != nil && l.size > 0 && (l.size+int64(len(b)) > l.set.MaxSize || now.Sub(l.born) >= l.set.MaxAge) {
		l.rotate()
	}
	if l.f == nil {
		if err := l.openFile(); err != nil {
			return
		}
	}
	if fw := l.set.Forward; fw != nil {
		fw(l.name, pri, line)
	}
	n, err := l.f.Write(b)
	l.size += int64(n)
	if err != nil { // for example no space left: try again at the next line with a fresh file descriptor
		_ = l.f.Close()
		l.f = nil
	}
}

// rotate compresses the current file into the first generation and starts a new file. The caller holds l.mu.
func (l *Log) rotate() {
	l.set.mu.Lock()
	defer l.set.mu.Unlock()
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
	l.set.shift(l.name)
	l.set.trim()
	_ = l.openFile()
}

// shift moves the generations of the log up by one and compresses the current file into name.log.1.gz.
// The current file is removed in any case, so a failing compression cannot make the log grow without limit.
func (s *Set) shift(name string) {
	base := s.path(name)
	_ = os.Remove(fmt.Sprintf("%s.%d.gz", base, s.Keep))
	for i := s.Keep - 1; i >= 1; i-- {
		_ = os.Rename(fmt.Sprintf("%s.%d.gz", base, i), fmt.Sprintf("%s.%d.gz", base, i+1))
	}
	_ = gzipFile(base, base+".1.gz")
	_ = os.Remove(base)
}

// gzipFile compresses src into dst (through a temporary file, so dst is never half written).
func gzipFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	zw, _ := gzip.NewWriterLevel(out, gzip.BestSpeed) // gentle on the small CPU; log text packs well anyway
	_, err = io.Copy(zw, in)
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

type fileInfo struct {
	path string
	size int64
	mod  time.Time
	gz   bool
}

// files lists the files of all logs of the set.
func (s *Set) files() []fileInfo {
	var out []fileInfo
	ents, _ := os.ReadDir(s.Dir)
	for _, name := range s.names {
		base := name + ".log"
		for _, e := range ents {
			n := e.Name()
			gz := strings.HasPrefix(n, base+".") && strings.HasSuffix(n, ".gz")
			if n != base && !gz {
				continue
			}
			st, err := e.Info()
			if err != nil {
				continue
			}
			out = append(out, fileInfo{filepath.Join(s.Dir, n), st.Size(), st.ModTime(), gz})
		}
	}
	return out
}

// trim deletes the oldest compressed files while all files of the set together exceed the total cap. Current files stay.
// The caller holds s.mu.
func (s *Set) trim() {
	fs := s.files()
	var total int64
	for _, f := range fs {
		total += f.size
	}
	if total <= s.TotalCap {
		return
	}
	var gz []fileInfo
	for _, f := range fs {
		if f.gz {
			gz = append(gz, f)
		}
	}
	sort.Slice(gz, func(i, j int) bool { return gz[i].mod.Before(gz[j].mod) })
	for _, f := range gz {
		if total <= s.TotalCap {
			return
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

// Tail returns the last n lines of the log file at path, joined by newlines. If the file has fewer lines (for example
// right after a rotation), the lines before come from the newest compressed generation. A missing file gives "".
func Tail(path string, n int) string {
	lines := fileTail(path, n)
	if len(lines) < n {
		if older := gzTail(path+".1.gz", n-len(lines)); len(older) > 0 {
			lines = append(older, lines...)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// fileTail reads the last lines from the end of a file (at most tailBytes).
func fileTail(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	off := st.Size() - tailBytes
	if off < 0 {
		off = 0
	}
	buf := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil && err != io.EOF {
		return nil
	}
	return lastLines(string(buf), n, off > 0)
}

// gzTail reads the last lines of a compressed generation.
func gzTail(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(zr, maxUnpacked))
	if len(b) > tailBytes {
		b = b[len(b)-tailBytes:]
		return lastLines(string(b), n, true)
	}
	return lastLines(string(b), n, false)
}

// lastLines returns the last n lines of s. cut says the text begins in the middle of a line: that piece is dropped.
func lastLines(s string, n int, cut bool) []string {
	if cut {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
	}
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	l := strings.Split(s, "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return l
}

// secretWords mark a line that may carry a secret.
var secretWords = []string{"password", "passwd", "secret", "token", "psk"}

// Redact replaces every line that mentions a password, a secret, a token or a pre-shared key by "(line removed)".
// The diagnostics page and the remote syslog use it, so a secret that a program prints does not leave the device.
func Redact(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = RedactLine(l)
	}
	return strings.Join(lines, "\n")
}

// RedactLine is Redact for one line.
func RedactLine(l string) string {
	low := strings.ToLower(l)
	for _, w := range secretWords {
		if strings.Contains(low, w) {
			return "(line removed)"
		}
	}
	return l
}
