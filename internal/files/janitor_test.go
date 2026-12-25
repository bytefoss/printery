package files

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var jNow = time.Unix(1_000_000, 0)

func newJanitor(t *testing.T, retention time.Duration) *Janitor {
	t.Helper()
	s := newStore(t)
	return &Janitor{DB: s.DB, Dir: s.Dir, Retention: retention, Now: func() time.Time { return jNow }}
}

// addFile writes a file plus its .pdf twin and inserts the row, age before jNow.
func addFile(t *testing.T, j *Janitor, id string, age time.Duration) (path, pdf string) {
	t.Helper()
	path = filepath.Join(j.Dir, id)
	pdf = path + ".pdf"
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))
	require.NoError(t, os.WriteFile(pdf, []byte("x"), 0o600))
	_, err := j.DB.Exec(`INSERT INTO files(id,user_id,original_name,kind,size,pages,path,print_path,created_at)
		VALUES(?,1,'n','text',1,1,?,?,?)`, id, path, pdf, jNow.Add(-age).Unix())
	require.NoError(t, err)
	return
}

func addJob(t *testing.T, j *Janitor, fileID, state string) {
	t.Helper()
	_, err := j.DB.Exec(`INSERT OR IGNORE INTO devices(id,name,host,created_at) VALUES('d','d','h',1)`)
	require.NoError(t, err)
	_, err = j.DB.Exec(`INSERT INTO jobs(user_id,device_id,file_id,options_json,state,created_at,updated_at)
		VALUES(1,'d',?,'{}',?,1,1)`, fileID, state)
	require.NoError(t, err)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func deletedAt(t *testing.T, j *Janitor, id string) (v *int64) {
	t.Helper()
	require.NoError(t, j.DB.QueryRow(`SELECT deleted_at FROM files WHERE id=?`, id).Scan(&v))
	return
}

func TestSweepOldFiles(t *testing.T) {
	j := newJanitor(t, 24*time.Hour)
	op, opdf := addFile(t, j, "old", 25*time.Hour)
	np, _ := addFile(t, j, "new", 23*time.Hour)
	n, err := j.Sweep(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.False(t, exists(op))
	require.False(t, exists(opdf))
	require.True(t, exists(np))
	require.NotNil(t, deletedAt(t, j, "old"))
	require.Equal(t, jNow.Unix(), *deletedAt(t, j, "old"))
	require.Nil(t, deletedAt(t, j, "new"))
	// already-deleted rows are not touched again
	n, err = j.Sweep(context.Background())
	require.NoError(t, err)
	require.Zero(t, n)
}

func TestSweepKeepsActiveJobFiles(t *testing.T) {
	j := newJanitor(t, 24*time.Hour)
	p, _ := addFile(t, j, "a", 25*time.Hour)
	addJob(t, j, "a", "printing")
	q, _ := addFile(t, j, "b", 25*time.Hour)
	addJob(t, j, "b", "done")
	addJob(t, j, "b", "queued") // done + queued: kept
	n, err := j.Sweep(context.Background())
	require.NoError(t, err)
	require.Zero(t, n)
	require.True(t, exists(p))
	require.True(t, exists(q))
}

func TestSweepZeroRetention(t *testing.T) {
	j := newJanitor(t, 0)
	dp, _ := addFile(t, j, "done", 0)
	addJob(t, j, "done", "done")
	fp, _ := addFile(t, j, "failed", 0)
	addJob(t, j, "failed", "failed")
	qp, _ := addFile(t, j, "queued", 0)
	addJob(t, j, "queued", "queued")
	up, _ := addFile(t, j, "fresh", 10*time.Minute) // unreferenced, <1h
	op, _ := addFile(t, j, "orphan", 2*time.Hour)   // unreferenced, >1h
	n, err := j.Sweep(context.Background())
	require.NoError(t, err)
	require.Equal(t, 3, n)
	require.False(t, exists(dp))
	require.False(t, exists(fp))
	require.False(t, exists(op))
	require.True(t, exists(qp))
	require.True(t, exists(up))
}

func TestSweepMissingOnDiskOK(t *testing.T) {
	j := newJanitor(t, time.Hour)
	p, pdf := addFile(t, j, "gone", 2*time.Hour)
	require.NoError(t, os.Remove(p))
	require.NoError(t, os.Remove(pdf))
	n, err := j.Sweep(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.NotNil(t, deletedAt(t, j, "gone"))
}

func TestSweepSkipsPathsOutsideDir(t *testing.T) {
	j := newJanitor(t, time.Hour)
	outside := filepath.Join(t.TempDir(), "precious")
	require.NoError(t, os.WriteFile(outside, []byte("x"), 0o600))
	_, err := j.DB.Exec(`INSERT INTO files(id,user_id,original_name,kind,size,pages,path,print_path,created_at)
		VALUES('evil',1,'n','pdf',1,1,?,?,1)`, outside, filepath.Join(j.Dir, "..", filepath.Base(outside)))
	require.NoError(t, err)
	n, err := j.Sweep(context.Background())
	require.NoError(t, err)
	require.Zero(t, n)
	require.True(t, exists(outside))
	require.Nil(t, deletedAt(t, j, "evil"))
}

func TestSweepRemoveFailureRetries(t *testing.T) {
	j := newJanitor(t, time.Hour)
	p, _ := addFile(t, j, "stuck", 2*time.Hour)
	// a non-empty directory at the path makes os.Remove fail with something other than not-exist
	require.NoError(t, os.Remove(p))
	require.NoError(t, os.MkdirAll(filepath.Join(p, "child"), 0o755))
	q, _ := addFile(t, j, "fine", 2*time.Hour)
	n, err := j.Sweep(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.False(t, exists(q))
	require.Nil(t, deletedAt(t, j, "stuck"))
}

func TestRunSweepsOnStartAndTrigger(t *testing.T) {
	j := newJanitor(t, time.Hour)
	p1, _ := addFile(t, j, "one", 2*time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { j.Run(ctx, time.Hour); close(done) }()
	require.Eventually(t, func() bool { return !exists(p1) }, 5*time.Second, 5*time.Millisecond)
	p2, _ := addFile(t, j, "two", 2*time.Hour)
	j.Trigger()
	j.Trigger() // must not block
	require.Eventually(t, func() bool { return !exists(p2) }, 5*time.Second, 5*time.Millisecond)
	cancel()
	<-done
}

func TestSweepRemovesLeftoverTrimFiles(t *testing.T) {
	j := newJanitor(t, 24*time.Hour)
	temp := func(name string, age time.Duration) string {
		p := filepath.Join(j.Dir, name)
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
		require.NoError(t, os.Chtimes(p, jNow.Add(-age), jNow.Add(-age)))
		return p
	}
	left := temp("trim-1.pdf", 2*time.Hour)
	printing := temp("trim-2.pdf", time.Minute)
	_, err := j.Sweep(context.Background())
	require.NoError(t, err)
	require.False(t, exists(left), "a crash leftover goes")
	require.True(t, exists(printing), "one being printed stays")
}
