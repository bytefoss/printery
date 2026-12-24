package cups

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// Supervisor runs cupsd in the foreground and restarts it with backoff if it exits.
type Supervisor struct {
	Cmd    func() *exec.Cmd // builds a fresh command per (re)start
	Socket string
	Log    *slog.Logger
	// OnRestart runs each time a restarted cupsd answers again: a crash loses the queues it had not saved yet.
	OnRestart func(ctx context.Context)

	// test knobs; zero values mean the defaults below
	dial                           func() error
	startTimeout, minBack, maxBack time.Duration
}

func (s *Supervisor) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func orDur(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// Healthy dials the cupsd socket.
func (s *Supervisor) Healthy() error {
	if s.dial != nil {
		return s.dial()
	}
	c, err := net.DialTimeout("unix", s.Socket, 2*time.Second)
	if err != nil {
		return fmt.Errorf("cupsd: %w", err)
	}
	return c.Close()
}

// Start launches cupsd and returns once the socket accepts connections (15 s timeout).
// The supervision loop keeps running until ctx is cancelled.
func (s *Supervisor) Start(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(s.Socket), 0o755); err != nil {
		return err
	}
	_ = os.Remove(s.Socket) // stale socket from a previous run
	loopCtx, cancel := context.WithCancel(ctx)
	context.AfterFunc(ctx, cancel) // loop lives as long as ctx
	done := make(chan struct{})
	go func() { defer close(done); s.loop(loopCtx) }()

	deadline := time.Now().Add(orDur(s.startTimeout, 15*time.Second))
	for {
		if s.Healthy() == nil {
			return nil
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			return fmt.Errorf("cupsd not ready on %s after timeout", s.Socket)
		}
		select {
		case <-ctx.Done():
			cancel()
			<-done
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (s *Supervisor) loop(ctx context.Context) {
	minB, maxB := orDur(s.minBack, time.Second), orDur(s.maxBack, 30*time.Second)
	back := minB
	for first := true; ctx.Err() == nil; first = false {
		cmd := s.Cmd()
		started := time.Now()
		if err := cmd.Start(); err != nil {
			s.logger().Error("cupsd start failed", "err", err)
		} else {
			exited := make(chan error, 1)
			running, stop := context.WithCancel(ctx)
			go func() { exited <- cmd.Wait(); stop() }()
			if !first && s.OnRestart != nil {
				go s.reportRestart(running)
			}
			select {
			case err := <-exited:
				s.logger().Warn("cupsd exited", "err", err)
			case <-ctx.Done():
				if cmd.Process.Signal(syscall.SIGTERM) != nil {
					_ = cmd.Process.Kill()
				}
				<-exited
				return
			}
			if time.Since(started) > 30*time.Second {
				back = minB // it ran healthily for a while
			}
		}
		t := time.NewTimer(back)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		if back *= 2; back > maxB {
			back = maxB
		}
	}
}

// reportRestart calls OnRestart once cupsd answers; ctx ends when that cupsd does.
func (s *Supervisor) reportRestart(ctx context.Context) {
	for s.Healthy() != nil {
		select {
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
	if ctx.Err() == nil {
		s.OnRestart(ctx)
	}
}
