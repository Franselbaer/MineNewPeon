package web

import "testing"

func TestAuthCache(t *testing.T) {
	h, err := HashPassword("geheim-123")
	if err != nil {
		t.Fatal(err)
	}
	var c authCache
	if c.check(h, "falsch") {
		t.Fatal("falsches Passwort akzeptiert")
	}
	if !c.check(h, "geheim-123") || !c.check(h, "geheim-123") {
		t.Fatal("richtiges Passwort abgelehnt")
	}
	// anderer gespeicherter Hash (Passwort geändert): alter Eintrag gilt nicht mehr
	h2, _ := HashPassword("neu-456-xyz")
	if c.check(h2, "geheim-123") {
		t.Fatal("Eintrag überlebt Passwortwechsel")
	}
	for i := 0; i < 40; i++ {
		c.check(h2, "neu-456-xyz")
	}
	if len(c.ok) > 16 {
		t.Fatalf("Zwischenspeicher wächst: %d", len(c.ok))
	}
}
