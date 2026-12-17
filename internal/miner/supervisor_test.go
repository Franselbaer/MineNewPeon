package miner

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Start, Restart and Stop must not hang (formerly a deadlock between Start and loop).
func TestSupervisorRestartDoesNotHang(t *testing.T) {
	var s Supervisor
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Start([]string{"sleep", "30"})
		time.Sleep(300 * time.Millisecond)
		if s.Uptime() == 0 {
			t.Error("miner is not running")
		}
		s.Restart()
		time.Sleep(300 * time.Millisecond)
		s.Start([]string{"sleep", "30"})
		s.Stop()
		if s.Uptime() != 0 {
			t.Error("nothing may run after Stop")
		}
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("supervisor hangs")
	}
}

// The default pause must be at least 10 seconds (protection against constant restarts).
func TestRestartPauseDefault(t *testing.T) {
	if restartPause < 10*time.Second {
		t.Fatalf("restartPause %v < 10s", restartPause)
	}
}

// A miner that exits at once is restarted only after the pause, not in a tight loop.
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
		t.Fatalf("%d starts in 1.2 s with a 0.5 s pause, expected 2 to 3", n)
	}
}

// The output of the program and a marker line for every start and exit also go to the sink.
func TestSupervisorWritesToTheSink(t *testing.T) {
	old := restartPause
	restartPause = time.Hour
	defer func() { restartPause = old }()
	var sink syncBuf
	s := Supervisor{Name: "proxy", Sink: &sink}
	s.Start([]string{"sh", "-c", "echo hello; echo oops >&2; exit 3"})
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(sink.String(), "exited: exit status 3") {
		if time.Now().After(deadline) {
			t.Fatalf("sink: %q", sink.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.Stop()
	for _, want := range []string{"--- started (pid ", "hello\n", "oops\n", "--- exited: exit status 3"} {
		if !strings.Contains(sink.String(), want) {
			t.Errorf("sink lacks %q: %q", want, sink.String())
		}
	}
	if out := s.Output(10); !strings.Contains(out, "hello") || !strings.Contains(out, "exited: exit status 3") {
		t.Errorf("Output: %q", out)
	}
}

// syncBuf is a buffer the test can read while the supervisor writes.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }
