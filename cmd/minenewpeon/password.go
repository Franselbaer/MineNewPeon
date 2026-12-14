package main

import (
	"log"
	"os"
	"strings"
	"unicode"
)

// startPasswordFile is the default path where a password can be placed on the boot partition before the first start.
const startPasswordFile = "/boot/firmware/minenewpeon-password"

// defaultPassword is the publicly documented default password. As long as it applies, the server blocks everything
// except the password change (see web.Server.guard).
const defaultPassword = "minenewpeon"

// readStartPassword reads a preset initial password from the file. It returns ok=false if the file is missing
// or the password is unusable (too short, too long, control characters). The content is never logged.
func readStartPassword(path string) (pw string, ok bool) {
	if path == "" {
		return "", false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("password file %s not readable: %v", path, err)
		}
		return "", false
	}
	pw = strings.TrimRight(string(b), "\r\n")
	if len(pw) < 8 || len(pw) > 200 {
		log.Printf("password file %s ignored: length must be 8 to 200 characters", path)
		return "", false
	}
	for _, r := range pw {
		if unicode.IsControl(r) {
			log.Printf("password file %s ignored: contains control characters", path)
			return "", false
		}
	}
	return pw, true
}

// removeStartPassword deletes the password file after it was taken over. If that fails, the content is overwritten.
func removeStartPassword(path string) { removeStartFile(path, "password file") }

// removeStartFile deletes a file from the boot partition after it was taken over (kind is used in messages only). If that
// fails, the file is emptied so that the secret it held is gone.
func removeStartFile(path, kind string) {
	if err := os.Remove(path); err == nil {
		return
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		log.Printf("warning: %s %s could neither be deleted nor emptied: %v", kind, path, err)
		return
	}
	log.Printf("warning: %s %s could not be deleted, it was emptied", kind, path)
}
