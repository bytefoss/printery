package db

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAppliesMigrationsOnce(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.db")
	files, err := migrations.ReadDir("migrations")
	require.NoError(t, err)
	for i := 0; i < 2; i++ {
		d, err := Open(p)
		require.NoError(t, err)
		var n int
		require.NoError(t, d.QueryRow(`SELECT count(*) FROM schema_migrations`).Scan(&n))
		require.Equal(t, len(files), n)
		require.GreaterOrEqual(t, n, 2)
		require.NoError(t, d.QueryRow(`SELECT count(*) FROM users`).Scan(&n))
		require.NoError(t, d.Close())
	}
}

func TestForeignKeysOn(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	defer d.Close()
	_, err = d.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES (1,'a','h','admin',0)`)
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO sessions(token_hash,user_id,expires_at,created_at) VALUES ('t',1,0,0)`)
	require.NoError(t, err)
	_, err = d.Exec(`DELETE FROM users WHERE id=1`)
	require.NoError(t, err)
	var n int
	require.NoError(t, d.QueryRow(`SELECT count(*) FROM sessions`).Scan(&n))
	require.Equal(t, 0, n)
}

// The database holds password hashes and sessions: other local users (like the nobody that
// LibreOffice runs as) must not read it.
func TestDatabaseIsOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	p := filepath.Join(t.TempDir(), "t.db")
	d, err := Open(p)
	require.NoError(t, err)
	defer d.Close()
	st, err := os.Stat(p)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), st.Mode().Perm())
	if st, err := os.Stat(p + "-wal"); err == nil {
		require.Equal(t, os.FileMode(0o600), st.Mode().Perm())
	}
}
