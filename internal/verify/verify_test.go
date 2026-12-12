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
	sums := []byte("abc  package.tar.gz\n")
	sig := ed25519.Sign(priv, sums)
	if err := VerifySums(sums, sig, []ed25519.PublicKey{pub}); err != nil {
		t.Fatal(err)
	}
	// signature as base64 text
	if err := VerifySums(sums, []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), []ed25519.PublicKey{pub}); err != nil {
		t.Fatal(err)
	}
	// manipulated file
	if VerifySums([]byte("abc  evil.tar.gz\n"), sig, []ed25519.PublicKey{pub}) == nil {
		t.Fatal("manipulated SHA256SUMS must not pass")
	}
}

func TestWrongKeyAndRotation(t *testing.T) {
	pubA, privA := keypair(t)
	pubB, _ := keypair(t)
	sums := []byte("x  y\n")
	sig := ed25519.Sign(privA, sums)
	if VerifySums(sums, sig, []ed25519.PublicKey{pubB}) == nil {
		t.Fatal("a wrong key must not match")
	}
	// rotation: second key in the key ring, the first one matches
	if err := VerifySums(sums, sig, []ed25519.PublicKey{pubB, pubA}); err != nil {
		t.Fatal(err)
	}
	if VerifySums(sums, sig, nil) == nil {
		t.Fatal("checking without keys must fail")
	}
	if VerifySums(sums, []byte("kurz"), []ed25519.PublicKey{pubA}) == nil {
		t.Fatal("invalid signature format")
	}
}

func TestParseKeys(t *testing.T) {
	pub, _ := keypair(t)
	line := base64.StdEncoding.EncodeToString(pub)
	keys, err := ParseKeys("# Comment\n\n" + line + "\n")
	if err != nil || len(keys) != 1 || !keys[0].Equal(pub) {
		t.Fatalf("%v %v", keys, err)
	}
	if _, err := ParseKeys("not-base64!\n"); err == nil {
		t.Fatal("an invalid key must be rejected")
	}
	if _, err := ParseKeys(base64.StdEncoding.EncodeToString([]byte("too short"))); err == nil {
		t.Fatal("a wrong length must be rejected")
	}
}

func TestEmbeddedKeysParse(t *testing.T) {
	if _, err := EmbeddedKeys(); err != nil {
		t.Fatal(err)
	}
}

func TestCheckFile(t *testing.T) {
	data := []byte("content")
	s := sha256.Sum256(data)
	sums := []byte(hex.EncodeToString(s[:]) + "  package.tar.gz\n" + strings.Repeat("0", 64) + "  other.tar.gz\n")
	if err := CheckFile(sums, "package.tar.gz", data); err != nil {
		t.Fatal(err)
	}
	if CheckFile(sums, "other.tar.gz", data) == nil {
		t.Fatal("a wrong sum must be noticed")
	}
	if CheckFile(sums, "missing.tar.gz", data) == nil {
		t.Fatal("a missing entry must be noticed")
	}
}

func TestCheckSum(t *testing.T) {
	sums := []byte("ABCDEF  package.tar.gz\n")
	if err := CheckSum(sums, "package.tar.gz", "abcdef"); err != nil {
		t.Fatal(err)
	}
	if CheckSum(sums, "package.tar.gz", "abcdee") == nil || CheckSum(sums, "x", "abcdef") == nil {
		t.Fatal("a wrong sum or missing entry must be noticed")
	}
}
