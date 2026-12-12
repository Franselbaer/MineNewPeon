// mockpool: minimal Stratum V1 pool for tests. Answers subscribe, authorize and
// submit and sends a difficulty and a job, so miners list the pool as "Alive".
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"sync/atomic"
)

// diff is the preset share difficulty; with small values even a CPU thread finds shares at once.
var diff = 1.0

// rejectEvery: every Nth submitted share is rejected (0 = never), to check the "Rejected" counter.
var (
	rejectEvery int64
	submits     atomic.Int64
)

func main() {
	addr := flag.String("listen", "127.0.0.1:3333", "address")
	flag.Float64Var(&diff, "diff", 1, "difficulty the pool sets (small = shares at once)")
	flag.Int64Var(&rejectEvery, "reject-every", 0, "reject every Nth share (0 = accept all)")
	flag.Parse()
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("mockpool on %s", *addr)
	for {
		c, err := l.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go serve(c)
	}
}

func serve(c net.Conn) {
	defer c.Close()
	log.Printf("connection from %s", c.RemoteAddr())
	sc := bufio.NewScanner(c)
	send := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(c, "%s\n", b)
	}
	for sc.Scan() {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil {
			continue
		}
		log.Printf("method %s", req.Method)
		switch req.Method {
		case "mining.subscribe":
			send(map[string]any{"id": req.ID, "error": nil, "result": []any{
				[]any{[]any{"mining.set_difficulty", "1"}, []any{"mining.notify", "1"}}, "08000002", 4}})
		case "mining.authorize":
			send(map[string]any{"id": req.ID, "error": nil, "result": true})
			send(map[string]any{"id": nil, "method": "mining.set_difficulty", "params": []any{diff}})
			send(map[string]any{"id": nil, "method": "mining.notify", "params": []any{
				"1", "0000000000000000000000000000000000000000000000000000000000000000",
				"01000000010000000000000000000000000000000000000000000000000000000000000000ffffffff",
				"ffffffff0100f2052a01000000434104", []any{}, "20000000", "1d00ffff", "5b000000", true}})
		case "mining.submit":
			if n := submits.Add(1); rejectEvery > 0 && n%rejectEvery == 0 {
				send(map[string]any{"id": req.ID, "error": []any{23, "Low difficulty share", nil}, "result": nil})
			} else {
				send(map[string]any{"id": req.ID, "error": nil, "result": true})
			}
		default:
			send(map[string]any{"id": req.ID, "error": []any{20, "unknown", nil}, "result": nil})
		}
	}
}
