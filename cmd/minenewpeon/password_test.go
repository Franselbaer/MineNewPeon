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
	if pw, ok := readStartPassword(write("a", "secret password\n")); !ok || pw != "secret password" {
		t.Fatalf("the line ending must be removed: %q %v", pw, ok)
	}
	if pw, ok := readStartPassword(write("b", "abcdefgh\r\n")); !ok || pw != "abcdefgh" {
		t.Fatalf("CRLF: %q %v", pw, ok)
	}
	for name, c := range map[string]string{"short": "abc\n", "empty": "", "control": "abcdefgh\x00ij", "long": string(make([]byte, 201))} {
		if _, ok := readStartPassword(write(name, c)); ok {
			t.Errorf("%s must be rejected", name)
		}
	}
	if _, ok := readStartPassword(filepath.Join(d, "doesnotexist")); ok {
		t.Fatal("missing file")
	}
	if _, ok := readStartPassword(""); ok {
		t.Fatal("empty path")
	}
}

func TestRemoveStartPassword(t *testing.T) {
	p := filepath.Join(t.TempDir(), "pw")
	os.WriteFile(p, []byte("abcdefgh"), 0o600)
	removeStartPassword(p)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("the file must be gone: %v", err)
	}
}
