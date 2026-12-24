package cups

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// TestHelperProcess is re-exec'd as a fake cupsd: HELPER_MODE=exit exits at once, "sleep" runs until killed.
func TestHelperProcess(t *testing.T) {
	switch os.Getenv("HELPER_MODE") {
	case "exit":
		os.Exit(1)
	case "sleep":
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

func fakeCmd(mode string, starts *atomic.Int32) func() *exec.Cmd {
	return func() *exec.Cmd {
		starts.Add(1)
		c := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
		c.Env = append(os.Environ(), "HELPER_MODE="+mode)
		return c
	}
}

func testSup(t *testing.T, mode string, starts *atomic.Int32) *Supervisor {
	return &Supervisor{
		Cmd:          fakeCmd(mode, starts),
		Socket:       filepath.Join(t.TempDir(), "run", "cups.sock"),
		startTimeout: 300 * time.Millisecond,
		minBack:      10 * time.Millisecond,
		maxBack:      40 * time.Millisecond,
	}
}

func TestSupervisorRestartsExitedProcess(t *testing.T) {
	var starts atomic.Int32
	s := testSup(t, "exit", &starts)
	s.startTimeout = 5 * time.Second
	s.dial = func() error { // ready only once cupsd has been restarted twice
		if starts.Load() >= 3 {
			return nil
		}
		return errors.New("not ready")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if starts.Load() < 3 {
		t.Fatalf("starts = %d, want >= 3", starts.Load())
	}
}

func TestSupervisorStartTimeout(t *testing.T) {
	var starts atomic.Int32
	s := testSup(t, "sleep", &starts)
	s.dial = func() error { return errors.New("never ready") }
	t0 := time.Now()
	if err := s.Start(context.Background()); err == nil {
		t.Fatal("want timeout error")
	}
	if d := time.Since(t0); d < 250*time.Millisecond || d > 5*time.Second {
		t.Fatalf("timeout took %v", d)
	}
	if starts.Load() != 1 {
		t.Fatalf("starts = %d, want 1", starts.Load())
	}
}

func TestSupervisorStopsOnContextCancel(t *testing.T) {
	var starts atomic.Int32
	s := testSup(t, "sleep", &starts)
	s.dial = func() error { return nil }
	ctx, cancel := context.WithCancel(context.Background())
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	cancel()
	time.Sleep(200 * time.Millisecond)
	if n := starts.Load(); n != 1 {
		t.Fatalf("starts = %d after cancel, want 1 (no restart)", n)
	}
}

func TestSupervisorReportsRestartOnceHealthy(t *testing.T) {
	var starts atomic.Int32
	s := testSup(t, "sleep", &starts)
	s.startTimeout = 5 * time.Second
	life, crash := context.WithCancel(context.Background()) // ends only the first process
	defer crash()
	build := s.Cmd
	s.Cmd = func() *exec.Cmd {
		c := build()
		if starts.Load() > 1 {
			return c
		}
		first := exec.CommandContext(life, c.Path, c.Args[1:]...)
		first.Env = c.Env
		return first
	}
	var up atomic.Bool
	up.Store(true)
	s.dial = func() error {
		if up.Load() {
			return nil
		}
		return errors.New("not ready")
	}
	restarted := make(chan struct{}, 5)
	s.OnRestart = func(context.Context) { restarted <- struct{}{} }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-restarted:
		t.Fatal("the first start is not a restart")
	case <-time.After(100 * time.Millisecond):
	}
	up.Store(false)
	crash()
	select {
	case <-restarted:
		t.Fatal("reported before cupsd answered")
	case <-time.After(300 * time.Millisecond):
	}
	up.Store(true)
	select {
	case <-restarted:
	case <-time.After(5 * time.Second):
		t.Fatal("restart not reported")
	}
}
