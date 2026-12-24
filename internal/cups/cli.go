// Package cups drives the private cupsd through its command-line tools.
package cups

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Runner runs a command without a shell.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
}

// ExecRunner runs commands found on PATH. Env entries ("CUPS_SERVER=...") are added to the process environment.
type ExecRunner struct {
	Env []string
	// Timeout bounds a command whose ctx has no deadline; 0 means DefaultTimeout.
	Timeout time.Duration
}

// DefaultTimeout stops a wedged lp/lpadmin/cancel from hanging a request or startup forever.
const DefaultTimeout = 60 * time.Second

func (r ExecRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if _, ok := ctx.Deadline(); !ok {
		t := r.Timeout
		if t == 0 {
			t = DefaultTimeout
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, t)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 2 * time.Second // a grandchild holding stdout must not block Wait
	cmd.Env = append(os.Environ(), r.Env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

var (
	queueIDRe   = regexp.MustCompile(`^p_[a-z0-9]{8}$`)
	requestIDRe = regexp.MustCompile(`request id is \S+-(\d+) `)
)

// Client wraps the CUPS CLI tools.
type Client struct{ R Runner }

func checkQueue(id string) error {
	if !queueIDRe.MatchString(id) {
		return fmt.Errorf("invalid queue id %q", id)
	}
	return nil
}

// AddQueue creates (or updates) a queue. ppdPath "" means driverless (-m everywhere).
func (c Client) AddQueue(ctx context.Context, id, uri, ppdPath string) error {
	if err := checkQueue(id); err != nil {
		return err
	}
	args := []string{"-p", id, "-E", "-v", uri}
	if ppdPath != "" {
		args = append(args, "-P", ppdPath)
	} else {
		args = append(args, "-m", "everywhere")
	}
	_, err := c.R.Run(ctx, "lpadmin", args...)
	return err
}

// RemoveQueue deletes a queue; a queue that is already gone is not an error.
func (c Client) RemoveQueue(ctx context.Context, id string) error {
	if err := checkQueue(id); err != nil {
		return err
	}
	_, err := c.R.Run(ctx, "lpadmin", "-x", id)
	if err != nil && strings.Contains(err.Error(), "does not exist") {
		return nil
	}
	return err
}

// Print submits file and returns the CUPS job id. The file goes after "--" so a
// name like "-n 99.pdf" can never be read as an option.
func (c Client) Print(ctx context.Context, queue, file, title string, args []string) (int, error) {
	if err := checkQueue(queue); err != nil {
		return 0, err
	}
	argv := append([]string{"-d", queue, "-t", title}, args...)
	argv = append(argv, "--", file)
	out, err := c.R.Run(ctx, "lp", argv...)
	if err != nil {
		return 0, err
	}
	return ParseRequestID(out)
}

// Cancel cancels "queue-id": ids repeat after a cupsd restart, so a bare id could hit another job.
func (c Client) Cancel(ctx context.Context, queue string, cupsJobID int) error {
	if err := checkQueue(queue); err != nil {
		return err
	}
	_, err := c.R.Run(ctx, "cancel", queue+"-"+strconv.Itoa(cupsJobID))
	return err
}

// ParseRequestID extracts the job id from "request id is p_ab12cd34-17 (1 file(s))".
func ParseRequestID(out []byte) (int, error) {
	m := requestIDRe.FindSubmatch(out)
	if m == nil {
		return 0, errors.New("no request id in lp output: " + strings.TrimSpace(string(out)))
	}
	return strconv.Atoi(string(m[1]))
}
