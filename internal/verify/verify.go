// Package verify prüft die Signatur von SHA256SUMS-Dateien (Ed25519) und die Prüfsummen von Paketen.
// Die öffentlichen Schlüssel sind fest eingebaut (keys.txt), damit auch ohne Internet geprüft werden kann.
package verify

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

//go:embed keys.txt
var embeddedKeys string

// ParseKeys liest öffentliche Schlüssel (base64, 32 Byte) zeilenweise. Kommentare mit # sind erlaubt.
func ParseKeys(text string) ([]ed25519.PublicKey, error) {
	var keys []ed25519.PublicKey
	sc := bufio.NewScanner(strings.NewReader(text))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(line)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("Schlüssel in Zeile %d ungültig", n)
		}
		keys = append(keys, ed25519.PublicKey(raw))
	}
	return keys, sc.Err()
}

// EmbeddedKeys liefert die fest eingebauten Release-Schlüssel.
func EmbeddedKeys() ([]ed25519.PublicKey, error) { return ParseKeys(embeddedKeys) }

// Enforced sagt, ob Schlüssel eingebaut sind. Ohne Schlüssel darf der Aufrufer die Signatur nicht verlangen
// (Übergangszustand, bis die Schlüssel eingetragen sind) und muss das deutlich anzeigen.
func Enforced() bool {
	k, err := EmbeddedKeys()
	return err == nil && len(k) > 0
}

// decodeSig akzeptiert die rohe 64-Byte-Signatur (openssl pkeyutl) oder deren base64-Text.
func decodeSig(sig []byte) ([]byte, error) {
	if len(sig) == ed25519.SignatureSize {
		return sig, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(raw) != ed25519.SignatureSize {
		return nil, errors.New("Signatur hat ein ungültiges Format")
	}
	return raw, nil
}

// VerifySums prüft, ob sums (Inhalt von SHA256SUMS) von einem der Schlüssel signiert wurde.
func VerifySums(sums, sig []byte, keys []ed25519.PublicKey) error {
	if len(keys) == 0 {
		return errors.New("keine Schlüssel zum Prüfen vorhanden")
	}
	raw, err := decodeSig(sig)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if ed25519.Verify(k, sums, raw) {
			return nil
		}
	}
	return errors.New("Signatur passt zu keinem bekannten Schlüssel")
}

// CheckFile prüft, ob die SHA-256-Summe von data zum Eintrag name in sums passt.
func CheckFile(sums []byte, name string, data []byte) error {
	want := ""
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = strings.ToLower(f[0])
			break
		}
	}
	if want == "" {
		return fmt.Errorf("%s steht nicht in SHA256SUMS", name)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != want {
		return fmt.Errorf("Prüfsumme von %s stimmt nicht", name)
	}
	return nil
}

// CheckSum prüft eine bereits berechnete SHA-256-Summe (hexsum) gegen den Eintrag name in sums.
// Gedacht für große Dateien, die beim Laden gestreamt statt im Speicher gehalten werden.
func CheckSum(sums []byte, name, hexsum string) error {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			if strings.EqualFold(f[0], hexsum) {
				return nil
			}
			return fmt.Errorf("Prüfsumme von %s stimmt nicht", name)
		}
	}
	return fmt.Errorf("%s steht nicht in SHA256SUMS", name)
}
