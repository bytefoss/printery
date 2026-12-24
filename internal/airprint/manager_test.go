package airprint

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/printers"
)

type fakeAdv struct {
	mu            sync.Mutex
	started, over [][]Share
	err           error
}

func (f *fakeAdv) Advertise(ctx context.Context, shares []Share, _ int) error {
	f.mu.Lock()
	f.started = append(f.started, shares)
	err := f.err
	f.mu.Unlock()
	if err != nil {
		return err
	}
	<-ctx.Done()
	f.mu.Lock()
	f.over = append(f.over, shares)
	f.mu.Unlock()
	return nil
}

// names returns what each Advertise call announced, and how many calls have ended.
func (f *fakeAdv) names() (out []string, over int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.started {
		var n []string
		for _, sh := range s {
			n = append(n, sh.Name)
		}
		out = append(out, strings.Join(n, ","))
	}
	return out, len(f.over)
}

type rig struct {
	m      *Manager
	adv    *fakeAdv
	list   []printers.Printer
	addr   string
	opened int
	lisErr error
}

func newRig(t *testing.T) *rig {
	r := &rig{adv: &fakeAdv{}, list: []printers.Printer{{ID: shared, Name: "Office"}, {ID: unshared, Name: "Private"}}}
	r.m = &Manager{
		Printers: func(context.Context) ([]printers.Printer, error) { return slices.Clone(r.list), nil },
		Gateway:  &Gateway{Jobs: &fakeJobs{}, Backend: &fakeCups{}, Allowed: func(a netip.Addr) bool { return LocalAddr(a, nil) }},
		Adv:      r.adv, Port: 631,
		Listen: func(int) (net.Listener, error) {
			if r.lisErr != nil {
				return nil, r.lisErr
			}
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err == nil {
				r.addr = ln.Addr().String()
				r.opened++
			}
			return ln, err
		},
	}
	r.m.Gateway.Shared = r.m.Shared
	t.Cleanup(func() {
		r.list = nil
		_ = r.m.Sync(context.Background())
	})
	return r
}

func eventually(t *testing.T, f func() bool) {
	t.Helper()
	require.Eventually(t, f, 3*time.Second, 5*time.Millisecond)
}

func (r *rig) status(t *testing.T, id string) int {
	t.Helper()
	resp, err := http.Post("http://"+r.addr+"/printers/"+id, "application/ipp",
		strings.NewReader(string(newMsg(opGetPrinterAttrs).op().val(0x45, "printer-uri", uri(id)).end(""))))
	require.NoError(t, err)
	resp.Body.Close()
	return resp.StatusCode
}

func TestManagerListensOnlyWhenShared(t *testing.T) {
	r, ctx := newRig(t), context.Background()
	require.NoError(t, r.m.Sync(ctx))
	require.Zero(t, r.opened)
	require.False(t, r.m.Shared(shared))

	r.list[0].AirPrint = true
	require.NoError(t, r.m.Sync(ctx))
	require.Equal(t, 1, r.opened)
	require.True(t, r.m.Shared(shared))
	require.False(t, r.m.Shared(unshared))
	require.Equal(t, 200, r.status(t, shared))
	require.Equal(t, 404, r.status(t, unshared))
	eventually(t, func() bool { n, _ := r.adv.names(); return slices.Equal(n, []string{"Office"}) })

	r.list[0].AirPrint = false
	require.NoError(t, r.m.Sync(ctx))
	require.False(t, r.m.Shared(shared))
	_, err := net.DialTimeout("tcp", r.addr, time.Second)
	require.Error(t, err)
	eventually(t, func() bool { _, over := r.adv.names(); return over == 1 })
}

func TestManagerRenameReadvertises(t *testing.T) {
	r, ctx := newRig(t), context.Background()
	r.list[0].AirPrint = true
	require.NoError(t, r.m.Sync(ctx))
	eventually(t, func() bool { n, _ := r.adv.names(); return len(n) == 1 })
	require.NoError(t, r.m.Sync(ctx)) // unchanged
	r.list[0].Name = "Attic"
	require.NoError(t, r.m.Sync(ctx))
	eventually(t, func() bool {
		n, over := r.adv.names()
		return slices.Equal(n, []string{"Office", "Attic"}) && over == 1
	})
	require.Equal(t, 1, r.opened)
	require.Equal(t, 200, r.status(t, shared))
}

func TestManagerPortBusy(t *testing.T) {
	r, ctx := newRig(t), context.Background()
	r.list[0].AirPrint = true
	r.lisErr = &net.OpError{Op: "listen", Err: os.NewSyscallError("bind", syscall.EADDRINUSE)}
	err := r.m.Sync(ctx)
	require.ErrorIs(t, err, printers.ErrSharePort)
	const text = "port 631 is already in use on this host (is CUPS running there?); set CUPS_PORT to a free port"
	require.EqualError(t, err, text)
	require.Equal(t, text, r.m.Problem())
	n, _ := r.adv.names()
	require.Empty(t, n)

	r.lisErr = errors.New("no such device")
	err = r.m.Sync(ctx)
	require.ErrorIs(t, err, printers.ErrSharePort)
	require.EqualError(t, err, "can't listen on port 631: no such device")

	r.lisErr = nil
	require.NoError(t, r.m.Sync(ctx))
	require.Empty(t, r.m.Problem())
	eventually(t, func() bool { n, _ := r.adv.names(); return len(n) == 1 })
}

func TestManagerAdvertiseFailure(t *testing.T) {
	r, ctx := newRig(t), context.Background()
	r.list[0].AirPrint = true
	r.adv.err = errors.New("no multicast")
	require.NoError(t, r.m.Sync(ctx))
	eventually(t, func() bool { return r.m.Problem() == "couldn't announce shared printers on the network: no multicast" })
	require.Equal(t, 200, r.status(t, shared)) // still reachable by address
	r.adv.mu.Lock()
	r.adv.err = nil
	r.adv.mu.Unlock()
	require.NoError(t, r.m.Sync(ctx)) // the same list, but it must try again
	require.Empty(t, r.m.Problem())
	eventually(t, func() bool { n, _ := r.adv.names(); return len(n) == 2 })
}

func TestManagerRunStops(t *testing.T) {
	r := newRig(t)
	r.list[0].AirPrint = true
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.m.Run(ctx) }()
	eventually(t, func() bool { n, _ := r.adv.names(); return len(n) == 1 })
	cancel()
	<-done
	_, over := r.adv.names()
	require.Equal(t, 1, over) // Run waits for the goodbye
	_, err := net.DialTimeout("tcp", r.addr, time.Second)
	require.Error(t, err)
	require.NoError(t, r.m.Sync(context.Background())) // too late: nothing reopens
	require.Equal(t, 1, r.opened)
}
