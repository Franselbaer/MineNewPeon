package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/backup"
	"github.com/Franselbaer/MineNewPeon/internal/config"
)

func newStore(t *testing.T) *config.Store {
	t.Helper()
	st, err := config.Load(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestImportStartBackup(t *testing.T) {
	src := config.Defaults()
	src.Pools = []config.Pool{{URL: "stratum+tcp://pool.example:3333", User: "u", Pass: "x", Enabled: true}}
	src.PasswordHash = "pbkdf2-sha256$1000$c2FsdA$aGFzaA"
	src.Timezone = "Europe/Berlin"
	b, err := backup.Export(src, "v0.1.12", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "minenewpeon-backup.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	st := newStore(t)
	if !importStartBackup(st, path) {
		t.Fatal("valid backup must be imported")
	}
	got := st.Get()
	if len(got.Pools) != 1 || got.Pools[0].Pass != "x" || got.PasswordHash != src.PasswordHash || got.PasswordDefault {
		t.Fatalf("settings not restored: %+v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("the backup file holds secrets and must be removed after the import")
	}
}

func TestImportStartBackupIgnoresBadFiles(t *testing.T) {
	d := t.TempDir()
	st := newStore(t)
	if importStartBackup(st, filepath.Join(d, "missing.json")) || importStartBackup(st, "") {
		t.Fatal("missing file or empty path")
	}
	bad := filepath.Join(d, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"format":"other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if importStartBackup(st, bad) {
		t.Fatal("foreign file must be ignored")
	}
	if _, err := os.Stat(bad); err != nil {
		t.Fatal("an ignored file must stay in place")
	}
	if st.Get().PasswordHash != "" {
		t.Fatal("nothing must be applied")
	}
}
