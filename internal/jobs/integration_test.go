//go:build integration

package jobs

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/cups"
	"github.com/bytefoss/printery/internal/db"
	"github.com/bytefoss/printery/internal/files"
	"github.com/bytefoss/printery/internal/ipp"
	"github.com/bytefoss/printery/internal/printers"
)

const testSocket = "/run/cups/cups.sock"

func onePagePDF() []byte {
	objs := []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]>>",
	}
	out := "%PDF-1.4\n"
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = len(out)
		out += fmt.Sprintf("%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := len(out)
	out += fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		out += fmt.Sprintf("%010d 00000 n \n", o)
	}
	return []byte(out + fmt.Sprintf("trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref))
}

// startCupsd runs the real cupsd with docker/cupsd.conf until the test ends.
func startCupsd(t *testing.T) context.Context {
	t.Helper()
	conf, err := filepath.Abs("../../docker/cupsd.conf")
	require.NoError(t, err)
	sup := &cups.Supervisor{Socket: testSocket, Cmd: func() *exec.Cmd {
		c := exec.Command("cupsd", "-f", "-c", conf)
		c.Stderr = os.Stderr
		return c
	}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); time.Sleep(time.Second) })
	require.NoError(t, sup.Start(ctx))
	return ctx
}

// startPrinter runs a fake printer at ipp://localhost:8631/ipp/print.
func startPrinter(t *testing.T) *exec.Cmd {
	t.Helper()
	pr := exec.Command("ippeveprinter", "-r", "off", "-p", "8631", "-f", "application/pdf", "Test Printer")
	require.NoError(t, pr.Start())
	t.Cleanup(func() { _ = pr.Process.Kill(); _ = pr.Wait() })
	require.Eventually(t, func() bool {
		c, err := net.DialTimeout("tcp", "127.0.0.1:8631", time.Second)
		if err == nil {
			c.Close()
		}
		return err == nil
	}, 10*time.Second, 200*time.Millisecond)
	return pr
}

// Needs cupsd and ippeveprinter (container test target). NOT RUN on the Windows dev machine.
func TestSubmitToDoneAndPrinterDown(t *testing.T) {
	ctx := startCupsd(t)
	pr := startPrinter(t)

	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	require.NoError(t, err)
	defer d.Close()
	client := &cups.Client{R: cups.ExecRunner{Env: []string{"CUPS_SERVER=" + testSocket}}}
	ps := &printers.Service{DB: d, Cups: client,
		Query: func(context.Context, string) (ipp.Capabilities, error) {
			return ipp.Capabilities{MakeModel: "ippeve"}, nil
		},
		QueryStatus: ipp.QueryStatus,
		CupsPPDDir:  t.TempDir(), PPDCacheDir: t.TempDir()}
	p, err := ps.Add(ctx, "Test", "ipp://localhost:8631/ipp/print")
	require.NoError(t, err)

	dir := t.TempDir()
	pdf := filepath.Join(dir, "a.pdf")
	require.NoError(t, os.WriteFile(pdf, onePagePDF(), 0o644))
	_, err = d.Exec(`INSERT INTO users(id,username,password_hash,role,created_at) VALUES(1,'u','x','user',1)`)
	require.NoError(t, err)
	_, err = d.Exec(`INSERT INTO files(id,user_id,original_name,kind,size,pages,path,print_path,created_at)
		VALUES('f1',1,'a.pdf','pdf',1,1,?,?,1)`, pdf, pdf)
	require.NoError(t, err)

	hub := NewHub()
	svc := &Service{DB: d, Printers: ps, Files: &files.Store{DB: d}, Cups: client, Hub: hub}
	poller := &Poller{DB: d, Lister: cups.IPPJobLister{Socket: testSocket}, Hub: hub, Interval: time.Second,
		Reachable: func(ctx context.Context, id string) bool {
			_, err := ps.Status(ctx, id)
			return !errors.Is(err, ipp.ErrUnreachable)
		}}
	go poller.Run(ctx)

	u := auth.User{ID: 1, Username: "u", Role: "user"}
	wait := func(id int64, d time.Duration, ok func(Job) bool) Job {
		var j Job
		require.Eventually(t, func() bool { j, _ = getJob(ctx, svc.DB, id); return ok(j) }, d, 500*time.Millisecond, "job %d stuck in %q", id, j.State)
		return j
	}

	js, err := svc.Submit(ctx, u, p.ID, []string{"f1"}, Options{})
	require.NoError(t, err)
	wait(js[0].ID, 30*time.Second, func(j Job) bool { return j.State == "done" })

	require.NoError(t, pr.Process.Kill())
	_, _ = pr.Process.Wait()
	js, err = svc.Submit(ctx, u, p.ID, []string{"f1"}, Options{})
	require.NoError(t, err)
	wait(js[0].ID, 60*time.Second, func(j Job) bool { return j.State == "queued" && j.Reason == waitingReason })

	pr = startPrinter(t)
	wait(js[0].ID, 90*time.Second, func(j Job) bool { return j.State == "done" })

	// Switched off halfway: ippeveprinter takes about ten seconds for a job.
	js, err = svc.Submit(ctx, u, p.ID, []string{"f1"}, Options{})
	require.NoError(t, err)
	wait(js[0].ID, 30*time.Second, func(j Job) bool { return j.State == "printing" })
	time.Sleep(3 * time.Second)
	require.NoError(t, pr.Process.Kill())
	_, _ = pr.Process.Wait()
	wait(js[0].ID, 60*time.Second, func(j Job) bool { return j.State == "queued" && j.Reason == waitingReason })
}
