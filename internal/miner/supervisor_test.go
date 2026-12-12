package miner

import (
	"os"
	"path/filepath"
	"strings"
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

// Die Standardpause muss mindestens 10 Sekunden betragen (Schutz vor Dauerrestarts).
func TestRestartPauseDefault(t *testing.T) {
	if restartPause < 10*time.Second {
		t.Fatalf("restartPause %v < 10s", restartPause)
	}
}

// Ein sofort endender Miner wird nur nach der Pause neu gestartet, nicht in einer engen Schleife.
func TestSupervisorRespectsPause(t *testing.T) {
	old := restartPause
	restartPause = 500 * time.Millisecond
	defer func() { restartPause = old }()
	f := filepath.Join(t.TempDir(), "starts")
	var s Supervisor
	s.Start([]string{"sh", "-c", "echo x >> " + f})
	time.Sleep(1200 * time.Millisecond)
	s.Stop()
	b, _ := os.ReadFile(f)
	n := strings.Count(string(b), "x")
	if n < 2 || n > 3 {
		t.Fatalf("%d Starts in 1,2 s bei 0,5 s Pause, erwartet 2 bis 3", n)
	}
}
