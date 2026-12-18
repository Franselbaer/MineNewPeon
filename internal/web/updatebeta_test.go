package web

import (
	"testing"

	"github.com/Franselbaer/MineNewPeon/internal/update"
)

// The beta switch is saved in the configuration and read by the update manager.
func TestUpdateBetaSwitch(t *testing.T) {
	s, _, h := setup(t)
	if c := do(h, "POST", "/api/update/beta", `{"enabled":true}`, "geheimgeheim", nil).Code; c != 404 {
		t.Fatalf("without update support: %d", c)
	}
	s.Update = &update.Manager{Beta: func() bool { return s.Cfg.Get().UpdateBeta }}
	if c := do(h, "POST", "/api/update/beta", `{"enabled":true}`, "geheimgeheim", nil).Code; c != 200 {
		t.Fatalf("switch on: %d", c)
	}
	if !s.Cfg.Get().UpdateBeta || !s.Update.Beta() {
		t.Fatal("beta not saved")
	}
	if c := do(h, "POST", "/api/update/beta", `{"enabled":false}`, "geheimgeheim", nil).Code; c != 200 || s.Cfg.Get().UpdateBeta {
		t.Fatalf("switch off: %d", c)
	}
	if c := do(h, "POST", "/api/update/beta", `nonsense`, "geheimgeheim", nil).Code; c != 400 {
		t.Fatalf("invalid body: %d", c)
	}
	if c := do(h, "POST", "/api/update/beta", `{"enabled":true}`, "", nil).Code; c != 401 {
		t.Fatalf("without login: %d", c)
	}
}
