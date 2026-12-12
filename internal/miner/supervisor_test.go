package miner

import (
	"testing"
	"time"
)

// Start, Restart und Stop dürfen nicht hängen (früher Deadlock zwischen Start und loop).
func TestSupervisorRestartDoesNotHang(t *testing.T) {
	var s Supervisor
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Start([]string{"sleep", "30"})
		time.Sleep(300 * time.Millisecond)
		if s.Uptime() == 0 {
			t.Error("Miner läuft nicht")
		}
		s.Restart()
		time.Sleep(300 * time.Millisecond)
		s.Start([]string{"sleep", "30"})
		s.Stop()
		if s.Uptime() != 0 {
			t.Error("nach Stop darf nichts laufen")
		}
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Supervisor hängt")
	}
}
