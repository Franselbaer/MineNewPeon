package web

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

const iterations = 200000

// HashPassword liefert "pbkdf2-sha256$iter$salt$hash".
func HashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	h, err := pbkdf2.Key(sha256.New, pw, salt, iterations, 32)
	if err != nil {
		return "", err
	}
	e := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations, e.EncodeToString(salt), e.EncodeToString(h)), nil
}

func checkPassword(stored, pw string) bool {
	p := strings.Split(stored, "$")
	if len(p) != 4 || p[0] != "pbkdf2-sha256" {
		return false
	}
	it, err := strconv.Atoi(p[1])
	if err != nil || it < 1000 || it > 5000000 {
		return false
	}
	e := base64.RawStdEncoding
	salt, err1 := e.DecodeString(p[2])
	want, err2 := e.DecodeString(p[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, it, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// authCache merkt sich bereits geprüfte Anmeldungen. PBKDF2 mit 200000 Runden kostet auf einem Pi 1 mehrere
// Sekunden; ohne Zwischenspeicher würde jede Anfrage (Seite, Skript, Bild, Statusabfrage) so lange dauern.
// Der Schlüssel ist ein SHA-256 über gespeicherten Hash und eingegebenes Passwort: ändert sich das Passwort,
// passt kein alter Eintrag mehr. Nur im Speicher, höchstens 16 Einträge.
type authCache struct {
	mu sync.Mutex
	ok map[[32]byte]struct{}
}

func (c *authCache) check(stored, pw string) bool {
	key := sha256.Sum256([]byte(stored + "\x00" + pw))
	c.mu.Lock()
	_, hit := c.ok[key]
	c.mu.Unlock()
	if hit {
		return true
	}
	if !checkPassword(stored, pw) {
		return false
	}
	c.mu.Lock()
	if c.ok == nil || len(c.ok) >= 16 {
		c.ok = map[[32]byte]struct{}{}
	}
	c.ok[key] = struct{}{}
	c.mu.Unlock()
	return true
}
