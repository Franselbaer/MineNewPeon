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
		t.Fatalf("password not removed: %q", got)
	}
}

func TestDiagnosticsSections(t *testing.T) {
	s := Diagnostics("/does/not/exist")
	if len(s) < 6 {
		t.Fatalf("too few sections: %d", len(s))
	}
	for _, x := range s {
		if x.Title == "" {
			t.Fatal("section without a title")
		}
	}
}
