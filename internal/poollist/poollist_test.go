package poollist

import (
	"testing"
	"time"
)

func TestEmbeddedListValid(t *testing.T) {
	l, err := Load(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if l.GeprueftAm == "" {
		t.Fatal("review date missing")
	}
}

func TestValidateRejects(t *testing.T) {
	good := List{GeprueftAm: "2026-12-12", Pools: []Pool{{ID: "a", Name: "A", Typ: "solo", StratumV1: []Endpoint{{URL: "stratum+tcp://h:3333"}}, Quellen: []string{"https://x"}}}}
	if err := Validate(good); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(l *List){
		"typ missing":       func(l *List) { l.Pools[0].Typ = "" },
		"typ unknown":       func(l *List) { l.Pools[0].Typ = "pplns" },
		"without source":    func(l *List) { l.Pools[0].Quellen = nil },
		"duplicate ID":      func(l *List) { l.Pools = append(l.Pools, l.Pools[0]) },
		"V1 with scheme v2": func(l *List) { l.Pools[0].StratumV1[0].URL = "stratum2+tcp://h:1" },
		"URL without port":  func(l *List) { l.Pools[0].StratumV1[0].URL = "stratum+tcp://host" },
		"whitespace":        func(l *List) { l.Pools[0].StratumV1[0].URL = "stratum+tcp://h:1 x" },
	}
	for name, mut := range cases {
		l := good
		l.Pools = append([]Pool(nil), good.Pools...)
		l.Pools[0].StratumV1 = append([]Endpoint(nil), good.Pools[0].StratumV1...)
		mut(&l)
		if Validate(l) == nil {
			t.Errorf("%s: error expected", name)
		}
	}
}

func TestVeraltet(t *testing.T) {
	l, err := Load(time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || !l.Veraltet {
		t.Fatalf("after more than a year the list must count as outdated: %v %v", l.Veraltet, err)
	}
}
