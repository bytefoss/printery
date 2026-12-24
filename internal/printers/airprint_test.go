package printers

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/discovery"
	"github.com/bytefoss/printery/internal/ipp"
)

type fakeSharing struct {
	err     error
	syncs   int
	problem string
}

func (f *fakeSharing) Sync(context.Context) error { f.syncs++; return f.err }
func (f *fakeSharing) Problem() string            { return f.problem }

func TestSetAirPrint(t *testing.T) {
	s, _ := newSvc(t)
	sh := &fakeSharing{}
	s.Sharing = sh
	ctx := context.Background()
	p, err := s.Add(ctx, "Office", "ipp://10.0.0.5/ipp/print")
	require.NoError(t, err)
	require.False(t, p.AirPrint)

	require.NoError(t, s.SetAirPrint(ctx, p.ID, true))
	sh.problem = "port busy"
	p, _ = s.Get(ctx, p.ID)
	require.True(t, p.AirPrint)
	require.Equal(t, "port busy", p.AirPrintProblem)
	list, _ := s.List(ctx)
	require.Equal(t, "port busy", list[0].AirPrintProblem)

	require.NoError(t, s.SetAirPrint(ctx, p.ID, false))
	p, _ = s.Get(ctx, p.ID)
	require.False(t, p.AirPrint)
	require.Empty(t, p.AirPrintProblem) // not this printer's concern
	require.Equal(t, 2, sh.syncs)

	sh.err = ErrSharePort
	require.ErrorIs(t, s.SetAirPrint(ctx, p.ID, true), ErrSharePort)
	p, _ = s.Get(ctx, p.ID)
	require.False(t, p.AirPrint)
	require.ErrorIs(t, s.SetAirPrint(ctx, "p_zzzzzzzz", true), ErrNotFound)
}

func TestRenameAndRemoveSyncSharing(t *testing.T) {
	s, _ := newSvc(t)
	ctx := context.Background()
	p, err := s.Add(ctx, "Office", "ipp://10.0.0.5/ipp/print")
	require.NoError(t, err)
	require.NoError(t, s.SetAirPrint(ctx, p.ID, true))
	sh := &fakeSharing{err: errors.New("boom")}
	s.Sharing = sh
	require.NoError(t, s.Rename(ctx, p.ID, "Attic"))
	require.Equal(t, 1, sh.syncs)
	require.NoError(t, s.Remove(ctx, p.ID))
	require.Equal(t, 2, sh.syncs)
}

func TestDiscoverSkipsOwnShares(t *testing.T) {
	s, _ := newSvc(t)
	ctx := context.Background()
	p, err := s.Add(ctx, "Office", "ipp://10.0.0.5/ipp/print")
	require.NoError(t, err)
	own := "ipp://192.168.1.5:631/printers/" + p.ID
	s.Browser = fakeBrowser{found: []discovery.Found{
		{Name: "Office @ Printery", Host: "192.168.1.5", Port: 631, UUID: "ABC-1", URI: own},
		{Name: "Elsewhere", Host: "192.168.1.6", Port: 631, UUID: "other", URI: "ipp://192.168.1.6:631/printers/p_other000"},
	}}
	d, err := s.Discover(ctx)
	require.NoError(t, err)
	require.Len(t, d, 1)
	require.Equal(t, "Elsewhere", d[0].Name)
	p, _ = s.Get(ctx, p.ID)
	require.Equal(t, "ipp://10.0.0.5/ipp/print", p.URI)

	// Typing the address by hand would loop jobs just the same.
	s.Query = func(context.Context, string) (ipp.Capabilities, error) { return ipp.Capabilities{}, nil }
	_, err = s.Add(ctx, "Loop", own)
	require.ErrorIs(t, err, ErrDuplicate)
}
