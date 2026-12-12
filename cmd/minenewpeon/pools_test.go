package main

import (
	"testing"

	"github.com/Franselbaer/MineNewPeon/internal/config"
)

func TestHasEnabledPool(t *testing.T) {
	if hasEnabledPool(config.Config{}) {
		t.Fatal("no active pool may be reported without pools")
	}
	off := config.Config{Pools: []config.Pool{{URL: "stratum+tcp://x:1", Enabled: false}}}
	if hasEnabledPool(off) {
		t.Fatal("a disabled pool does not count")
	}
	on := config.Config{Pools: []config.Pool{{URL: "a"}, {URL: "b", Enabled: true}}}
	if !hasEnabledPool(on) {
		t.Fatal("active pool not recognised")
	}
}
