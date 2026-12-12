// mockpool: minimaler Stratum-V1-Pool für Tests. Beantwortet subscribe, authorize und
// submit und schickt Schwierigkeit und einen Job, damit Miner den Pool als "Alive" führen.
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

// diff ist die vorgegebene Share-Schwierigkeit, mit kleinen Werten findet auch ein CPU-Thread sofort Shares.
var diff = 1.0

// rejectEvery: jeder N-te eingereichte Share wird abgelehnt (0 = nie), um den Zähler "Rejected" zu prüfen.
var (
	rejectEvery int64
	submits     atomic.Int64
)

func main() {
	addr := flag.String("listen", "127.0.0.1:3333", "Adresse")
	flag.Float64Var(&diff, "diff", 1, "Schwierigkeit, die der Pool vorgibt (klein = Shares sofort)")
	flag.Int64Var(&rejectEvery, "reject-every", 0, "jeden N-ten Share ablehnen (0 = alle annehmen)")
	flag.Parse()
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("mockpool auf %s", *addr)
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
	log.Printf("Verbindung von %s", c.RemoteAddr())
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
		log.Printf("Methode %s", req.Method)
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
			send(map[string]any{"id": req.ID, "error": []any{20, "unbekannt", nil}, "result": nil})
		}
	}
}
