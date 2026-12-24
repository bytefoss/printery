//go:build integration

package cups

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	ipp "github.com/phin1x/go-ipp"

	opipp "github.com/bytefoss/printery/internal/ipp"
)

const testSocket = "/run/cups/cups.sock"

// startCupsd runs the real cupsd with docker/cupsd.conf. It returns a func giving the current cupsd command.
func startCupsd(t *testing.T) (*Supervisor, func() *exec.Cmd) {
	t.Helper()
	conf, err := filepath.Abs("../../docker/cupsd.conf")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var cur *exec.Cmd
	s := &Supervisor{
		Socket: testSocket,
		Cmd: func() *exec.Cmd {
			c := exec.Command("cupsd", "-f", "-c", conf)
			c.Stderr = os.Stderr
			mu.Lock()
			cur = c
			mu.Unlock()
			return c
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); time.Sleep(time.Second) }) // let cupsd release the socket for the next test
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	return s, func() *exec.Cmd { mu.Lock(); defer mu.Unlock(); return cur }
}

// miniPDF returns a valid one-page PDF.
func miniPDF() []byte {
	objs := []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>",
		"", // content stream, filled below
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
	}
	stream := "BT /F1 24 Tf 72 700 Td (Printery) Tj ET"
	objs[3] = fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(stream), stream)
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
	out += fmt.Sprintf("trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return []byte(out)
}

func startIPPPrinter(t *testing.T) {
	t.Helper()
	cmd := exec.Command("ippeveprinter", "-r", "off", "-p", "8631", "-f", "application/pdf,image/jpeg,image/png", "Test Printer")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for i := 0; i < 50; i++ {
		if c, err := net.DialTimeout("tcp", "127.0.0.1:8631", time.Second); err == nil {
			c.Close()
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("ippeveprinter did not start")
}

func waitCompleted(t *testing.T, l IPPJobLister, id int) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		jobs, err := l.Jobs(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range jobs {
			if j.ID == id && j.State == 9 {
				return
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("job %d did not complete within 30s", id)
}

func TestCupsRoundTrip(t *testing.T) {
	startCupsd(t)
	startIPPPrinter(t)
	ctx := context.Background()
	cl := Client{R: ExecRunner{Env: []string{"CUPS_SERVER=" + testSocket}}}
	lister := IPPJobLister{Socket: testSocket}

	const q = "p_test0001"
	if err := cl.AddQueue(ctx, q, "ipp://localhost:8631/ipp/print", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.RemoveQueue(ctx, q) })

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "one.pdf"), miniPDF(), 0o644); err != nil {
		t.Fatal(err)
	}
	// A relative name that looks like options: only "--" keeps lp from reading "-n 99" as 99 copies.
	if err := os.WriteFile(filepath.Join(dir, "-n 99.pdf"), miniPDF(), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	id, err := cl.Print(ctx, q, "one.pdf", "round trip", nil)
	if err != nil || id <= 0 {
		t.Fatalf("Print: id=%d err=%v", id, err)
	}
	waitCompleted(t, lister, id)

	before, err := lister.Jobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hid, err := cl.Print(ctx, q, "-n 99.pdf", "hostile name", nil)
	if err != nil || hid <= 0 {
		t.Fatalf("Print hostile name: id=%d err=%v", hid, err)
	}
	waitCompleted(t, lister, hid)
	after, err := lister.Jobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(after)-len(before) != 1 {
		t.Fatalf("hostile file made %d jobs, want 1", len(after)-len(before))
	}
	if n := jobCopies(t, hid); n != 1 {
		t.Fatalf("hostile file job has %d copies, want 1", n)
	}

	if err := cl.RemoveQueue(ctx, q); err != nil {
		t.Fatal(err)
	}
}

func TestSupervisorRestartsCupsd(t *testing.T) {
	s, cur := startCupsd(t)
	first := cur()
	if err := first.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cur() != first && s.Healthy() == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("cupsd was not restarted and healthy within 5s")
}

// jobCopies asks cupsd for the "copies" attribute of one job.
func jobCopies(t *testing.T, id int) int {
	t.Helper()
	a := ipp.NewSocketAdapter("localhost", false)
	a.SocketSearchPaths = []string{testSocket}
	c := ipp.NewIPPClientWithAdapter("printery", a)
	res, err := c.GetJobsContext(context.Background(), "", "", ipp.JobStateFilterAll, false, 0, 0, []string{"copies"})
	if err != nil {
		t.Fatal(err)
	}
	for jid, attrs := range res {
		if jid == id {
			if n, ok := intAttr(attrs, "copies"); ok {
				return n
			}
			t.Fatalf("job %d has no copies attribute: %v", id, attrs)
		}
	}
	t.Fatalf("job %d not in Get-Jobs", id)
	return 0
}

func TestQueryCapabilitiesFromIppeveprinter(t *testing.T) {
	startIPPPrinter(t)
	caps, err := opipp.Query(context.Background(), "ipp://localhost:8631/ipp/print")
	if err != nil {
		t.Fatal(err)
	}
	if len(caps.Media) == 0 || len(caps.DocumentFormats) == 0 {
		t.Fatalf("empty capabilities: %+v", caps)
	}
}

// slowPrinter forwards 127.0.0.1:8633 to ippeveprinter, holding back each connection for delay.
func slowPrinter(t *testing.T, delay time.Duration) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:8633")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				time.Sleep(delay)
				p, err := net.Dial("tcp", "127.0.0.1:8631")
				if err != nil {
					return
				}
				defer p.Close()
				go func() { _, _ = io.Copy(p, c) }()
				_, _ = io.Copy(c, p)
			}()
		}
	}()
}

// CUPS 2.4.2 (Debian 12) answers lpadmin before a driverless queue is set up; removing the queue
// meanwhile frees memory its setup thread still uses, and cupsd crashes. 2.4.10 (Debian 13) waits.
func TestRemoveRightAfterAddingSlowPrinter(t *testing.T) {
	_, cur := startCupsd(t)
	startIPPPrinter(t)
	slowPrinter(t, 500*time.Millisecond)
	ctx := context.Background()
	cl := Client{R: ExecRunner{Env: []string{"CUPS_SERVER=" + testSocket}}}
	first := cur()
	for i := 0; i < 10; i++ {
		q := fmt.Sprintf("p_slow%04d", i)
		if err := cl.AddQueue(ctx, q, "ipp://127.0.0.1:8633/ipp/print", ""); err != nil {
			t.Fatal(err)
		}
		// cupsd keeps its files next to the cupsd.conf it was given.
		if _, err := os.Stat("../../docker/ppd/" + q + ".ppd"); err != nil {
			t.Errorf("round %d: added before it was set up: %v", i, err)
		}
		if err := cl.RemoveQueue(ctx, q); err != nil {
			t.Errorf("round %d: remove: %v", i, err)
		}
		time.Sleep(1500 * time.Millisecond) // a setup still running would finish in here
		if cur() != first {
			t.Fatalf("round %d: cupsd crashed", i)
		}
	}
}
