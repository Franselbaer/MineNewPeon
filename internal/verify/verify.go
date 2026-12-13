// Package verify checks the signature of SHA256SUMS files (Ed25519) and the checksums of packages.
// The public keys are built in (keys.txt), so checking also works without internet.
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

// ParseKeys reads public keys (base64, 32 bytes) line by line. Comments with # are allowed.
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
			return nil, fmt.Errorf("invalid key in line %d", n)
		}
		keys = append(keys, ed25519.PublicKey(raw))
	}
	return keys, sc.Err()
}

// EmbeddedKeys returns the built-in release keys.
func EmbeddedKeys() ([]ed25519.PublicKey, error) { return ParseKeys(embeddedKeys) }

// Enforced tells whether keys are built in. Without keys the caller must not require the signature
// (transition state until the keys are entered) and must show that clearly.
func Enforced() bool {
	k, err := EmbeddedKeys()
	return err == nil && len(k) > 0
}

// decodeSig accepts the raw 64-byte signature (openssl pkeyutl) or its base64 text.
func decodeSig(sig []byte) ([]byte, error) {
	if len(sig) == ed25519.SignatureSize {
		return sig, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || len(raw) != ed25519.SignatureSize {
		return nil, errors.New("signature has an invalid format")
	}
	return raw, nil
}

// VerifySums checks whether sums (content of SHA256SUMS) was signed by one of the keys.
func VerifySums(sums, sig []byte, keys []ed25519.PublicKey) error {
	if len(keys) == 0 {
		return errors.New("no keys available to verify with")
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
	return errors.New("signature matches no known key")
}

// CheckFile checks whether the SHA-256 sum of data matches the entry name in sums.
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
		return fmt.Errorf("%s is not in SHA256SUMS", name)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != want {
		return fmt.Errorf("checksum of %s does not match", name)
	}
	return nil
}

// CheckSum checks an already computed SHA-256 sum (hexsum) against the entry name in sums.
// Meant for large files that are streamed while loading instead of kept in memory.
func CheckSum(sums []byte, name, hexsum string) error {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			if strings.EqualFold(f[0], hexsum) {
				return nil
			}
			return fmt.Errorf("checksum of %s does not match", name)
		}
	}
	return fmt.Errorf("%s is not in SHA256SUMS", name)
}
