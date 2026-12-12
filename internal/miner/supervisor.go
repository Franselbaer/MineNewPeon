package miner

import (
	"context"
	"log"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// restartPause ist die Mindestpause zwischen Ende und Neustart des Miners. Sie schützt kleine Geräte vor
// Dauerlast bei Fehlern und gibt frisch eingesteckten USB-Geräten Zeit, sich bereit zu machen.
var restartPause = 10 * time.Second

// Supervisor startet den Miner als Kindprozess und startet ihn nach einem Absturz neu.
type Supervisor struct {
	// op serialisiert Start, Stop und Restart. mu schützt nur den Zustand und wird nie
	// gehalten, während auf das Ende des Kindprozesses gewartet wird (sonst Deadlock mit loop).
	op      sync.Mutex
	mu      sync.Mutex
	argv    []string
	env     []string
	cancel  context.CancelFunc
	done    chan struct{}
	started time.Time
	running bool
	out     lineBuf
}

// Start startet den Miner. env ergänzt die Umgebung (z. B. LD_LIBRARY_PATH).
func (s *Supervisor) Start(argv []string, env ...string) {
	s.op.Lock()
	defer s.op.Unlock()
	s.stop()
	if len(argv) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.mu.Lock()
	s.cancel, s.done, s.argv, s.env = cancel, done, argv, env
	s.mu.Unlock()
	go s.loop(ctx, argv, env, done)
}

func (s *Supervisor) loop(ctx context.Context, argv, env []string, done chan struct{}) {
	defer close(done)
	for ctx.Err() == nil {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = append(os.Environ(), env...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		// keep the miner's own messages (pool connection, device scan, errors) for the diagnostics page
		cmd.Stdout, cmd.Stderr = &s.out, &s.out
		if err := cmd.Start(); err != nil {
			log.Printf("miner: Start fehlgeschlagen: %v", err)
		} else {
			s.mu.Lock()
			s.started, s.running = time.Now(), true
			s.mu.Unlock()
			exited := make(chan error, 1)
			go func() { exited <- cmd.Wait() }()
			select {
			case err := <-exited:
				log.Printf("miner: beendet: %v", err)
			case <-ctx.Done():
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
				select {
				case <-exited:
				case <-time.After(5 * time.Second):
					_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
					<-exited
				}
			}
			s.mu.Lock()
			s.running = false
			s.mu.Unlock()
		}
		select {
		case <-ctx.Done():
		case <-time.After(restartPause):
		}
	}
}

// stop beendet den laufenden Miner und wartet auf das Ende der Schleife. Aufrufer halten s.op.
func (s *Supervisor) stop() {
	s.mu.Lock()
	cancel, done := s.cancel, s.done
	s.cancel, s.done = nil, nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (s *Supervisor) Stop() {
	s.op.Lock()
	defer s.op.Unlock()
	s.stop()
}

// Restart startet mit den zuletzt übergebenen Argumenten neu.
func (s *Supervisor) Restart() {
	s.mu.Lock()
	argv, env := s.argv, s.env
	s.mu.Unlock()
	s.Start(argv, env...)
}

func (s *Supervisor) Uptime() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return 0
	}
	return time.Since(s.started)
}

// Output returns the last n lines the miner printed (stdout and stderr), oldest first.
func (s *Supervisor) Output(n int) string { return s.out.Last(n) }
