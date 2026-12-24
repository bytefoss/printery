package jobs

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/cups"
)

func networkJob(t *testing.T, e *env) Job {
	t.Helper()
	all, err := e.svc.List(context.Background(), e.admin, true, 0, 0)
	require.NoError(t, err)
	require.NotEmpty(t, all)
	return all[0]
}

func TestRecordNetworkJob(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.RecordNetwork(ctx, e.pid, 7, "Holiday.pdf"))
	all, err := e.svc.List(ctx, e.admin, true, 0, 0)
	require.NoError(t, err)
	require.Len(t, all, 1)
	require.Equal(t, NetworkOwner, all[0].Username)
	require.Equal(t, "Holiday.pdf", all[0].FileName)
	require.Nil(t, all[0].UserID)
	require.False(t, all[0].FileAvailable)
	require.Equal(t, "queued", all[0].State)
	mine, err := e.svc.List(ctx, e.alice, true, 0, 0)
	require.NoError(t, err)
	require.Empty(t, mine)
	require.ErrorIs(t, e.svc.Cancel(ctx, e.alice, all[0].ID), ErrNotFound)
	_, err = e.svc.Reprint(ctx, e.admin, all[0].ID)
	require.ErrorIs(t, err, ErrFileGone)
	require.NoError(t, e.svc.Cancel(ctx, e.admin, all[0].ID))
}

func TestNetworkJobTitle(t *testing.T) {
	for in, want := range map[string]string{
		"": "AirPrint document", "  \t": "AirPrint document",
		"a\xffb": "a\ufffdb", strings.Repeat("ü", 300): strings.Repeat("ü", 255),
	} {
		e := newEnv(t)
		require.NoError(t, e.svc.RecordNetwork(context.Background(), e.pid, 7, in))
		got := networkJob(t, e).FileName
		require.Equal(t, want, got)
		require.True(t, utf8.ValidString(got))
	}
}

func TestNetworkJobIsPolled(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.svc.RecordNetwork(context.Background(), e.pid, 7, "x"))
	select {
	case <-e.svc.Hub.kick:
	default:
		t.Fatal("the poller was not woken")
	}
	l := &fakeLister{}
	l.set(cups.CupsJob{ID: 7, Queue: e.pid, State: 9})
	newPoller(e, l).pollOnce(context.Background())
	require.Equal(t, "done", networkJob(t, e).State)
}

func TestNetworkJobPrinter(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.RecordNetwork(ctx, e.pid, 101, "x"))
	id, ok, err := e.svc.NetworkJobPrinter(ctx, 101)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, e.pid, id)
	_, ok, err = e.svc.NetworkJobPrinter(ctx, 999)
	require.NoError(t, err)
	require.False(t, ok)
	// CUPS ids restart with a new container: alice's newer job now owns 101.
	submitOne(t, e)
	_, ok, err = e.svc.NetworkJobPrinter(ctx, 101)
	require.NoError(t, err)
	require.False(t, ok)
}

func TestRecordNetworkFailureCancelsJob(t *testing.T) {
	e := newEnv(t)
	require.NoError(t, e.svc.DB.Close())
	require.Error(t, e.svc.RecordNetwork(context.Background(), e.pid, 7, "x"))
	require.Contains(t, e.run.calls, []string{"cancel", e.pid + "-7"})
}
