package main

import (
	"log"
	"os"
	"strings"
	"unicode"
)

// startPasswordFile ist der Standardpfad, an dem man vor dem ersten Start ein Passwort auf der Boot-Partition ablegen kann.
const startPasswordFile = "/boot/firmware/minenewpeon-password"

// defaultPassword ist das öffentlich dokumentierte Standardpasswort. Solange es gilt, sperrt der Server alles
// außer der Passwortänderung (siehe web.Server.guard).
const defaultPassword = "minenewpeon"

// readStartPassword liest ein vorgegebenes Anfangspasswort aus der Datei. Gibt ok=false zurück, wenn die Datei fehlt
// oder das Passwort nicht brauchbar ist (zu kurz, zu lang, Steuerzeichen). Der Inhalt wird nie geloggt.
func readStartPassword(path string) (pw string, ok bool) {
	if path == "" {
		return "", false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("Passwortdatei %s nicht lesbar: %v", path, err)
		}
		return "", false
	}
	pw = strings.TrimRight(string(b), "\r\n")
	if len(pw) < 8 || len(pw) > 200 {
		log.Printf("Passwortdatei %s ignoriert: Länge muss 8 bis 200 Zeichen sein", path)
		return "", false
	}
	for _, r := range pw {
		if unicode.IsControl(r) {
			log.Printf("Passwortdatei %s ignoriert: enthält Steuerzeichen", path)
			return "", false
		}
	}
	return pw, true
}

// removeStartPassword löscht die Datei nach der Übernahme. Gelingt das nicht, wird der Inhalt überschrieben.
func removeStartPassword(path string) {
	if err := os.Remove(path); err == nil {
		return
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		log.Printf("Warnung: Passwortdatei %s konnte weder gelöscht noch geleert werden: %v", path, err)
		return
	}
	log.Printf("Warnung: Passwortdatei %s konnte nicht gelöscht werden, wurde geleert", path)
}
