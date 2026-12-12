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

// restartPause is the minimum pause between the end and the restart of the miner. It protects small devices from
// constant load on errors and gives freshly plugged USB devices time to get ready.
var restartPause = 10 * time.Second

// Supervisor starts the miner as a child process and restarts it after a crash.
type Supervisor struct {
	// op serialises Start, Stop and Restart. mu protects only the state and is never
	// held while waiting for the child process to end (otherwise a deadlock with loop).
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

// Start starts the miner. env adds to the environment (e.g. LD_LIBRARY_PATH).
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
			log.Printf("miner: start failed: %v", err)
		} else {
			s.mu.Lock()
			s.started, s.running = time.Now(), true
			s.mu.Unlock()
			exited := make(chan error, 1)
			go func() { exited <- cmd.Wait() }()
			select {
			case err := <-exited:
				log.Printf("miner: exited: %v", err)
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

// stop ends the running miner and waits for the loop to end. Callers hold s.op.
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

// Restart restarts with the arguments passed last.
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
