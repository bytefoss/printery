package users

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/db"
)

type env struct {
	svc   *Service
	auth  *auth.Store
	admin auth.User
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	t.Cleanup(func() { d.Close() })
	a := &auth.Store{DB: d}
	admin, err := a.CreateFirstAdmin(context.Background(), "admin", "password1")
	require.NoError(t, err)
	return &env{svc: &Service{DB: d, Auth: a}, auth: a, admin: admin}
}

func (e *env) user(t *testing.T, name, role string) auth.User {
	t.Helper()
	u, err := e.auth.CreateUser(context.Background(), name, "password1", role, nil)
	require.NoError(t, err)
	return u
}

func str(s string) *string { return &s }

func TestCreateUserRules(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.auth.CreateUser(ctx, "ADMIN", "password1", "user", nil)
	require.ErrorIs(t, err, auth.ErrUsernameTaken)
	_, err = e.auth.CreateUser(ctx, "bob", "password1", "root", nil)
	require.ErrorIs(t, err, auth.ErrBadRole)
	neg := -1
	_, err = e.auth.CreateUser(ctx, "bob", "password1", "user", &neg)
	require.ErrorIs(t, err, auth.ErrBadQuota)
	_, err = e.auth.CreateUser(ctx, "bob", "short", "user", nil)
	require.ErrorIs(t, err, auth.ErrWeakPassword)
	q := 20
	u, err := e.auth.CreateUser(ctx, "bob", "password1", "user", &q)
	require.NoError(t, err)
	rows, err := e.svc.List(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, "admin", rows[0].Username)
	require.Equal(t, u.ID, rows[1].ID)
	require.Equal(t, 20, *rows[1].Quota)
}

func TestLastAdminProtected(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, err := e.svc.Update(ctx, e.admin.ID, Patch{Role: str("user")})
	require.ErrorIs(t, err, ErrLastAdmin)
	require.ErrorIs(t, e.svc.Delete(ctx, e.admin.ID), ErrLastAdmin)

	second := e.user(t, "second", "admin")
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := e.admin.ID
			if i%2 == 1 {
				id = second.ID
			}
			e.svc.Update(ctx, id, Patch{Role: str("user")})
		}(i)
	}
	wg.Wait()
	var n int
	require.NoError(t, e.svc.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&n))
	require.Equal(t, 1, n)
}

func TestDeleteUserKeepsHistoryRemovesFiles(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	bob := e.user(t, "bob", "user")
	dir := t.TempDir()
	path, pdf := filepath.Join(dir, "f1"), filepath.Join(dir, "f1.pdf")
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))
	require.NoError(t, os.WriteFile(pdf, []byte("x"), 0o600))
	_, err := e.svc.DB.Exec(`INSERT INTO files(id,user_id,original_name,kind,size,pages,path,print_path,created_at)
		VALUES ('f1',?,'a.txt','text',1,1,?,?,0)`, bob.ID, path, pdf)
	require.NoError(t, err)
	_, err = e.svc.DB.Exec(`INSERT INTO jobs(user_id,owner_label,file_id,options_json,state,created_at,updated_at)
		VALUES (?,'bob','f1','{}','done',0,0)`, bob.ID)
	require.NoError(t, err)
	_, err = e.auth.NewSession(ctx, bob.ID)
	require.NoError(t, err)
	_, _, err = e.auth.NewAPIToken(ctx, bob.ID, "t")
	require.NoError(t, err)

	require.NoError(t, e.svc.Delete(ctx, bob.ID))

	var userID, fileID *int64
	var label string
	require.NoError(t, e.svc.DB.QueryRow(`SELECT user_id, file_id, owner_label FROM jobs`).Scan(&userID, &fileID, &label))
	require.Nil(t, userID)
	require.Nil(t, fileID)
	require.Equal(t, "bob", label)
	for _, p := range []string{path, pdf} {
		_, err := os.Stat(p)
		require.True(t, os.IsNotExist(err), p)
	}
	var n int
	require.NoError(t, e.svc.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM sessions) + (SELECT COUNT(*) FROM api_tokens)`).Scan(&n))
	require.Zero(t, n)
	require.ErrorIs(t, e.svc.Delete(ctx, bob.ID), auth.ErrNoUser)
}

func TestGuestRules(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	g, err := e.auth.EnsureGuest(ctx)
	require.NoError(t, err)
	_, err = e.svc.Update(ctx, g.ID, Patch{Role: str("admin")})
	require.ErrorIs(t, err, ErrGuestAdmin)
	require.ErrorIs(t, e.svc.Delete(ctx, g.ID), ErrGuestDelete)
	require.ErrorIs(t, e.auth.SetPassword(ctx, g.ID, "password2"), auth.ErrGuestNoPassword)
	q := 5
	row, err := e.svc.Update(ctx, g.ID, Patch{Quota: OptionalInt{Set: true, Value: &q}})
	require.NoError(t, err, "the guest can have a quota")
	require.Equal(t, 5, *row.Quota)
}

func TestPagesThisMonthInList(t *testing.T) {
	e := newEnv(t)
	now := time.Date(2026, 3, 15, 12, 0, 0, 0, time.Local)
	e.svc.Now = func() time.Time { return now }
	bob := e.user(t, "bob", "user")
	for _, j := range []struct {
		at    time.Time
		pages int
	}{{now.AddDate(0, -1, 0), 50}, {time.Date(2026, 3, 1, 0, 0, 1, 0, time.Local), 3}, {now, 4}} {
		_, err := e.svc.DB.Exec(`INSERT INTO jobs(user_id,owner_label,options_json,state,pages_charged,created_at,updated_at)
			VALUES (?,'bob','{}','done',?,?,0)`, bob.ID, j.pages, j.at.Unix())
		require.NoError(t, err)
	}
	rows, err := e.svc.List(context.Background())
	require.NoError(t, err)
	require.Equal(t, 7, rows[1].PagesThisMonth)
}
