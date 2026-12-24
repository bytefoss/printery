package cups

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	ipp "github.com/phin1x/go-ipp"
	"github.com/stretchr/testify/require"
)

type call struct {
	name string
	args []string
}

type fakeRunner struct {
	calls []call
	out   []byte
	err   error
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, call{name, args})
	return f.out, f.err
}

func (f *fakeRunner) argv() []string {
	c := f.calls[0]
	return append([]string{c.name}, c.args...)
}

func TestAddQueueArgs(t *testing.T) {
	f := &fakeRunner{}
	require.NoError(t, Client{R: f}.AddQueue(context.Background(), "p_ab12cd34", "ipp://10.0.0.5/ipp/print", ""))
	require.Equal(t, []string{"lpadmin", "-p", "p_ab12cd34", "-E", "-v", "ipp://10.0.0.5/ipp/print", "-m", "everywhere"}, f.argv())
}

func TestAddQueueWithPPD(t *testing.T) {
	f := &fakeRunner{}
	require.NoError(t, Client{R: f}.AddQueue(context.Background(), "p_ab12cd34", "ipp://10.0.0.5/ipp/print", "/data/ppd/p_ab12cd34.ppd"))
	require.Equal(t, []string{"lpadmin", "-p", "p_ab12cd34", "-E", "-v", "ipp://10.0.0.5/ipp/print", "-P", "/data/ppd/p_ab12cd34.ppd"}, f.argv())
}

func TestInvalidQueueIDRunsNothing(t *testing.T) {
	f := &fakeRunner{}
	c := Client{R: f}
	ctx := context.Background()
	for _, id := range []string{"", "-x", "p_AB12CD34", "p_ab12cd3", "p_ab12cd345", "p_ab12cd3;"} {
		require.Error(t, c.AddQueue(ctx, id, "ipp://h/", ""), id)
		require.Error(t, c.RemoveQueue(ctx, id), id)
		_, err := c.Print(ctx, id, "f.pdf", "t", nil)
		require.Error(t, err, id)
	}
	require.Empty(t, f.calls)
}

func TestParseRequestID(t *testing.T) {
	id, err := ParseRequestID([]byte("request id is p_ab12cd34-17 (1 file(s))\n"))
	require.NoError(t, err)
	require.Equal(t, 17, id)
	_, err = ParseRequestID([]byte("lp: error - no default destination"))
	require.Error(t, err)
}

func TestPrintPassesFileAfterDoubleDash(t *testing.T) {
	f := &fakeRunner{out: []byte("request id is p_ab12cd34-5 (1 file(s))\n")}
	id, err := Client{R: f}.Print(context.Background(), "p_ab12cd34", "-n 99.pdf", "My job", []string{"-n", "2"})
	require.NoError(t, err)
	require.Equal(t, 5, id)
	require.Equal(t, []string{"lp", "-d", "p_ab12cd34", "-t", "My job", "-n", "2", "--", "-n 99.pdf"}, f.argv())
}

func TestRemoveQueueMissingIsOK(t *testing.T) {
	f := &fakeRunner{err: errors.New("lpadmin: The printer or class does not exist.")}
	require.NoError(t, Client{R: f}.RemoveQueue(context.Background(), "p_ab12cd34"))
	f.err = errors.New("lpadmin: boom")
	require.Error(t, Client{R: f}.RemoveQueue(context.Background(), "p_ab12cd34"))
}

func TestCancelArgs(t *testing.T) {
	f := &fakeRunner{}
	require.NoError(t, Client{R: f}.Cancel(context.Background(), "p_ab12cd34", 17))
	require.Equal(t, []string{"cancel", "p_ab12cd34-17"}, f.argv())
}

func TestJobFromAttributes(t *testing.T) {
	attr := func(v ...any) []ipp.Attribute {
		var out []ipp.Attribute
		for _, x := range v {
			out = append(out, ipp.Attribute{Value: x})
		}
		return out
	}
	j, ok := jobFromAttributes(ipp.Attributes{
		"job-id":                    attr(17),
		"job-state":                 attr(6),
		"job-state-reasons":         attr("printer-stopped", "job-hold-until-specified"),
		"job-printer-state-message": attr("Out of paper"),
		"job-printer-state-reasons": attr("media-empty-error"),
		"job-printer-uri":           attr("ipp://localhost/printers/p_ab12cd34"),
	})
	require.True(t, ok)
	require.Equal(t, CupsJob{ID: 17, Queue: "p_ab12cd34", State: 6,
		Reasons: []string{"printer-stopped", "job-hold-until-specified"}, Message: "Out of paper",
		PrinterReasons: []string{"media-empty-error"}}, j)

	_, ok = jobFromAttributes(ipp.Attributes{"job-state": attr(9)})
	require.False(t, ok)
}

func TestExecRunnerTimesOut(t *testing.T) {
	r := ExecRunner{Env: []string{"HELPER_MODE=sleep"}, Timeout: 200 * time.Millisecond}
	start := time.Now()
	_, err := r.Run(context.Background(), os.Args[0], "-test.run=^TestHelperProcess$")
	require.Error(t, err)
	require.Less(t, time.Since(start), 10*time.Second)
}

// cupsd rejects Get-Jobs whose attributes-natural-language is "en-US" (go-ipp's default).
func TestGetJobsRequestUsesLowercaseLanguage(t *testing.T) {
	b, err := getJobsRequest().Encode()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte("en-us")) || bytes.Contains(b, []byte("en-US")) {
		t.Fatalf("request does not carry natural language en-us: %q", b)
	}
}
