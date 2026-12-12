package miner

import (
	"strings"
	"sync"
)

const (
	keepLines  = 300 // lines kept
	maxLineLen = 400 // longer lines are cut
)

// lineBuf is a small ring of the last lines written to it. It is an io.Writer.
type lineBuf struct {
	mu      sync.Mutex
	lines   []string
	partial string
}

func (b *lineBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data := b.partial + string(p)
	parts := strings.Split(data, "\n")
	b.partial = parts[len(parts)-1]
	if len(b.partial) > maxLineLen*4 { // no newline for a long time: do not grow without limit
		b.partial = b.partial[len(b.partial)-maxLineLen:]
	}
	for _, l := range parts[:len(parts)-1] {
		l = strings.TrimRight(l, "\r")
		if l == "" {
			continue
		}
		if len(l) > maxLineLen {
			l = l[:maxLineLen] + "..."
		}
		// The miner prints some messages on stdout and on stderr: show two identical lines in a row once.
		if n := len(b.lines); n > 0 && b.lines[n-1] == l {
			continue
		}
		b.lines = append(b.lines, l)
	}
	if over := len(b.lines) - keepLines; over > 0 {
		b.lines = append([]string(nil), b.lines[over:]...)
	}
	return len(p), nil
}

// Last returns the last n lines joined by newlines.
func (b *lineBuf) Last(n int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	l := b.lines
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, "\n")
}
