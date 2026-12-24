package cups

import (
	"context"
	"fmt"
	"strings"

	ipp "github.com/phin1x/go-ipp"
)

// CupsJob is one job as cupsd reports it. State is the IPP job-state enum (3 pending ... 9 completed).
type CupsJob struct {
	ID      int
	Queue   string
	State   int
	Reasons []string
	Message string
	// PrinterReasons is what the printer reported for this job, such as why it can't be reached.
	PrinterReasons []string
}

type JobLister interface {
	Jobs(ctx context.Context) ([]CupsJob, error)
}

// IPPJobLister reads all jobs over IPP Get-Jobs on the cupsd Unix socket.
type IPPJobLister struct{ Socket string }

func (l IPPJobLister) Jobs(ctx context.Context) ([]CupsJob, error) {
	a := ipp.NewSocketAdapter("localhost", false)
	a.SocketSearchPaths = []string{l.Socket}
	c := ipp.NewIPPClientWithAdapter("printery", a)
	res, err := c.SendRequestContext(ctx, a.GetHttpUri("", nil), getJobsRequest(), nil)
	if err != nil {
		return nil, fmt.Errorf("get-jobs: %w", err)
	}
	jobs := make([]CupsJob, 0, len(res.JobAttributes))
	for _, attrs := range res.JobAttributes {
		if j, ok := jobFromAttributes(attrs); ok {
			jobs = append(jobs, j)
		}
	}
	return jobs, nil
}

// getJobsRequest is go-ipp's GetJobs request with a lowercase natural language: go-ipp sends "en-US",
// which cupsd rejects as client-error-bad-request (RFC 8011 naturalLanguage values are lowercase).
func getJobsRequest() *ipp.Request {
	req := ipp.NewRequest(ipp.OperationGetJobs, 1)
	req.OperationAttributes[ipp.AttributeNaturalLanguage] = "en-us"
	req.OperationAttributes[ipp.AttributePrinterURI] = "ipp://localhost/"
	req.OperationAttributes[ipp.AttributeWhichJobs] = ipp.JobStateFilterAll
	req.OperationAttributes[ipp.AttributeMyJobs] = false
	req.OperationAttributes[ipp.AttributeRequestedAttributes] = []string{
		"job-id", "job-state", "job-state-reasons", "job-printer-state-message", "job-printer-state-reasons", "job-printer-uri"}
	return req
}

func jobFromAttributes(a ipp.Attributes) (CupsJob, bool) {
	id, ok := intAttr(a, "job-id")
	if !ok {
		return CupsJob{}, false
	}
	j := CupsJob{ID: id}
	j.State, _ = intAttr(a, "job-state")
	j.Reasons = stringsAttr(a, "job-state-reasons")
	j.PrinterReasons = stringsAttr(a, "job-printer-state-reasons")
	if v := a["job-printer-state-message"]; len(v) > 0 {
		j.Message, _ = v[0].Value.(string)
	}
	if v := a["job-printer-uri"]; len(v) > 0 {
		uri, _ := v[0].Value.(string)
		j.Queue = uri[strings.LastIndex(uri, "/")+1:]
	}
	return j, true
}

func stringsAttr(a ipp.Attributes, name string) (out []string) {
	for _, v := range a[name] {
		if s, ok := v.Value.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func intAttr(a ipp.Attributes, name string) (int, bool) {
	if v := a[name]; len(v) > 0 {
		n, ok := v[0].Value.(int)
		return n, ok
	}
	return 0, false
}
