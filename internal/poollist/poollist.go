// Package poollist enthält die kuratierte Liste von Pools für kleine Miner.
// Die Liste wird einmal im Jahr geprüft (siehe docs/pool-liste.md).
package poollist

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

//go:embed pools.json
var raw []byte

type Endpoint struct {
	URL     string `json:"url"`
	Hinweis string `json:"hinweis"`
}

type Pool struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	Website           string     `json:"website"`
	Typ               string     `json:"typ"` // "solo" oder "shared"
	StratumV1         []Endpoint `json:"stratum_v1"`
	StratumV2         *Endpoint  `json:"stratum_v2"`
	MinDifficulty     string     `json:"min_difficulty"`
	MinDiffWert       float64    `json:"min_diff_wert,omitempty"` // Zahl für die Rechnung, 0 = unbekannt
	DiffAnfrage       string     `json:"diff_anfrage"`
	Auszahlung        string     `json:"auszahlung"`
	Gebuehr           string     `json:"gebuehr"`
	Mindestauszahlung string     `json:"mindestauszahlung"`
	Benutzername      string     `json:"benutzername"`
	Standort          string     `json:"standort"`
	TLS               string     `json:"tls"`
	Hinweise          string     `json:"hinweise"`
	Quellen           []string   `json:"quellen"`
}

type List struct {
	GeprueftAm string `json:"geprueft_am"`
	Pools      []Pool `json:"pools"`
	// Veraltet ist true, wenn die Prüfung länger als ein Jahr zurückliegt.
	Veraltet bool `json:"veraltet"`
}

// Load liest die eingebettete Liste und prüft sie auf Formfehler.
func Load(now time.Time) (List, error) {
	var l List
	if err := json.Unmarshal(raw, &l); err != nil {
		return l, err
	}
	if err := Validate(l); err != nil {
		return l, err
	}
	t, _ := time.Parse("2006-01-02", l.GeprueftAm)
	l.Veraltet = now.Sub(t) > 365*24*time.Hour
	return l, nil
}

var schemes = []string{"stratum+tcp://", "stratum+ssl://", "stratum+tls://", "stratum2+tcp://"}

func okURL(u string) bool {
	for _, s := range schemes {
		if strings.HasPrefix(u, s) {
			rest := u[len(s):]
			return strings.Contains(rest, ":") && !strings.ContainsAny(rest, " \t\r\n\"/")
		}
	}
	return false
}

// Validate prüft Pflichtfelder, URL-Formate und dass jeder Pool Quellen hat.
func Validate(l List) error {
	if _, err := time.Parse("2006-01-02", l.GeprueftAm); err != nil {
		return fmt.Errorf("geprueft_am: %w", err)
	}
	seen := map[string]bool{}
	for _, p := range l.Pools {
		if p.ID == "" || p.Name == "" || seen[p.ID] {
			return fmt.Errorf("Pool %q: ID/Name fehlt oder doppelt", p.ID)
		}
		seen[p.ID] = true
		if p.Typ != "solo" && p.Typ != "shared" {
			return fmt.Errorf("Pool %s: typ muss solo oder shared sein, ist %q", p.ID, p.Typ)
		}
		if len(p.StratumV1) == 0 && p.StratumV2 == nil {
			return fmt.Errorf("Pool %s: kein Endpunkt", p.ID)
		}
		for _, e := range p.StratumV1 {
			if !okURL(e.URL) || strings.HasPrefix(e.URL, "stratum2") {
				return fmt.Errorf("Pool %s: ungültige V1-URL %q", p.ID, e.URL)
			}
		}
		if p.StratumV2 != nil && !strings.HasPrefix(p.StratumV2.URL, "stratum2+tcp://") {
			return fmt.Errorf("Pool %s: ungültige V2-URL %q", p.ID, p.StratumV2.URL)
		}
		if len(p.Quellen) == 0 {
			return fmt.Errorf("Pool %s: keine Quelle", p.ID)
		}
	}
	return nil
}
