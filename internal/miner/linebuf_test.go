package miner

import (
	"fmt"
	"strings"
	"testing"
)

func TestLineBuf(t *testing.T) {
	var d lineBuf
	d.Write([]byte("same\nsame\nother\nsame\n"))
	if got := d.Last(10); got != "same\nother\nsame" {
		t.Fatalf("identical neighbours must collapse: %q", got)
	}
	var b lineBuf
	b.Write([]byte("first\nsec"))
	b.Write([]byte("ond\r\n\nthird\n"))
	if got := b.Last(10); got != "first\nsecond\nthird" {
		t.Fatalf("got %q", got)
	}
	if got := b.Last(2); got != "second\nthird" {
		t.Fatalf("last two: %q", got)
	}
	for i := 0; i < keepLines+50; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	all := strings.Split(b.Last(10000), "\n")
	if len(all) != keepLines || all[len(all)-1] != fmt.Sprintf("line %d", keepLines+49) {
		t.Fatalf("ring: %d lines, last %q", len(all), all[len(all)-1])
	}
	b.Write([]byte(strings.Repeat("x", maxLineLen*2) + "\n"))
	if l := b.Last(1); len(l) != maxLineLen+3 {
		t.Fatalf("long line not cut: %d", len(l))
	}
}
