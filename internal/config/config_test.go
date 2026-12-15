package config

import "testing"

func TestValidPoolURL(t *testing.T) {
	const key = "9auqWEzQDVyd2oe1JVGFLMLHZtCo2FFqZwtKA5gd9xbuEu7PH72"
	for _, u := range []string{
		"stratum+tcp://pool.example:3333", "stratum+ssl://pool.example:3334", "stratum+tls://pool.example:3334",
		"http://pool.example:80", "https://pool.example",
		"stratum2+tcp://v2.example:3336/" + key, "stratum2+tcp://v2.example/" + key,
	} {
		if !ValidPoolURL(u) {
			t.Errorf("%q rejected", u)
		}
	}
	for _, u := range []string{
		"", "ftp://x", "stratum+tcp://", "stratum+tcp://a b", "stratum+tcp://a\"b",
		"stratum2+tcp://v2.example:3336", "stratum2+tcp://v2.example:3336/short", "stratum2+tcp://", "stratum2+tcp://v2.example/" + key + "x/y",
	} {
		if ValidPoolURL(u) {
			t.Errorf("%q accepted", u)
		}
	}
}
