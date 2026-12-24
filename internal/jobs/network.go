package jobs

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
)

// NetworkOwner labels jobs that arrive through AirPrint re-sharing. It is not a valid
// username, so no account can be mistaken for it.
const NetworkOwner = "Network (AirPrint)"

const maxTitle = 255 // runes

// RecordNetwork adds a job that cupsd accepted from the network, so the poller tracks it.
// If it can't be recorded the CUPS job is cancelled: nothing prints without a trace.
func (s *Service) RecordNetwork(ctx context.Context, printerID string, cupsID int, title string) error {
	ctx = context.WithoutCancel(ctx) // the job exists already, even if the phone hung up
	title = strings.TrimSpace(strings.ToValidUTF8(title, "\ufffd"))
	if title == "" {
		title = "AirPrint document"
	}
	if r := []rune(title); len(r) > maxTitle {
		title = string(r[:maxTitle])
	}
	now := s.now().Unix()
	res, err := s.DB.ExecContext(ctx, `INSERT INTO jobs(owner_label, device_id, cups_job_id, title, options_json,
		pages_charged, state, created_at, updated_at) VALUES(?,?,?,?,'{}',0,'queued',?,?)`,
		NetworkOwner, printerID, cupsID, title, now, now)
	if err != nil {
		if cerr := s.Cups.Cancel(ctx, printerID, cupsID); cerr != nil {
			slog.Error("cancel unrecorded network job", "cups_job", cupsID, "err", cerr)
		}
		return err
	}
	id, _ := res.LastInsertId()
	s.publish(ctx, id)
	s.Hub.Kick()
	return nil
}

// NetworkJobPrinter says which printer a network job belongs to; ok is false for unknown ids and
// for users' own jobs. Only the newest row counts, because CUPS ids restart with a new container.
func (s *Service) NetworkJobPrinter(ctx context.Context, cupsID int) (printerID string, ok bool, err error) {
	var dev, owner sql.NullString
	var user sql.NullInt64
	err = s.DB.QueryRowContext(ctx, `SELECT device_id, owner_label, user_id FROM jobs WHERE cups_job_id = ? ORDER BY id DESC LIMIT 1`,
		cupsID).Scan(&dev, &owner, &user)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return dev.String, dev.Valid && !user.Valid && owner.String == NetworkOwner, nil
}
