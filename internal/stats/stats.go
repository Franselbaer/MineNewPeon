// Package stats hält Hashraten-Verläufe in Ringpuffern und zeichnet SVG-Graphen.
package stats

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"time"
)

// Tier ist ein Zeitraum mit fester Schrittweite.
type Tier struct {
	Name  string
	Step  time.Duration
	Slots int
}

var Tiers = []Tier{
	{"hour", time.Minute, 60},
	{"day", 5 * time.Minute, 288},
	{"week", 30 * time.Minute, 336},
	{"month", 2 * time.Hour, 360},
	{"year", 24 * time.Hour, 365},
}

type ring struct {
	Vals []float64 `json:"vals"` // NaN als -1 gespeichert
	Last int64     `json:"last"` // Index (Unix/Step) des letzten Slots
	Sum  float64   `json:"sum"`  // laufender, noch nicht abgeschlossener Slot
	N    int       `json:"n"`
}

type Store struct {
	mu    sync.Mutex
	rings map[string]*ring
}

func New() *Store {
	s := &Store{rings: map[string]*ring{}}
	for _, t := range Tiers {
		s.rings[t.Name] = &ring{Vals: make([]float64, t.Slots)}
		for i := range s.rings[t.Name].Vals {
			s.rings[t.Name].Vals[i] = -1
		}
	}
	return s
}

// Add trägt einen Messwert (MH/s) in alle Zeiträume ein.
func (s *Store) Add(now time.Time, mhs float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range Tiers {
		r := s.rings[t.Name]
		idx := now.Unix() / int64(t.Step.Seconds())
		if r.Last == 0 {
			r.Last = idx
		}
		if idx-r.Last >= int64(t.Slots) {
			// The clock jumped far ahead (the Pi has no battery clock and starts on an old date until NTP
			// has synced). Everything stored would fall out of the window anyway: reset in one step
			// instead of closing every slot one by one (over a million of them).
			for i := range r.Vals {
				r.Vals[i] = -1
			}
			r.Sum, r.N, r.Last = 0, 0, idx
		}
		for r.Last < idx { // close the slot, gaps stay empty
			r.flush(t.Slots)
		}
		r.Sum += mhs
		r.N++
	}
}

func (r *ring) flush(slots int) {
	v := -1.0
	if r.N > 0 {
		v = r.Sum / float64(r.N)
	}
	copy(r.Vals, r.Vals[1:])
	r.Vals[slots-1] = v
	r.Sum, r.N = 0, 0
	r.Last++
}

// Series liefert die Werte eines Zeitraums, -1 steht für "keine Messung".
func (s *Store) Series(tier string) []float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rings[tier]
	if !ok {
		return nil
	}
	out := append([]float64(nil), r.Vals...)
	if r.N > 0 { // laufenden Slot ersetzt den letzten Wert
		out[len(out)-1] = r.Sum / float64(r.N)
	}
	return out
}

func (s *Store) Save(path string) error {
	s.mu.Lock()
	b, err := json.Marshal(s.rings)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) Load(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var in map[string]*ring
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range Tiers {
		if r, ok := in[t.Name]; ok && len(r.Vals) == t.Slots {
			s.rings[t.Name] = r
		}
	}
	return nil
}

// SVG zeichnet einen Liniengraphen. Einheit wird nach Größe gewählt (MH/s bis TH/s).
func SVG(title string, vals []float64) string {
	const w, h, l, b, t, r = 460, 220, 56, 24, 28, 12
	max := 0.0
	for _, v := range vals {
		max = math.Max(max, v)
	}
	unit, div := "MH/s", 1.0
	for _, u := range []struct {
		n string
		d float64
	}{{"GH/s", 1e3}, {"TH/s", 1e6}, {"PH/s", 1e9}} {
		if max >= u.d {
			unit, div = u.n, u.d
		}
	}
	top := niceMax(max / div)
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" font-family="sans-serif" font-size="10">`, w, h, w, h)
	fmt.Fprintf(&sb, `<rect width="%d" height="%d" fill="#f7f7f7" stroke="#bbb"/>`, w, h)
	fmt.Fprintf(&sb, `<text x="%d" y="16" text-anchor="middle" font-size="12">%s</text>`, w/2, title)
	for i := 0; i <= 4; i++ {
		y := float64(t) + float64(h-t-b)*float64(i)/4
		fmt.Fprintf(&sb, `<line x1="%d" y1="%.1f" x2="%d" y2="%.1f" stroke="#e0e0e0"/>`, l, y, w-r, y)
		fmt.Fprintf(&sb, `<text x="%d" y="%.1f" text-anchor="end">%.4g</text>`, l-4, y+3, top*float64(4-i)/4)
	}
	fmt.Fprintf(&sb, `<text x="10" y="%d" transform="rotate(-90 10 %d)" text-anchor="middle">%s</text>`, h/2, h/2, unit)
	var pts []string
	flush := func() {
		if len(pts) > 1 {
			fmt.Fprintf(&sb, `<polyline fill="none" stroke="#d00" stroke-width="1.5" points="%s"/>`, strings.Join(pts, " "))
		}
		pts = nil
	}
	n := len(vals)
	for i, v := range vals {
		if v < 0 {
			flush()
			continue
		}
		x := float64(l) + float64(w-l-r)*float64(i)/float64(max2(n-1, 1))
		y := float64(h-b) - float64(h-t-b)*v/div/top
		pts = append(pts, fmt.Sprintf("%.1f,%.1f", x, y))
	}
	flush()
	sb.WriteString(`</svg>`)
	return sb.String()
}

func max2(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func niceMax(v float64) float64 {
	if v <= 0 {
		return 1
	}
	e := math.Pow(10, math.Floor(math.Log10(v)))
	for _, m := range []float64{1, 2, 5, 10} {
		if v <= m*e {
			return m * e
		}
	}
	return 10 * e
}
