// Package found counts the blocks the miner has found, across restarts of the miner and of the device.
//
// The miner's own counter ("Found Blocks" in its summary) starts at 0 with every start of the miner. The tracker turns it
// into a total that is kept on the data partition: it adds the growth of the miner's counter and treats a smaller value
// as a restart of the miner.
package found

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Tracker keeps the total number of found blocks and the time of the last one.
type Tracker struct {
	path string
	now  func() time.Time

	mu    sync.Mutex
	state state
}

type state struct {
	Total  int64     `json:"total"`
	Seen   int64     `json:"seen"` // the miner's counter at the last observation
	LastAt time.Time `json:"last_at,omitzero"`
}

// Result is what a caller shows.
type Result struct {
	Total  int64
	LastAt time.Time // zero if no block was found yet
}

// Load reads the tracker from path (a missing or unreadable file starts at 0).
func Load(path string) *Tracker {
	t := &Tracker{path: path, now: time.Now}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &t.state)
	}
	return t
}

// Observe takes the miner's current counter and returns the total. A value below the previous one means the miner was
// restarted, so the counting starts again from the new value. A new block is saved at once.
func (t *Tracker) Observe(current int64) Result {
	if t == nil {
		return Result{}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if current < 0 {
		current = 0
	}
	prev := t.state.Seen
	if current < prev {
		prev = 0
	}
	changed := current != t.state.Seen
	if current > prev {
		t.state.Total += current - prev
		t.state.LastAt = t.now().UTC().Truncate(time.Second)
	}
	t.state.Seen = current
	if changed {
		t.save()
	}
	return Result{Total: t.state.Total, LastAt: t.state.LastAt}
}

// save writes the state atomically; an error is ignored (the counter keeps working in memory).
func (t *Tracker) save() {
	b, err := json.Marshal(t.state)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0o755); err != nil {
		return
	}
	tmp := t.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, t.path)
}
