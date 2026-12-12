package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadStartPassword(t *testing.T) {
	d := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(d, name)
		os.WriteFile(p, []byte(content), 0o600)
		return p
	}
	if pw, ok := readStartPassword(write("a", "geheimes passwort\n")); !ok || pw != "geheimes passwort" {
		t.Fatalf("Zeilenende muss entfernt werden: %q %v", pw, ok)
	}
	if pw, ok := readStartPassword(write("b", "abcdefgh\r\n")); !ok || pw != "abcdefgh" {
		t.Fatalf("CRLF: %q %v", pw, ok)
	}
	for name, c := range map[string]string{"kurz": "abc\n", "leer": "", "steuer": "abcdefgh\x00ij", "lang": string(make([]byte, 201))} {
		if _, ok := readStartPassword(write(name, c)); ok {
			t.Errorf("%s muss abgelehnt werden", name)
		}
	}
	if _, ok := readStartPassword(filepath.Join(d, "gibtsnicht")); ok {
		t.Fatal("fehlende Datei")
	}
	if _, ok := readStartPassword(""); ok {
		t.Fatal("leerer Pfad")
	}
}

func TestRemoveStartPassword(t *testing.T) {
	p := filepath.Join(t.TempDir(), "pw")
	os.WriteFile(p, []byte("abcdefgh"), 0o600)
	removeStartPassword(p)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("Datei muss weg sein: %v", err)
	}
}
