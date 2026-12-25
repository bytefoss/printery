package files

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Janitor deletes upload files from disk once they are no longer needed. Rows stay (with
// deleted_at set) so job history can show "file deleted".
type Janitor struct {
	DB        *sql.DB
	Dir       string // uploads dir; nothing outside it is ever removed
	Retention time.Duration
	Now       func() time.Time
	Log       *slog.Logger

	once sync.Once
	kick chan struct{}
}

func (j *Janitor) log() *slog.Logger {
	if j.Log != nil {
		return j.Log
	}
	return slog.Default()
}

func (j *Janitor) now() time.Time {
	if j.Now != nil {
		return j.Now()
	}
	return time.Now()
}

const activeJob = `EXISTS (SELECT 1 FROM jobs WHERE jobs.file_id=files.id AND jobs.state IN ('queued','printing'))`

// inside reports whether p, cleaned, lies strictly within j.Dir.
func (j *Janitor) inside(p string) bool {
	if j.Dir == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(j.Dir), filepath.Clean(p))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// Sweep removes expired files from disk, marks them deleted and returns how many rows it marked.
// A file whose removal fails (other than already missing) stays unmarked and is retried next sweep.
func (j *Janitor) Sweep(ctx context.Context) (deleted int, err error) {
	now := j.now()
	// Trim's temp files have no row; one this old was left by a crash, not by a print in progress.
	leftovers, _ := filepath.Glob(filepath.Join(j.Dir, trimPattern))
	for _, p := range leftovers {
		if fi, err := os.Stat(p); err == nil && fi.ModTime().Before(now.Add(-time.Hour)) {
			j.removeAll("", p)
		}
	}
	var q string
	var args []any
	if j.Retention > 0 {
		q = `SELECT id,path,print_path FROM files WHERE deleted_at IS NULL AND created_at < ? AND NOT ` + activeJob
		args = []any{now.Add(-j.Retention).Unix()}
	} else {
		// referenced and all jobs terminal, or never printed and older than an hour
		q = `SELECT id,path,print_path FROM files WHERE deleted_at IS NULL AND NOT ` + activeJob +
			` AND (EXISTS (SELECT 1 FROM jobs WHERE jobs.file_id=files.id) OR created_at < ?)`
		args = []any{now.Add(-time.Hour).Unix()}
	}
	rows, err := j.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	type row struct{ id, path, print string }
	var todo []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.path, &r.print); err != nil {
			rows.Close()
			return 0, err
		}
		todo = append(todo, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close() // release the connection before writing

	for _, r := range todo {
		if !j.removeAll(r.id, r.path, r.print) {
			continue
		}
		if _, err := j.DB.ExecContext(ctx, `UPDATE files SET deleted_at=? WHERE id=? AND deleted_at IS NULL`, now.Unix(), r.id); err != nil {
			return deleted, err
		}
		deleted++
	}
	return deleted, nil
}

func (j *Janitor) removeAll(id string, paths ...string) bool {
	ok := true
	for _, p := range paths {
		if !j.inside(p) {
			j.log().Error("janitor: refusing to delete path outside uploads dir", "file", id, "path", p)
			ok = false
			continue
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			j.log().Error("janitor: remove failed", "file", id, "path", p, "err", err)
			ok = false
		}
	}
	return ok
}

// Trigger asks Run to sweep soon. It never blocks, so it is safe as an OnTerminal hook.
func (j *Janitor) Trigger() {
	select {
	case j.kicks() <- struct{}{}:
	default:
	}
}

// Run sweeps at start, every interval and on Trigger, until ctx ends. Call it once, in its own
// goroutine; sweeps never overlap.
func (j *Janitor) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if n, err := j.Sweep(ctx); err != nil && ctx.Err() == nil {
			j.log().Error("janitor: sweep failed", "err", err)
		} else if n > 0 {
			j.log().Info("janitor: deleted expired uploads", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-j.kicks():
		}
	}
}

func (j *Janitor) kicks() chan struct{} {
	j.once.Do(func() { j.kick = make(chan struct{}, 1) })
	return j.kick
}
