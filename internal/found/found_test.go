package found

import (
	"path/filepath"
	"testing"
	"time"
)

func TestObserveAcrossMinerRestarts(t *testing.T) {
	p := filepath.Join(t.TempDir(), "blocks.json")
	tr := Load(p)
	clock := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	tr.now = func() time.Time { return clock }

	if r := tr.Observe(0); r.Total != 0 || !r.LastAt.IsZero() {
		t.Fatalf("start: %+v", r)
	}
	if r := tr.Observe(1); r.Total != 1 || !r.LastAt.Equal(clock) {
		t.Fatalf("first block: %+v", r)
	}
	clock = clock.Add(time.Hour)
	if r := tr.Observe(1); r.Total != 1 || r.LastAt.Equal(clock) {
		t.Fatalf("no new block must keep the time: %+v", r)
	}
	// The miner restarted: its counter starts at 0 again, the total stays.
	if r := tr.Observe(0); r.Total != 1 {
		t.Fatalf("restart: %+v", r)
	}
	// A block found after the restart counts on top.
	if r := tr.Observe(1); r.Total != 2 || !r.LastAt.Equal(clock) {
		t.Fatalf("block after restart: %+v", r)
	}
	// Survives a restart of the daemon.
	tr2 := Load(p)
	if r := tr2.Observe(1); r.Total != 2 {
		t.Fatalf("reload: %+v", r)
	}
	if r := tr2.Observe(3); r.Total != 4 {
		t.Fatalf("two at once: %+v", r)
	}
}

func TestNilTrackerAndBadFile(t *testing.T) {
	var tr *Tracker
	if r := tr.Observe(5); r.Total != 0 {
		t.Fatalf("nil: %+v", r)
	}
	if r := Load(filepath.Join(t.TempDir(), "none.json")).Observe(-3); r.Total != 0 {
		t.Fatalf("negative: %+v", r)
	}
}
