package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/cups"
	"github.com/bytefoss/printery/internal/files"
	"github.com/bytefoss/printery/internal/ipp"
	"github.com/bytefoss/printery/internal/printers"
)

var (
	ErrNotFound       = errors.New("job not found")
	ErrNotCancellable = errors.New("job has already finished")
	ErrFileGone       = errors.New("the file for this job has been deleted")
	ErrNoFiles        = errors.New("choose at least one file")
	ErrUnreachable    = errors.New("printer is not reachable")
	ErrPrinterGone    = errors.New("printer was removed")
)

const (
	defaultLimit = 50
	activeStates = `('queued','printing')`
)

type Job struct {
	ID            int64     `json:"id"`
	UserID        *int64    `json:"user_id"`
	Username      string    `json:"username"`
	PrinterID     *string   `json:"printer_id"` // null once the printer is removed
	PrinterName   string    `json:"printer_name"`
	FileID        *string   `json:"file_id"`
	FileName      string    `json:"file_name"`
	FileAvailable bool      `json:"file_available"`
	Options       Options   `json:"options"`
	State         string    `json:"state"`
	Reason        string    `json:"reason"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type Service struct {
	DB       *sql.DB
	Printers *printers.Service
	Files    *files.Store
	Cups     *cups.Client
	Hub      *Hub
	Now      func() time.Time
	// OnTerminal, if set, runs after Submit or Cancel finishes a job (the poller has its own hook).
	OnTerminal func()

	quotaMu sync.Mutex // serializes submits by users who have a quota
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

const selectJobs = `SELECT j.id, j.user_id, COALESCE(j.owner_label,''), j.device_id, COALESCE(d.name,''),
	j.file_id, COALESCE(f.original_name, j.title, ''), COALESCE(f.id IS NOT NULL AND f.deleted_at IS NULL, 0),
	j.options_json, j.state, COALESCE(j.state_reason,''), j.created_at, j.updated_at
	FROM jobs j LEFT JOIN devices d ON d.id = j.device_id LEFT JOIN files f ON f.id = j.file_id`

type rowScanner interface{ Scan(...any) error }

func scanJob(r rowScanner) (Job, error) {
	var j Job
	var opts string
	var created, updated int64
	err := r.Scan(&j.ID, &j.UserID, &j.Username, &j.PrinterID, &j.PrinterName, &j.FileID, &j.FileName,
		&j.FileAvailable, &opts, &j.State, &j.Reason, &created, &updated)
	if err != nil {
		return Job{}, err
	}
	if err := json.Unmarshal([]byte(opts), &j.Options); err != nil {
		return Job{}, fmt.Errorf("job %d options: %w", j.ID, err)
	}
	j.CreatedAt, j.UpdatedAt = time.Unix(created, 0), time.Unix(updated, 0)
	return j, nil
}

func getJob(ctx context.Context, db *sql.DB, id int64) (Job, error) {
	j, err := scanJob(db.QueryRowContext(ctx, selectJobs+` WHERE j.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	return j, err
}

// visible loads a job the user may act on; someone else's job is "not found", never forbidden.
func (s *Service) visible(ctx context.Context, u auth.User, id int64) (Job, error) {
	j, err := getJob(ctx, s.DB, id)
	if err != nil {
		return Job{}, err
	}
	if !u.IsAdmin() && (j.UserID == nil || *j.UserID != u.ID) {
		return Job{}, ErrNotFound
	}
	return j, nil
}

func (s *Service) publish(ctx context.Context, id int64) {
	j, err := getJob(ctx, s.DB, id)
	if err != nil {
		slog.Error("publish job", "id", id, "err", err)
		return
	}
	s.Hub.Publish(j.UserID, j)
}

func (s *Service) capabilities(ctx context.Context, p printers.Printer) (ipp.Capabilities, error) {
	if p.Capabilities != nil {
		return *p.Capabilities, nil
	}
	caps, err := s.Printers.RefreshCapabilities(ctx, p.ID)
	if errors.Is(err, ipp.ErrUnreachable) {
		return ipp.Capabilities{}, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	if err != nil {
		return ipp.Capabilities{}, err
	}
	return caps, nil
}

// Submit prints each file as its own job. All checks run before the first lp, so a
// validation error creates nothing; only an lp failure is per-file (that row is `failed`).
func (s *Service) Submit(ctx context.Context, u auth.User, printerID string, fileIDs []string, o Options) ([]Job, error) {
	if len(fileIDs) == 0 {
		return nil, ErrNoFiles
	}
	p, err := s.Printers.Get(ctx, printerID)
	if err != nil {
		return nil, err
	}
	caps, err := s.capabilities(ctx, p)
	if err != nil {
		return nil, err
	}
	fs := make([]files.File, len(fileIDs))
	charges := make([]int, len(fileIDs))
	need := 0
	for i, id := range fileIDs {
		f, err := s.Files.Get(ctx, id)
		if err != nil || (f.UserID != u.ID && !u.IsAdmin()) {
			if err == nil || errors.Is(err, files.ErrNotFound) {
				return nil, files.ErrNotFound
			}
			return nil, err
		}
		if err := Validate(o, caps, f.Pages); err != nil {
			return nil, fmt.Errorf("%s: %w", f.OriginalName, err)
		}
		if charges[i], err = Charge(o, f.Pages); err != nil {
			return nil, fmt.Errorf("%s: %w", f.OriginalName, err)
		}
		need += charges[i]
		fs[i] = f
	}
	limit, used, err := s.Quota(ctx, u)
	if err != nil {
		return nil, err
	}
	if limit != nil {
		// Hold the lock until the rows exist, so two submits can't both spend the same pages.
		s.quotaMu.Lock()
		defer s.quotaMu.Unlock()
		if _, used, err = s.Quota(ctx, u); err != nil {
			return nil, err
		}
		if left := max(*limit-used, 0); need > left {
			return nil, fmt.Errorf("%w: this would print %d pages but you have %d left this month", ErrQuota, need, left)
		}
	}
	// Checks passed: from here the batch must finish even if the client disconnects or we are shutting down,
	// otherwise cupsd could accept a job that never gets a row.
	ctx = context.WithoutCancel(ctx)
	optsJSON, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(fs))
	anyFailed := false
	for i, f := range fs {
		cupsID, lpErr := s.print(ctx, p.ID, f, o)
		state, reason, charge := "queued", "", charges[i]
		var cid any = cupsID
		if lpErr != nil {
			state, reason, cid, charge = "failed", lpErr.Error(), nil, 0 // never reached the printer
			anyFailed = true
		}
		now := s.now().Unix()
		res, err := s.DB.ExecContext(ctx, `INSERT INTO jobs(user_id, owner_label, device_id, file_id, cups_job_id, options_json,
			pages_charged, state, state_reason, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			u.ID, u.Username, p.ID, f.ID, cid, string(optsJSON), charge, state, reason, now, now)
		if err != nil {
			if lpErr == nil {
				if cerr := s.Cups.Cancel(ctx, p.ID, cupsID); cerr != nil {
					slog.Error("cancel orphaned cups job", "cups_job", cupsID, "err", cerr)
				}
			}
			return out, err
		}
		id, _ := res.LastInsertId()
		j, err := getJob(ctx, s.DB, id)
		if err != nil {
			return out, err
		}
		s.Hub.Publish(j.UserID, j)
		out = append(out, j)
	}
	s.Hub.Kick()
	if anyFailed && s.OnTerminal != nil {
		s.OnTerminal()
	}
	return out, nil
}

// print sends f to CUPS. pdftopdf applies page-ranges to sheets, not pages, so with several
// pages per sheet the chosen pages are cut out first. Photos are a single page.
func (s *Service) print(ctx context.Context, printerID string, f files.File, o Options) (int, error) {
	path := f.PrintPath
	if o.NumberUp > 1 && strings.TrimSpace(o.PageRanges) != "" && f.Kind != files.KindJPEG && f.Kind != files.KindPNG {
		trimmed, err := s.Files.Trim(ctx, f, o.PageRanges)
		if err != nil {
			return 0, fmt.Errorf("couldn't pick out the pages: %w", err)
		}
		defer os.Remove(trimmed) // lp copies the file before it returns
		path, o.PageRanges = trimmed, ""
	}
	return s.Cups.Print(ctx, printerID, path, f.OriginalName, LpArgs(o))
}

// cupsGone reports a cancel failure that just means the job is already finished or unknown.
func cupsGone(err error) bool {
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "does not exist") || strings.Contains(m, "not-possible") ||
		strings.Contains(m, "already") || strings.Contains(m, "not found")
}

func (s *Service) Cancel(ctx context.Context, u auth.User, jobID int64) error {
	j, err := s.visible(ctx, u, jobID)
	if err != nil {
		return err
	}
	if j.State != "queued" && j.State != "printing" {
		return ErrNotCancellable
	}
	var cupsID sql.NullInt64
	if err := s.DB.QueryRowContext(ctx, `SELECT cups_job_id FROM jobs WHERE id = ?`, jobID).Scan(&cupsID); err != nil {
		return err
	}
	if cupsID.Valid && j.PrinterID != nil { // no printer means no queue left to cancel in
		if err := s.Cups.Cancel(ctx, *j.PrinterID, int(cupsID.Int64)); err != nil && !cupsGone(err) {
			return err
		}
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE jobs SET state='cancelled', state_reason='', updated_at=?,
		pages_charged = CASE WHEN state = 'queued' THEN 0 ELSE pages_charged END -- not printed yet: give the pages back
		WHERE id = ? AND state IN `+activeStates, s.now().Unix(), jobID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// The poller may have recorded this very cancel (CUPS state 7) first.
		if cur, err := getJob(ctx, s.DB, jobID); err == nil && cur.State == "cancelled" {
			return nil
		}
		return ErrNotCancellable
	}
	s.publish(ctx, jobID)
	if s.OnTerminal != nil {
		s.OnTerminal()
	}
	return nil
}

func (s *Service) Reprint(ctx context.Context, u auth.User, jobID int64) ([]Job, error) {
	j, err := s.visible(ctx, u, jobID)
	if err != nil {
		return nil, err
	}
	if j.PrinterID == nil {
		return nil, ErrPrinterGone
	}
	if j.FileID == nil || !j.FileAvailable {
		return nil, ErrFileGone
	}
	return s.Submit(ctx, u, *j.PrinterID, []string{*j.FileID}, j.Options)
}

// List returns newest-first jobs; `all` only counts for admins. before is a job id for paging.
func (s *Service) List(ctx context.Context, u auth.User, all bool, limit int, before int64) ([]Job, error) {
	if limit <= 0 || limit > defaultLimit {
		limit = defaultLimit
	}
	q, args := selectJobs+` WHERE 1=1`, []any{}
	if !(all && u.IsAdmin()) {
		q += ` AND j.user_id = ?`
		args = append(args, u.ID)
	}
	if before > 0 {
		q += ` AND j.id < ?`
		args = append(args, before)
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY j.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
