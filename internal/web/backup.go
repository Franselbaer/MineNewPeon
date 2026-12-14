package web

import (
	"io"
	"net/http"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/backup"
	"github.com/Franselbaer/MineNewPeon/internal/config"
)

// exportBackup sends the settings as a file to download. The file holds pool logins and the password hash, so it is
// never cached. While the default password applies the API is closed (see defaultGate), so nothing is handed out then.
func (s *Server) exportBackup(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	b, err := backup.Export(s.Cfg.Get(), s.Version, now)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="minenewpeon-backup-`+now.Format("20060102")+`.json"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

// restoreBackup replaces the settings with the content of an uploaded backup file and restarts the miner with them. It
// works while the default password still applies (first setup of a new image); a password hash in the file then becomes the
// password, so the next request has to sign in with the password of the old system.
func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, backup.MaxSize+1))
	if err != nil {
		http.Error(w, "backup file is too large or unreadable", http.StatusBadRequest)
		return
	}
	in, err := backup.Parse(b)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.Cfg.Update(func(c *config.Config) { backup.Apply(c, in, false) }); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := s.RT.Apply(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "password_restored": in.PasswordHash != ""})
}
