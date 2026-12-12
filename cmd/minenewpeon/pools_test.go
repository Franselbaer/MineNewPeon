package main

import (
	"testing"

	"github.com/Franselbaer/MineNewPeon/internal/config"
)

func TestHasEnabledPool(t *testing.T) {
	if hasEnabledPool(config.Config{}) {
		t.Fatal("ohne Pools darf kein aktiver Pool gemeldet werden")
	}
	off := config.Config{Pools: []config.Pool{{URL: "stratum+tcp://x:1", Enabled: false}}}
	if hasEnabledPool(off) {
		t.Fatal("deaktivierter Pool zählt nicht")
	}
	on := config.Config{Pools: []config.Pool{{URL: "a"}, {URL: "b", Enabled: true}}}
	if !hasEnabledPool(on) {
		t.Fatal("aktiver Pool nicht erkannt")
	}
}
