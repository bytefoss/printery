package jobs

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/bytefoss/printery/internal/auth"
)

var ErrQuota = errors.New("monthly page quota exceeded")

// Charge is the sheets a job uses (spec 6.5): pages in range ÷ pages per sheet, rounded up,
// halved (rounded up) for duplex, times copies.
func Charge(o Options, pages int) (int, error) {
	n, err := ParseRanges(o.PageRanges, pages)
	if err != nil {
		return 0, err
	}
	n = max(n, 1)
	up := max(o.NumberUp, 1)
	sheets := (n + up - 1) / up
	if strings.HasPrefix(o.Sides, "two-sided") {
		sheets = (sheets + 1) / 2
	}
	return sheets * max(o.Copies, 1), nil
}

// MonthStart is midnight on the 1st of t's month, in t's location.
func MonthStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
}

// PagesThisMonth sums the pages charged to a user since the 1st, in the container's TZ.
func PagesThisMonth(ctx context.Context, db *sql.DB, userID int64, now time.Time) (int, error) {
	var used int
	err := db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(pages_charged), 0) FROM jobs WHERE user_id = ? AND created_at >= ?`,
		userID, MonthStart(now.In(time.Local)).Unix()).Scan(&used)
	return used, err
}

// Quota is the user's monthly limit (nil = none; admins never have one) and pages used this month.
func (s *Service) Quota(ctx context.Context, u auth.User) (*int, int, error) {
	used, err := PagesThisMonth(ctx, s.DB, u.ID, s.now())
	if err != nil {
		return nil, 0, err
	}
	if u.IsAdmin() {
		return nil, used, nil
	}
	var q sql.NullInt64
	if err := s.DB.QueryRowContext(ctx, `SELECT monthly_page_quota FROM users WHERE id = ?`, u.ID).Scan(&q); err != nil {
		return nil, 0, err
	}
	if !q.Valid {
		return nil, used, nil
	}
	limit := int(q.Int64)
	return &limit, used, nil
}
