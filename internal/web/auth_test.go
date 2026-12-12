package web

import "testing"

func TestAuthCache(t *testing.T) {
	h, err := HashPassword("geheim-123")
	if err != nil {
		t.Fatal(err)
	}
	var c authCache
	if c.check(h, "wrong") {
		t.Fatal("wrong password accepted")
	}
	if !c.check(h, "geheim-123") || !c.check(h, "geheim-123") {
		t.Fatal("right password rejected")
	}
	// other stored hash (password changed): the old entry no longer applies
	h2, _ := HashPassword("new-456-xyz")
	if c.check(h2, "geheim-123") {
		t.Fatal("entry survives a password change")
	}
	for i := 0; i < 40; i++ {
		c.check(h2, "new-456-xyz")
	}
	if len(c.ok) > 16 {
		t.Fatalf("cache grows: %d", len(c.ok))
	}
}
