package stats

import (
	"strings"
	"testing"
	"time"
)

func TestAddAndSeries(t *testing.T) {
	s := New()
	base := time.Unix(1_800_000_000, 0)
	for i := 0; i < 5; i++ {
		s.Add(base.Add(time.Duration(i)*time.Minute), 100)
	}
	h := s.Series("hour")
	if len(h) != 60 {
		t.Fatalf("Länge %d", len(h))
	}
	if h[59] != 100 {
		t.Fatalf("letzter Wert %v", h[59])
	}
	if h[0] != -1 {
		t.Fatalf("leerer Slot sollte -1 sein, ist %v", h[0])
	}
}

func TestSaveLoad(t *testing.T) {
	s := New()
	s.Add(time.Unix(1_800_000_000, 0), 42)
	p := t.TempDir() + "/s.json"
	if err := s.Save(p); err != nil {
		t.Fatal(err)
	}
	n := New()
	if err := n.Load(p); err != nil {
		t.Fatal(err)
	}
	if n.Series("hour")[59] != 42 {
		t.Fatal("Wert nicht wiederhergestellt")
	}
}

func TestSVG(t *testing.T) {
	out := SVG("Last Hour", []float64{-1, 1000, 2000, 3000})
	if !strings.HasPrefix(out, "<svg") || !strings.Contains(out, "GH/s") || !strings.Contains(out, "polyline") {
		t.Fatalf("unerwartet: %s", out)
	}
	if strings.Contains(SVG("x", nil), "NaN") {
		t.Fatal("NaN in leerem Graphen")
	}
}

func TestClockJumpIsCheap(t *testing.T) {
	s := New()
	start := time.Now()
	// the clock starts on an old date, then NTP sets it 2.7 years ahead
	s.Add(time.Date(2024, 4, 8, 6, 8, 0, 0, time.UTC), 100)
	s.Add(time.Date(2026, 12, 12, 20, 0, 0, 0, time.UTC), 200)
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("clock jump took %v", d)
	}
	for _, tier := range Tiers {
		v := s.Series(tier.Name)
		if len(v) != tier.Slots || v[len(v)-1] != 200 {
			t.Fatalf("%s: last value %v", tier.Name, v[len(v)-1])
		}
		for _, x := range v[:len(v)-1] {
			if x != -1 {
				t.Fatalf("%s: old data must be gone, found %v", tier.Name, x)
			}
		}
	}
}
