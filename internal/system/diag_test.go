package system

import (
	"strings"
	"testing"
)

func TestTailRedact(t *testing.T) {
	in := "a\nb\nc\nd\n"
	if got := tail(in, 2); got != "c\nd" {
		t.Fatalf("tail: %q", got)
	}
	if got := redact("ok\nPassword=geheim\nende"); strings.Contains(got, "geheim") {
		t.Fatalf("Passwort nicht entfernt: %q", got)
	}
}

func TestDiagnosticsSections(t *testing.T) {
	s := Diagnostics("/gibt/es/nicht")
	if len(s) < 6 {
		t.Fatalf("zu wenige Abschnitte: %d", len(s))
	}
	for _, x := range s {
		if x.Title == "" {
			t.Fatal("Abschnitt ohne Titel")
		}
	}
}
