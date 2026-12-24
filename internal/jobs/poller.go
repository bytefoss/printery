package jobs

import (
	"context"
	"database/sql"
	"log/slog"
	"strings"
	"time"

	"github.com/bytefoss/printery/internal/cups"
)

const missingLimit = 3

// awayLimit is how many polls in a row a printer must not answer; a busy one can miss a few.
const awayLimit = 3

const waitingReason = "Waiting for the printer. Check that it's on and connected."

// Poller copies CUPS job state into the jobs table. It only ticks while jobs are active.
type Poller struct {
	DB         *sql.DB
	Lister     cups.JobLister
	Hub        *Hub
	Interval   time.Duration // default 2s
	OnTerminal func()        // may be nil
	// Reachable asks a printer whether it answers; nil assumes it does.
	Reachable func(ctx context.Context, printerID string) bool
	Now       func() time.Time

	missing map[int64]int  // job row id -> consecutive polls CUPS did not list it
	away    map[string]int // printer id -> consecutive polls it did not answer
}

func (p *Poller) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Run polls until ctx is done: immediately (jobs may be active from before a restart),
// then every Interval while any job is active, otherwise only when the Hub kicks it.
func (p *Poller) Run(ctx context.Context) {
	every := p.Interval
	if every <= 0 {
		every = 2 * time.Second
	}
	for {
		active := p.poll(ctx)
		var tick <-chan time.Time
		var t *time.Timer
		if active > 0 {
			t = time.NewTimer(every)
			tick = t.C
		}
		select {
		case <-ctx.Done():
			if t != nil {
				t.Stop()
			}
			return
		case <-p.Hub.kick:
		case <-tick:
		}
		if t != nil {
			t.Stop()
		}
	}
}

type activeJob struct {
	id           int64
	userID       *int64
	cupsID       int
	queue, state string
	reason       string
}

// poll runs one pass and returns how many jobs are still active. A panic (go-ipp can
// panic on odd Get-Jobs replies) is logged and the poller keeps ticking.
func (p *Poller) poll(ctx context.Context) (active int) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("poller: panic", "panic", r)
			active = 1
		}
	}()
	return p.pollOnce(ctx)
}

func (p *Poller) pollOnce(ctx context.Context) int {
	rows, err := p.DB.QueryContext(ctx, `SELECT id, user_id, cups_job_id, device_id, state, COALESCE(state_reason,'')
		FROM jobs WHERE state IN `+activeStates+` AND cups_job_id IS NOT NULL AND device_id IS NOT NULL`)
	if err != nil {
		if ctx.Err() != nil {
			return 0
		}
		slog.Error("poller: list active jobs", "err", err)
		return 1 // keep ticking; the DB may recover
	}
	var act []activeJob
	for rows.Next() {
		var a activeJob
		if err := rows.Scan(&a.id, &a.userID, &a.cupsID, &a.queue, &a.state, &a.reason); err != nil {
			slog.Error("poller: scan", "err", err)
			continue
		}
		act = append(act, a)
	}
	rows.Close()
	if len(act) == 0 {
		p.missing, p.away = nil, nil
		return 0
	}
	cj, err := p.Lister.Jobs(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("poller: get-jobs", "err", err)
		}
		return len(act) // can't tell anything; don't count it as missing
	}
	type key struct {
		queue string
		id    int
	}
	byKey := make(map[key]cups.CupsJob, len(cj))
	for _, c := range cj {
		byKey[key{c.Queue, c.ID}] = c
	}
	if p.missing == nil {
		p.missing = map[int64]int{}
	}
	remaining, terminal := 0, false
	seen := map[int64]bool{}
	away := map[string]int{} // printers asked in this poll
	for _, a := range act {
		seen[a.id] = true
		state, reason := a.state, a.reason
		c, ok := byKey[key{a.queue, a.cupsID}]
		if ok {
			delete(p.missing, a.id)
			var known bool
			if state, reason, known = mapState(c); !known {
				remaining++
				continue
			}
			if c.State == 5 {
				// shortcut: a printer that is off holds up the poll while it is asked, ask side by
				// side if that shows with many printers.
				if _, asked := away[a.queue]; !asked && p.Reachable != nil {
					away[a.queue] = 0
					if !p.Reachable(ctx, a.queue) {
						away[a.queue] = p.away[a.queue] + 1
					}
				}
				if n := away[a.queue]; n > 0 && n < awayLimit {
					state, reason = a.state, a.reason // not certain yet: change nothing
				} else {
					state, reason = processing(c, n > 0)
				}
			}
		} else if p.missing[a.id]++; p.missing[a.id] >= missingLimit {
			state, reason = "failed", "lost by print system"
		}
		if state == a.state && reason == a.reason {
			remaining++
			continue
		}
		res, err := p.DB.ExecContext(ctx, `UPDATE jobs SET state=?, state_reason=?, updated_at=? WHERE id=? AND state IN `+activeStates,
			state, reason, p.now().Unix(), a.id)
		if err != nil {
			slog.Error("poller: update job", "id", a.id, "err", err)
			remaining++
			continue
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue // cancelled meanwhile
		}
		if j, err := getJob(ctx, p.DB, a.id); err == nil {
			p.Hub.Publish(a.userID, j)
		}
		if state == "queued" || state == "printing" {
			remaining++
		} else {
			terminal = true
			delete(p.missing, a.id)
		}
	}
	p.away = away
	for id := range p.missing {
		if !seen[id] {
			delete(p.missing, id)
		}
	}
	if terminal && p.OnTerminal != nil {
		p.OnTerminal()
	}
	return remaining
}

// processing tells a job that prints from one whose printer is away. CUPS calls both "processing"
// and has no reason keyword for the second, so the printer's own answer decides.
func processing(c cups.CupsJob, away bool) (state, reason string) {
	if away {
		return "queued", waitingReason
	}
	for _, r := range c.PrinterReasons {
		// Only a real problem's message is worth showing. CUPS keeps others after they are over.
		if r != "none" && !strings.HasPrefix(r, "cups-") && !strings.HasSuffix(r, "-warning") && !strings.HasSuffix(r, "-report") {
			return "printing", c.Message
		}
	}
	return "printing", ""
}

// mapState turns a CUPS job into our state and reason; known=false for states we don't track.
func mapState(c cups.CupsJob) (state, reason string, known bool) {
	switch c.State {
	case 3, 4:
		return "queued", c.Message, true
	case 5, 6:
		return "printing", c.Message, true
	case 7:
		return "cancelled", "", true
	case 8:
		if c.Message != "" {
			return "failed", c.Message, true
		}
		return "failed", strings.Join(c.Reasons, ", "), true
	case 9:
		return "done", "", true
	}
	return "", "", false
}
