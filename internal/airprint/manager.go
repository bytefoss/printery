package airprint

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/bytefoss/printery/internal/printers"
)

// Manager keeps the network side in step with the printers' AirPrint switches: the port is open
// and printers are announced only while at least one of them is shared.
type Manager struct {
	Printers func(context.Context) ([]printers.Printer, error)
	Gateway  *Gateway
	Adv      Advertiser
	Port     int
	Listen   func(port int) (net.Listener, error) // nil = tcp on all interfaces

	mu     sync.Mutex // held while applying a change
	srv    *http.Server
	adv    *advert
	last   chan struct{} // closed when the newest advert has said goodbye
	closed bool

	// Requests read these while a change is being applied, so they have their own lock.
	state   sync.RWMutex
	ids     map[string]bool
	problem string
}

// advert is one running Advertise call.
type advert struct {
	shares []Share
	stop   context.CancelFunc
}

type portError struct {
	port int
	err  error
}

func (e *portError) Error() string {
	if errors.Is(e.err, syscall.EADDRINUSE) {
		return fmt.Sprintf("port %d is already in use on this host (is CUPS running there?); set CUPS_PORT to a free port", e.port)
	}
	return fmt.Sprintf("can't listen on port %d: %v", e.port, e.err)
}
func (e *portError) Is(target error) bool { return target == printers.ErrSharePort }
func (e *portError) Unwrap() error        { return e.err }

// Sync reads which printers are shared and applies it.
func (m *Manager) Sync(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	err := m.apply(ctx)
	m.setProblem(err)
	return err
}

// Problem says why sharing doesn't work, or "" when it works or is off.
func (m *Manager) Problem() string {
	m.state.RLock()
	defer m.state.RUnlock()
	return m.problem
}

func (m *Manager) setProblem(err error) {
	m.state.Lock()
	defer m.state.Unlock()
	m.problem = ""
	if err != nil {
		m.problem = err.Error()
	}
}

// Shared reports whether the printer is shared right now.
func (m *Manager) Shared(id string) bool {
	m.state.RLock()
	defer m.state.RUnlock()
	return m.ids[id]
}

// Run applies the stored switches, retries every minute while something is wrong, and stops
// sharing when ctx ends.
func (m *Manager) Run(ctx context.Context) {
	if err := m.Sync(ctx); err != nil {
		slog.Error("airprint", "err", err)
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if m.Problem() != "" {
				_ = m.Sync(ctx) // the problem is shown on the Printers page
			}
		case <-ctx.Done():
			m.mu.Lock()
			m.closed = true
			m.stop()
			last := m.last
			m.mu.Unlock()
			if last != nil {
				select {
				case <-last:
				case <-time.After(5 * time.Second): // goodbyes are a courtesy; Docker kills us after 10 s
				}
			}
			return
		}
	}
}

func (m *Manager) apply(ctx context.Context) error {
	ps, err := m.Printers(ctx)
	if err != nil {
		return err
	}
	var shares []Share
	ids := map[string]bool{}
	for _, p := range ps {
		if p.AirPrint {
			shares = append(shares, shareOf(p))
			ids[p.ID] = true
		}
	}
	m.state.Lock()
	m.ids = ids
	m.state.Unlock()
	if len(shares) == 0 {
		m.stop()
		return nil
	}
	if m.srv == nil {
		if err := m.serve(); err != nil {
			return &portError{m.Port, err}
		}
	}
	if m.adv == nil || !slices.Equal(m.adv.shares, shares) {
		m.advertise(shares)
	}
	return nil
}

func (m *Manager) serve() error {
	listen := m.Listen
	if listen == nil {
		listen = func(port int) (net.Listener, error) { return net.Listen("tcp", ":"+strconv.Itoa(port)) }
	}
	ln, err := listen(m.Port)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: m.Gateway, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("airprint: listener stopped", "err", err)
		}
	}()
	m.srv = srv
	slog.Info("sharing printers", "port", m.Port)
	return nil
}

// advertise replaces the running announcement. It doesn't wait for the old one's goodbye, which
// takes a moment per network interface; the new one does, so the two never overlap.
func (m *Manager) advertise(shares []Share) {
	if m.adv != nil {
		m.adv.stop()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &advert{shares, cancel}
	previous, done := m.last, make(chan struct{})
	m.adv, m.last = a, done
	go func() {
		defer close(done)
		defer cancel()
		if previous != nil {
			<-previous
		}
		if ctx.Err() != nil {
			return
		}
		if err := m.Adv.Advertise(ctx, shares, m.Port); err != nil {
			slog.Error("airprint: advertise", "err", err)
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.adv == a { // not replaced meanwhile
				m.adv = nil
				m.setProblem(fmt.Errorf("couldn't announce shared printers on the network: %w", err))
			}
		}
	}()
}

func (m *Manager) stop() {
	if m.adv != nil {
		m.adv.stop()
		m.adv = nil
	}
	if m.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := m.srv.Shutdown(ctx); err != nil {
			m.srv.Close()
		}
		m.srv = nil
		slog.Info("stopped sharing printers")
	}
}
