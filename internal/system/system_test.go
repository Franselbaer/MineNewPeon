package system

import "testing"

func TestParseMeminfo(t *testing.T) {
	total, avail := parseMeminfo("MemTotal:     177744 kB\nMemFree:       50000 kB\nMemAvailable:  113900 kB\nBuffers:        3900 kB\n")
	if total != 177744*1024 || avail != 113900*1024 {
		t.Fatalf("%d %d", total, avail)
	}
	if total, avail := parseMeminfo("nonsense\nMemTotal: x kB\n"); total != 0 || avail != 0 {
		t.Fatalf("garbage: %d %d", total, avail)
	}
}
