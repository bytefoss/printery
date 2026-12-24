package jobs

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/cups"
)

type fakeLister struct {
	mu    sync.Mutex
	jobs  []cups.CupsJob
	err   error
	calls int
}

func (f *fakeLister) Jobs(context.Context) ([]cups.CupsJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.jobs, f.err
}

func (f *fakeLister) set(j ...cups.CupsJob) { f.mu.Lock(); f.jobs = j; f.mu.Unlock() }
func (f *fakeLister) n() int                { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }

// submitOne queues one job (cups id 101, 102, ...) and returns it.
func submitOne(t *testing.T, e *env) Job {
	t.Helper()
	id := "f" + time.Now().Format("150405.000000000")
	e.addFile(t, id, e.alice, 1)
	js, err := e.svc.Submit(context.Background(), e.alice, e.pid, []string{id}, Options{})
	require.NoError(t, err)
	return js[0]
}

func state(t *testing.T, e *env, id int64) Job {
	j, err := getJob(context.Background(), e.svc.DB, id)
	require.NoError(t, err)
	return j
}

func newPoller(e *env, l cups.JobLister) *Poller {
	return &Poller{DB: e.svc.DB, Lister: l, Hub: e.svc.Hub, Interval: 5 * time.Millisecond}
}

func TestPollerMapsStates(t *testing.T) {
	e := newEnv(t)
	j := submitOne(t, e)
	ch, unsub := e.svc.Hub.Subscribe(e.admin)
	defer unsub()
	l := &fakeLister{}
	terminal := 0
	p := newPoller(e, l)
	p.OnTerminal = func() { terminal++ }
	ctx := context.Background()

	l.set(cups.CupsJob{ID: 101, Queue: e.pid, State: 5})
	require.Equal(t, 1, p.poll(ctx))
	require.Equal(t, "printing", state(t, e, j.ID).State)
	require.Equal(t, 1, p.poll(ctx)) // unchanged: no update, no publish

	l.set(cups.CupsJob{ID: 101, Queue: e.pid, State: 9})
	require.Equal(t, 0, p.poll(ctx))
	require.Equal(t, "done", state(t, e, j.ID).State)
	require.Equal(t, 1, terminal)
	require.Len(t, ch, 2, "one publish per change")
	require.Equal(t, "printing", (<-ch).State)
	require.Equal(t, "done", (<-ch).State)
}

func TestPollerStateTable(t *testing.T) {
	for cupsState, want := range map[int]string{3: "queued", 4: "queued", 5: "printing", 6: "printing", 7: "cancelled", 8: "failed", 9: "done"} {
		e := newEnv(t)
		j := submitOne(t, e)
		p := newPoller(e, &fakeLister{jobs: []cups.CupsJob{{ID: 101, Queue: e.pid, State: cupsState}}})
		p.poll(context.Background())
		require.Equal(t, want, state(t, e, j.ID).State, "cups state %d", cupsState)
	}
}

// The attribute values are what CUPS 2.4 reported with a printer switched off and on again.
func TestPollerPrinterUnreachable(t *testing.T) {
	const gone = "The printer may not exist or is unavailable at this time."
	for name, reasons := range map[string][]string{
		"before sending":     {"none"},
		"while it prints":    {"cups-waiting-for-job-completed"},
		"with a low-ink tip": {"marker-supply-low-warning"}, // CUPS keeps it from the last job
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			j := submitOne(t, e)
			p := newPoller(e, &fakeLister{jobs: []cups.CupsJob{{ID: 101, Queue: e.pid, State: 5, Message: gone, PrinterReasons: reasons}}})
			reachable := false
			p.Reachable = func(_ context.Context, id string) bool { require.Equal(t, e.pid, id); return reachable }
			step := func(wantState, wantReason string) {
				t.Helper()
				require.Equal(t, 1, p.poll(context.Background()))
				got := state(t, e, j.ID)
				require.Equal(t, wantState, got.State)
				require.Equal(t, wantReason, got.Reason)
			}
			step("queued", "") // a busy printer can miss a question or two, so nothing changes yet
			step("queued", "")
			step("queued", "Waiting for the printer. Check that it's on and connected.")
			reachable = true
			step("printing", "") // not CUPS's leftover message
			reachable = false
			step("printing", "") // counting starts again
		})
	}
}

func TestPollerAsksEachPrinterOncePerPoll(t *testing.T) {
	e := newEnv(t)
	submitOne(t, e)
	submitOne(t, e)
	p := newPoller(e, &fakeLister{jobs: []cups.CupsJob{{ID: 101, Queue: e.pid, State: 5}, {ID: 102, Queue: e.pid, State: 5}}})
	asked := 0
	p.Reachable = func(context.Context, string) bool { asked++; return false }
	require.Equal(t, 2, p.poll(context.Background()))
	require.Equal(t, 1, asked)
}

func TestPollerOutOfPaperStaysPrinting(t *testing.T) {
	e := newEnv(t)
	j := submitOne(t, e)
	p := newPoller(e, &fakeLister{jobs: []cups.CupsJob{{ID: 101, Queue: e.pid, State: 5, Message: "Load paper",
		PrinterReasons: []string{"cups-waiting-for-job-completed", "media-empty-error"}}}})
	p.Reachable = func(context.Context, string) bool { return true }
	require.Equal(t, 1, p.poll(context.Background()))
	got := state(t, e, j.ID)
	require.Equal(t, "printing", got.State)
	require.Equal(t, "Load paper", got.Reason)
}

func TestPollerAbortedCarriesReason(t *testing.T) {
	e := newEnv(t)
	j := submitOne(t, e)
	l := &fakeLister{jobs: []cups.CupsJob{{ID: 101, Queue: e.pid, State: 8, Message: "Printer not responding", Reasons: []string{"job-aborted-by-system"}}}}
	newPoller(e, l).poll(context.Background())
	got := state(t, e, j.ID)
	require.Equal(t, "failed", got.State)
	require.Equal(t, "Printer not responding", got.Reason)

	j2 := submitOne(t, e)
	l.set(cups.CupsJob{ID: 102, Queue: e.pid, State: 8, Reasons: []string{"job-aborted-by-system", "processing-to-stop-point"}})
	newPoller(e, l).poll(context.Background())
	require.Equal(t, "job-aborted-by-system, processing-to-stop-point", state(t, e, j2.ID).Reason)
}

func TestPollerLostJob(t *testing.T) {
	e := newEnv(t)
	j := submitOne(t, e)
	p := newPoller(e, &fakeLister{})
	ctx := context.Background()
	require.Equal(t, 1, p.poll(ctx))
	require.Equal(t, 1, p.poll(ctx))
	require.Equal(t, "queued", state(t, e, j.ID).State)
	require.Equal(t, 0, p.poll(ctx))
	got := state(t, e, j.ID)
	require.Equal(t, "failed", got.State)
	require.Equal(t, "lost by print system", got.Reason)
}

func TestPollerMissingCounterResetsWhenSeen(t *testing.T) {
	e := newEnv(t)
	j := submitOne(t, e)
	l := &fakeLister{}
	p := newPoller(e, l)
	ctx := context.Background()
	p.poll(ctx)
	p.poll(ctx)
	l.set(cups.CupsJob{ID: 101, Queue: e.pid, State: 4})
	p.poll(ctx)
	l.set()
	p.poll(ctx)
	p.poll(ctx)
	require.Equal(t, "queued", state(t, e, j.ID).State, "counter restarted after the job reappeared")
}

func TestPollerMatchesQueueAsWellAsID(t *testing.T) {
	e := newEnv(t)
	j := submitOne(t, e)
	l := &fakeLister{jobs: []cups.CupsJob{{ID: 101, Queue: "p_otherque", State: 9}}} // id reused by another queue
	newPoller(e, l).poll(context.Background())
	require.Equal(t, "queued", state(t, e, j.ID).State)
}

func TestPollerListerErrorIsNotMissing(t *testing.T) {
	e := newEnv(t)
	j := submitOne(t, e)
	p := newPoller(e, &fakeLister{err: errors.New("socket closed")})
	for i := 0; i < 5; i++ {
		require.Equal(t, 1, p.poll(context.Background()))
	}
	require.Equal(t, "queued", state(t, e, j.ID).State)
}

func TestPollerDoesNotOverwriteCancel(t *testing.T) {
	e := newEnv(t)
	j := submitOne(t, e)
	require.NoError(t, e.svc.Cancel(context.Background(), e.alice, j.ID))
	l := &fakeLister{jobs: []cups.CupsJob{{ID: 101, Queue: e.pid, State: 9}}}
	newPoller(e, l).poll(context.Background())
	require.Equal(t, "cancelled", state(t, e, j.ID).State)
}

func TestPollerRunIdlesAndWakesOnKick(t *testing.T) {
	e := newEnv(t)
	l := &fakeLister{}
	p := newPoller(e, l)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); p.Run(ctx) }()

	time.Sleep(60 * time.Millisecond)
	require.Equal(t, 0, l.n(), "no active jobs: nothing to ask CUPS")

	j := submitOne(t, e) // submit kicks the hub
	l.set(cups.CupsJob{ID: 101, Queue: e.pid, State: 9})
	require.Eventually(t, func() bool { return state(t, e, j.ID).State == "done" }, 2*time.Second, 5*time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	calls := l.n()
	time.Sleep(60 * time.Millisecond)
	require.Equal(t, calls, l.n(), "idle again once the job is terminal")

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not exit on ctx done")
	}
}

func TestPollerRunPollsImmediatelyForExistingJobs(t *testing.T) {
	e := newEnv(t)
	j := submitOne(t, e)
	<-e.svc.Hub.kick // drop the submit kick: only the startup poll may notice the job
	l := &fakeLister{jobs: []cups.CupsJob{{ID: 101, Queue: e.pid, State: 9}}}
	p := newPoller(e, l)
	p.Interval = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); p.Run(ctx) }()
	require.Eventually(t, func() bool { return state(t, e, j.ID).State == "done" }, 2*time.Second, 5*time.Millisecond)
	cancel()
	<-done
}

type panicLister struct{}

func (panicLister) Jobs(context.Context) ([]cups.CupsJob, error) { panic("job group without job-id") }

func TestPollerSurvivesListerPanic(t *testing.T) {
	e := newEnv(t)
	submitOne(t, e)
	p := newPoller(e, panicLister{})
	require.NotPanics(t, func() { require.Equal(t, 1, p.poll(context.Background())) })
}
