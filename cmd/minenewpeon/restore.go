package main

import (
	"log"
	"os"

	"github.com/Franselbaer/MineNewPeon/internal/backup"
	"github.com/Franselbaer/MineNewPeon/internal/config"
)

// importStartBackup restores a backup file that was placed on the boot partition before the first start (next to the
// password file); as it needs access to the card it is trusted and also restores the miner arguments. It reports whether the settings were taken over. An unusable file is left in place and ignored, so the
// normal first start still happens. After a successful import the file is deleted, because it holds pool logins.
func importStartBackup(store *config.Store, path string) bool {
	if path == "" {
		return false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("backup file %s not readable: %v", path, err)
		}
		return false
	}
	in, err := backup.Parse(b)
	if err != nil {
		log.Printf("backup file %s ignored: %v", path, err)
		return false
	}
	if err := store.Update(func(c *config.Config) { backup.Apply(c, in, true) }); err != nil {
		log.Printf("backup file %s could not be applied: %v", path, err)
		return false
	}
	removeStartFile(path, "backup file")
	return true
}
