// Package users owns the account API: /me, password changes, API tokens and user management.
package users

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/bytefoss/printery/internal/auth"
)

var (
	ErrLastAdmin   = errors.New("at least one admin must remain")
	ErrGuestAdmin  = errors.New("the guest account can't be an admin")
	ErrGuestDelete = errors.New("the guest account can't be deleted")
)

type Service struct {
	DB   *sql.DB
	Auth *auth.Store
	Now  func() time.Time
	// Quota reports a user's monthly limit (nil = none) and pages used; nil means no quotas.
	Quota func(ctx context.Context, u auth.User) (limit *int, used int, err error)
	// PagesThisMonth sums a user's charged pages since the 1st; nil uses a local query.
	PagesThisMonth func(ctx context.Context, db *sql.DB, userID int64, now time.Time) (int, error)
	// Office reports that Office documents can be converted (the full image).
	Office bool
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

type Row struct {
	ID             int64     `json:"id"`
	Username       string    `json:"username"`
	Role           string    `json:"role"`
	IsGuest        bool      `json:"isGuest"`
	Quota          *int      `json:"monthly_page_quota"`
	PagesThisMonth int       `json:"pages_this_month"`
	CreatedAt      time.Time `json:"created_at"`
}

// OptionalInt tells "absent" (Set false) from null (Set true, Value nil) in a JSON patch.
type OptionalInt struct {
	Set   bool
	Value *int
}

func (o *OptionalInt) UnmarshalJSON(b []byte) error {
	o.Set = true
	return json.Unmarshal(b, &o.Value)
}

type Patch struct {
	Role     *string     `json:"role"`
	Quota    OptionalInt `json:"monthly_page_quota"`
	Password *string     `json:"password"`
}

func (s *Service) pages(ctx context.Context, userID int64) (int, error) {
	if s.PagesThisMonth != nil {
		return s.PagesThisMonth(ctx, s.DB, userID, s.now())
	}
	n := s.now().In(time.Local)
	start := time.Date(n.Year(), n.Month(), 1, 0, 0, 0, 0, time.Local)
	var used int
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(pages_charged),0) FROM jobs WHERE user_id = ? AND created_at >= ?`,
		userID, start.Unix()).Scan(&used)
	return used, err
}

const selectRows = `SELECT id, username, role, is_guest, monthly_page_quota, created_at FROM users`

func (s *Service) scan(ctx context.Context, r interface{ Scan(...any) error }) (Row, error) {
	var row Row
	var guest int
	var quota sql.NullInt64
	var created int64
	if err := r.Scan(&row.ID, &row.Username, &row.Role, &guest, &quota, &created); err != nil {
		return Row{}, err
	}
	row.IsGuest, row.CreatedAt = guest != 0, time.Unix(created, 0)
	if quota.Valid {
		q := int(quota.Int64)
		row.Quota = &q
	}
	return row, nil
}

func (s *Service) List(ctx context.Context) ([]Row, error) {
	rows, err := s.DB.QueryContext(ctx, selectRows+` ORDER BY username COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	out := []Row{}
	for rows.Next() {
		row, err := s.scan(ctx, rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out { // after rows.Close: SQLite would otherwise need a second connection per row
		if out[i].PagesThisMonth, err = s.pages(ctx, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) Get(ctx context.Context, id int64) (Row, error) {
	row, err := s.scan(ctx, s.DB.QueryRowContext(ctx, selectRows+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Row{}, auth.ErrNoUser
	}
	if err != nil {
		return Row{}, err
	}
	row.PagesThisMonth, err = s.pages(ctx, id)
	return row, err
}

// Update applies a patch. Demoting the last admin is refused in the same statement, so races can't.
func (s *Service) Update(ctx context.Context, id int64, p Patch) (Row, error) {
	cur, err := s.Get(ctx, id)
	if err != nil {
		return Row{}, err
	}
	if p.Role != nil {
		switch {
		case *p.Role != "admin" && *p.Role != "user":
			return Row{}, auth.ErrBadRole
		case cur.IsGuest && *p.Role == "admin":
			return Row{}, ErrGuestAdmin
		case *p.Role == "user":
			res, err := s.DB.ExecContext(ctx, `UPDATE users SET role = 'user' WHERE id = ?
				AND (SELECT COUNT(*) FROM users WHERE role = 'admin' AND id <> ?) > 0`, id, id)
			if err != nil {
				return Row{}, err
			}
			if n, _ := res.RowsAffected(); n == 0 && cur.Role == "admin" {
				return Row{}, ErrLastAdmin
			}
		default:
			if _, err := s.DB.ExecContext(ctx, `UPDATE users SET role = 'admin' WHERE id = ?`, id); err != nil {
				return Row{}, err
			}
		}
	}
	if p.Quota.Set {
		if err := auth.ValidQuota(p.Quota.Value); err != nil {
			return Row{}, err
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE users SET monthly_page_quota = ? WHERE id = ?`, p.Quota.Value, id); err != nil {
			return Row{}, err
		}
	}
	if p.Password != nil {
		if err := s.Auth.SetPassword(ctx, id, *p.Password); err != nil {
			return Row{}, err
		}
		if err := s.Auth.DeleteOtherSessions(ctx, id, ""); err != nil {
			return Row{}, err
		}
		// a reset is how an admin locks out a stolen login, and a stolen login can mint tokens
		if _, err := s.DB.ExecContext(ctx, `DELETE FROM api_tokens WHERE user_id = ?`, id); err != nil {
			return Row{}, err
		}
	}
	return s.Get(ctx, id)
}

// Delete removes a user. Their jobs stay in history under their name; their uploads are deleted.
func (s *Service) Delete(ctx context.Context, id int64) error {
	cur, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if cur.IsGuest {
		return ErrGuestDelete
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var paths []string
	rows, err := tx.QueryContext(ctx, `SELECT path, print_path FROM files WHERE user_id = ? AND deleted_at IS NULL`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var p, pp string
		if err := rows.Scan(&p, &pp); err != nil {
			rows.Close()
			return err
		}
		paths = append(paths, p)
		if pp != p {
			paths = append(paths, pp)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE jobs SET file_id = NULL WHERE file_id IN (SELECT id FROM files WHERE user_id = ?)`, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?
		AND (role <> 'admin' OR (SELECT COUNT(*) FROM users WHERE role = 'admin' AND id <> ?) > 0)`, id, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLastAdmin
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Error("remove deleted user's file", "path", p, "err", err)
		}
	}
	return nil
}
