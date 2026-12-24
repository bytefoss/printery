//go:build integration

package airprint

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bytefoss/printery/internal/cups"
	"github.com/bytefoss/printery/internal/testpage"
)

const testSocket = "/run/cups/cups.sock"

// The gateway against the real cupsd and a virtual IPP printer.
func TestGatewayPrintsThroughCupsd(t *testing.T) {
	conf, err := filepath.Abs("../../docker/cupsd.conf")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); time.Sleep(time.Second) })
	sup := &cups.Supervisor{Socket: testSocket, Cmd: func() *exec.Cmd {
		c := exec.Command("cupsd", "-f", "-c", conf)
		c.Stderr = os.Stderr
		return c
	}}
	if err := sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	pr := exec.Command("ippeveprinter", "-r", "off", "-p", "8632", "-f", "application/pdf", "Shared Printer")
	pr.Stderr = os.Stderr
	if err := pr.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pr.Process.Kill(); _ = pr.Wait() })
	for i := 0; ; i++ {
		if c, err := net.DialTimeout("tcp", "127.0.0.1:8632", time.Second); err == nil {
			c.Close()
			break
		}
		if i == 50 {
			t.Fatal("ippeveprinter not up")
		}
		time.Sleep(200 * time.Millisecond)
	}
	client := cups.Client{R: cups.ExecRunner{Env: []string{"CUPS_SERVER=" + testSocket}}}
	if err := client.AddQueue(ctx, shared, "ipp://127.0.0.1:8632/ipp/print", ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.RemoveQueue(context.Background(), shared) })

	jobs := &fakeJobs{}
	srv := httptest.NewServer(&Gateway{Shared: func(id string) bool { return id == shared }, Jobs: jobs,
		Backend: SocketTransport(testSocket), Allowed: func(a netip.Addr) bool { return LocalAddr(a, nil) }})
	defer srv.Close()
	post := func(b []byte) []byte {
		t.Helper()
		resp, err := http.Post(srv.URL+"/printers/"+shared, "application/ipp", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 || len(out) < 8 || out[2] != 0 {
			t.Fatalf("HTTP %d: %q", resp.StatusCode, out)
		}
		return out
	}

	attrs := string(post(newMsg(opGetPrinterAttrs).op().val(0x45, "printer-uri", uri(shared)).end("")))
	if strings.Contains(attrs, "://localhost") || !strings.Contains(attrs, UUID(shared)) {
		t.Fatalf("attributes not rewritten: %q", attrs)
	}
	hidden := newMsg(opPrintJob).op().val(0x45, "printer-uri", uri(shared)).group(2).val(0x45, "printer-uri", uri("other")).end("")
	if resp, err := http.Post(srv.URL+"/printers/"+shared, "application/ipp", bytes.NewReader(hidden)); err != nil || resp.StatusCode != 400 {
		t.Fatalf("hidden target: %v %v", resp, err)
	}
	post(newMsg(opPrintJob).op().val(0x45, "printer-uri", uri(shared)).val(0x42, "job-name", "Shared").
		val(0x49, "document-format", "application/pdf").end(string(testpage.PDF("Shared", time.Now()))))
	if len(jobs.recorded) != 1 || jobs.recorded[0] != shared+" Shared" {
		t.Fatalf("recorded %v", jobs.recorded)
	}
	for i := 0; i < 60; i++ {
		list, err := cups.IPPJobLister{Socket: testSocket}.Jobs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range list {
			if j.Queue == shared && j.State == 9 {
				return
			}
			if j.Queue == shared && j.State > 6 {
				t.Fatalf("job ended in state %d: %s", j.State, j.Message)
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("the shared job never completed")
}
