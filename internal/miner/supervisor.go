package miner

import (
	"context"
	"log"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Supervisor startet den Miner als Kindprozess und startet ihn nach einem Absturz neu.
type Supervisor struct {
	mu      sync.Mutex
	argv    []string
	cancel  context.CancelFunc
	done    chan struct{}
	started time.Time
	running bool
}

func (s *Supervisor) Start(argv []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
	if len(argv) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.cancel, s.done, s.argv = cancel, done, argv
	go s.loop(ctx, argv, done)
}

func (s *Supervisor) loop(ctx context.Context, argv []string, done chan struct{}) {
	defer close(done)
	for ctx.Err() == nil {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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
		case <-time.After(3 * time.Second):
		}
	}
}

func (s *Supervisor) stopLocked() {
	if s.cancel != nil {
		s.cancel()
		<-s.done
		s.cancel, s.done = nil, nil
	}
}

func (s *Supervisor) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
}

// Restart startet mit den zuletzt übergebenen Argumenten neu.
func (s *Supervisor) Restart() {
	s.mu.Lock()
	argv := s.argv
	s.mu.Unlock()
	s.Start(argv)
}

func (s *Supervisor) Uptime() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return 0
	}
	return time.Since(s.started)
}
