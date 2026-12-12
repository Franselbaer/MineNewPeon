package system

import (
	"context"
	"net"
	"strings"
	"testing"
)

func TestProbePool(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no local listener")
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	out := strings.Join(ProbePool(context.Background(), "stratum+tcp://127.0.0.1:"+port), "\n")
	if !strings.Contains(out, "connect ok") || !strings.Contains(out, "IPv4 127.0.0.1") {
		t.Fatalf("probe output: %s", out)
	}
	l.Close()
	out = strings.Join(ProbePool(context.Background(), "stratum+tcp://127.0.0.1:"+port), "\n")
	if !strings.Contains(out, "connect failed") {
		t.Fatalf("closed port must fail: %s", out)
	}
	if out := ProbePool(context.Background(), "::bad"); len(out) != 1 {
		t.Fatalf("bad address: %v", out)
	}
}
