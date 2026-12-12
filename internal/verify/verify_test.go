package verify

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func keypair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestSignAndVerify(t *testing.T) {
	pub, priv := keypair(t)
	sums := []byte("abc  paket.tar.gz\n")
	sig := ed25519.Sign(priv, sums)
	if err := VerifySums(sums, sig, []ed25519.PublicKey{pub}); err != nil {
		t.Fatal(err)
	}
	// Signatur als base64-Text
	if err := VerifySums(sums, []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), []ed25519.PublicKey{pub}); err != nil {
		t.Fatal(err)
	}
	// manipulierte Datei
	if VerifySums([]byte("abc  boese.tar.gz\n"), sig, []ed25519.PublicKey{pub}) == nil {
		t.Fatal("manipulierte SHA256SUMS dürfen nicht durchgehen")
	}
}

func TestWrongKeyAndRotation(t *testing.T) {
	pubA, privA := keypair(t)
	pubB, _ := keypair(t)
	sums := []byte("x  y\n")
	sig := ed25519.Sign(privA, sums)
	if VerifySums(sums, sig, []ed25519.PublicKey{pubB}) == nil {
		t.Fatal("falscher Schlüssel darf nicht passen")
	}
	// Rotation: zweiter Schlüssel im Schlüsselbund, der erste passt
	if err := VerifySums(sums, sig, []ed25519.PublicKey{pubB, pubA}); err != nil {
		t.Fatal(err)
	}
	if VerifySums(sums, sig, nil) == nil {
		t.Fatal("ohne Schlüssel muss die Prüfung fehlschlagen")
	}
	if VerifySums(sums, []byte("kurz"), []ed25519.PublicKey{pubA}) == nil {
		t.Fatal("ungültiges Signaturformat")
	}
}

func TestParseKeys(t *testing.T) {
	pub, _ := keypair(t)
	line := base64.StdEncoding.EncodeToString(pub)
	keys, err := ParseKeys("# Kommentar\n\n" + line + "\n")
	if err != nil || len(keys) != 1 || !keys[0].Equal(pub) {
		t.Fatalf("%v %v", keys, err)
	}
	if _, err := ParseKeys("kein-base64!\n"); err == nil {
		t.Fatal("ungültiger Schlüssel muss abgelehnt werden")
	}
	if _, err := ParseKeys(base64.StdEncoding.EncodeToString([]byte("zu kurz"))); err == nil {
		t.Fatal("falsche Länge muss abgelehnt werden")
	}
}

func TestEmbeddedKeysParse(t *testing.T) {
	if _, err := EmbeddedKeys(); err != nil {
		t.Fatal(err)
	}
}

func TestCheckFile(t *testing.T) {
	data := []byte("inhalt")
	s := sha256.Sum256(data)
	sums := []byte(hex.EncodeToString(s[:]) + "  paket.tar.gz\n" + strings.Repeat("0", 64) + "  anderes.tar.gz\n")
	if err := CheckFile(sums, "paket.tar.gz", data); err != nil {
		t.Fatal(err)
	}
	if CheckFile(sums, "anderes.tar.gz", data) == nil {
		t.Fatal("falsche Summe muss auffallen")
	}
	if CheckFile(sums, "fehlt.tar.gz", data) == nil {
		t.Fatal("fehlender Eintrag muss auffallen")
	}
}

func TestCheckSum(t *testing.T) {
	sums := []byte("ABCDEF  paket.tar.gz\n")
	if err := CheckSum(sums, "paket.tar.gz", "abcdef"); err != nil {
		t.Fatal(err)
	}
	if CheckSum(sums, "paket.tar.gz", "abcdee") == nil || CheckSum(sums, "x", "abcdef") == nil {
		t.Fatal("falsche Summe oder fehlender Eintrag muss auffallen")
	}
}
