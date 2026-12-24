package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
)

func TestCharge(t *testing.T) {
	cases := []struct {
		o           Options
		pages, want int
	}{
		{Options{}, 3, 3},
		{Options{Copies: 2}, 3, 6},
		{Options{PageRanges: "1-5", NumberUp: 2}, 10, 3},
		{Options{Sides: "two-sided-long-edge"}, 5, 3},
		{Options{Sides: "two-sided-short-edge", NumberUp: 4, Copies: 2}, 9, 4},
		{Options{}, 1, 1},
	}
	for _, c := range cases {
		got, err := Charge(c.o, c.pages)
		require.NoError(t, err)
		require.Equal(t, c.want, got, "%+v on %d pages", c.o, c.pages)
	}
	_, err := Charge(Options{PageRanges: "9"}, 3)
	require.ErrorIs(t, err, ErrBadRange)
}

func TestMonthStart(t *testing.T) {
	loc := time.FixedZone("X", 5*3600+1800)
	require.Equal(t, time.Date(2026, 3, 1, 0, 0, 0, 0, loc), MonthStart(time.Date(2026, 3, 1, 0, 10, 0, 0, loc)))
	require.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, loc), MonthStart(time.Date(2026, 12, 31, 23, 59, 0, 0, loc)))
}

func (e *env) setQuota(t *testing.T, u auth.User, q int) {
	t.Helper()
	_, err := e.svc.DB.Exec(`UPDATE users SET monthly_page_quota = ? WHERE id = ?`, q, u.ID)
	require.NoError(t, err)
}

func (e *env) charged(t *testing.T, u auth.User, pages int, at time.Time) {
	t.Helper()
	_, err := e.svc.DB.Exec(`INSERT INTO jobs(user_id,owner_label,options_json,state,pages_charged,created_at,updated_at)
		VALUES (?,?,'{}','done',?,?,?)`, u.ID, u.Username, pages, at.Unix(), at.Unix())
	require.NoError(t, err)
}

func TestQuotaBoundary(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.setQuota(t, e.alice, 10)
	e.charged(t, e.alice, 8, e.svc.now())
	e.addFile(t, "f2", e.alice, 2)
	e.addFile(t, "f1", e.alice, 1)
	js, err := e.svc.Submit(ctx, e.alice, e.pid, []string{"f2"}, Options{})
	require.NoError(t, err)
	var charged int
	require.NoError(t, e.svc.DB.QueryRow(`SELECT pages_charged FROM jobs WHERE id = ?`, js[0].ID).Scan(&charged))
	require.Equal(t, 2, charged)
	lps := len(e.run.names())
	_, err = e.svc.Submit(ctx, e.alice, e.pid, []string{"f1"}, Options{})
	require.ErrorIs(t, err, ErrQuota)
	require.ErrorContains(t, err, "0 left")
	require.Len(t, e.run.names(), lps, "no lp after a quota refusal")
	limit, used, err := e.svc.Quota(ctx, e.alice)
	require.NoError(t, err)
	require.Equal(t, 10, *limit)
	require.Equal(t, 10, used)
}

func TestQuotaBatchSummed(t *testing.T) {
	e := newEnv(t)
	e.setQuota(t, e.alice, 5)
	e.addFile(t, "f1", e.alice, 3)
	e.addFile(t, "f2", e.alice, 3)
	_, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{"f1", "f2"}, Options{})
	require.ErrorIs(t, err, ErrQuota)
	require.Empty(t, e.run.names())
	require.Zero(t, e.jobCount(t))
}

func TestQuotaIgnoresLastMonth(t *testing.T) {
	e := newEnv(t)
	e.setQuota(t, e.alice, 5)
	e.charged(t, e.alice, 100, MonthStart(e.svc.now().In(time.Local)).Add(-time.Second))
	e.addFile(t, "f1", e.alice, 3)
	_, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{"f1"}, Options{})
	require.NoError(t, err)
}

func TestQuotaFailedLpChargesZero(t *testing.T) {
	e := newEnv(t)
	e.setQuota(t, e.alice, 50)
	e.run.failLp = map[int]bool{1: true}
	e.addFile(t, "f1", e.alice, 3)
	js, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{"f1"}, Options{})
	require.NoError(t, err)
	require.Equal(t, "failed", js[0].State)
	var charged int
	require.NoError(t, e.svc.DB.QueryRow(`SELECT pages_charged FROM jobs WHERE id = ?`, js[0].ID).Scan(&charged))
	require.Zero(t, charged)
}

func TestAdminNoQuota(t *testing.T) {
	e := newEnv(t)
	e.setQuota(t, e.admin, 0)
	e.addFile(t, "f1", e.admin, 3)
	_, err := e.svc.Submit(context.Background(), e.admin, e.pid, []string{"f1"}, Options{})
	require.NoError(t, err)
	limit, _, err := e.svc.Quota(context.Background(), e.admin)
	require.NoError(t, err)
	require.Nil(t, limit)
}

func TestQuotaZeroBlocks(t *testing.T) {
	e := newEnv(t)
	e.setQuota(t, e.alice, 0)
	e.addFile(t, "f1", e.alice, 1)
	_, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{"f1"}, Options{})
	require.ErrorIs(t, err, ErrQuota)
}

func TestQuotaNoLimitIsNil(t *testing.T) {
	e := newEnv(t)
	limit, used, err := e.svc.Quota(context.Background(), e.alice)
	require.NoError(t, err)
	require.Nil(t, limit)
	require.Zero(t, used)
}

func TestCancelQueuedRefundsQuota(t *testing.T) {
	e := newEnv(t)
	e.setQuota(t, e.alice, 10)
	e.addFile(t, "f1", e.alice, 3)
	e.addFile(t, "f2", e.alice, 4)
	js, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{"f1", "f2"}, Options{})
	require.NoError(t, err)
	require.NoError(t, e.svc.Cancel(context.Background(), e.alice, js[0].ID))
	// a printing job may already be on paper, so it stays charged
	_, err = e.svc.DB.Exec(`UPDATE jobs SET state = 'printing' WHERE id = ?`, js[1].ID)
	require.NoError(t, err)
	require.NoError(t, e.svc.Cancel(context.Background(), e.alice, js[1].ID))
	_, used, err := e.svc.Quota(context.Background(), e.alice)
	require.NoError(t, err)
	require.Equal(t, 4, used)
}
