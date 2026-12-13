package cgminerapi

import (
	"context"
	"net"
	"testing"
)

func fake(t *testing.T, reply string) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 256)
			c.Read(buf)
			c.Write([]byte(reply + "\x00"))
			c.Close()
		}
	}()
	return l.Addr().String()
}

func TestCall(t *testing.T) {
	addr := fake(t, `{"STATUS":[{"STATUS":"S"}],"SUMMARY":[{"MHS av":12.5,"Accepted":3}],"id":1}`)
	r, err := Client{Addr: addr}.Call(context.Background(), "summary")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := Rows(r, "SUMMARY")
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows %v %v", rows, err)
	}
	if Float(rows[0], "MHS av") != 12.5 || Float(rows[0], "Accepted") != 3 {
		t.Fatalf("wrong values: %v", rows[0])
	}
}

func TestCallEmpty(t *testing.T) {
	if _, err := (Client{Addr: fake(t, "")}).Call(context.Background(), "summary"); err == nil {
		t.Fatal("an empty answer must be an error")
	}
}
