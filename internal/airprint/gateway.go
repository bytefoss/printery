package airprint

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"regexp"
	"strconv"
	"time"
)

const (
	maxDocument = 512 << 20
	maxResponse = 8 << 20
	contentType = "application/ipp"
)

// Jobs is implemented by *jobs.Service.
type Jobs interface {
	RecordNetwork(ctx context.Context, printerID string, cupsID int, title string) error
	NetworkJobPrinter(ctx context.Context, cupsID int) (printerID string, ok bool, err error)
}

// Gateway is the only way from the network to the private cupsd. It has no login, as AirPrint
// has none, so it forwards print operations for shared printers and nothing else. cupsd takes
// the target from the message, not from the URL, so both are checked.
type Gateway struct {
	Shared  func(printerID string) bool // is this printer shared right now
	Jobs    Jobs
	Backend http.RoundTripper     // dials the cupsd socket
	Allowed func(netip.Addr) bool // may this source address print
}

var (
	printerPath = regexp.MustCompile(`^/printers/(p_[a-z0-9]{8})$`)
	jobPath     = regexp.MustCompile(`^/jobs/([1-9][0-9]{0,8})$`)
	printerURI  = regexp.MustCompile(`^(?:ipps?|https?)://[^/?#@\\]+/printers/(p_[a-z0-9]{8})$`)
	jobURI      = regexp.MustCompile(`^(?:ipps?|https?)://[^/?#@\\]+/jobs/([1-9][0-9]{0,8})$`)
)

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if src, err := netip.ParseAddrPort(r.RemoteAddr); err != nil || !g.Allowed(src.Addr()) {
		http.Error(w, "local network only", http.StatusForbidden)
		return
	}
	pid, job := "", 0
	if m := printerPath.FindStringSubmatch(r.URL.Path); m != nil && g.Shared(m[1]) {
		pid = m[1]
	} else if m := jobPath.FindStringSubmatch(r.URL.Path); m != nil {
		job, _ = strconv.Atoi(m[1])
	}
	if (pid == "" && job == 0) || r.Method != http.MethodPost || r.Header.Get("Content-Type") != contentType {
		http.NotFound(w, r)
		return
	}
	if len(r.Host) > 255 {
		http.Error(w, "bad host", http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxDocument)
	head, q, err := readRequest(r.Body)
	if err != nil {
		http.Error(w, errBadIPP.Error(), http.StatusBadRequest)
		return
	}

	switch q.Op {
	case opPrintJob, opCreateJob, opValidateJob, opGetPrinterAttrs, opIdentifyPrinter, opGetJobs:
		if pid == "" || len(q.PrinterURIs) != 1 || uriID(printerURI, q.PrinterURIs[0]) != pid {
			answer(w, q, statusNotFound)
			return
		}
		if q.Op == opGetJobs { // the queue holds everyone's document names
			answer(w, q, statusOK)
			return
		}
	case opSendDocument, opCancelJob, opGetJobAttrs, opCloseJob:
		p, ok, err := g.jobTarget(r.Context(), q, job)
		if err != nil {
			slog.Error("airprint: job lookup", "err", err)
			http.Error(w, "internal error", http.StatusBadGateway)
			return
		}
		if !ok || (pid != "" && p != pid) {
			answer(w, q, statusNotFound)
			return
		}
		pid = p
	default:
		answer(w, q, statusNotSupported)
		return
	}
	g.forward(w, r, head, q, pid)
}

// jobTarget returns the shared printer a job request is about. The message must name exactly one
// job, it must have come through this gateway, and any printer it names must be that job's.
func (g *Gateway) jobTarget(ctx context.Context, q request, fromPath int) (string, bool, error) {
	ids := map[int]bool{}
	if fromPath != 0 {
		ids[fromPath] = true
	}
	for _, id := range q.JobIDs {
		ids[id] = true
	}
	for _, u := range q.JobURIs {
		n, _ := strconv.Atoi(uriID(jobURI, u)) // 0 (never a job) when it doesn't match
		ids[n] = true
	}
	if len(ids) != 1 || len(q.JobIDs)+len(q.JobURIs) == 0 {
		return "", false, nil
	}
	for id := range ids {
		p, ok, err := g.Jobs.NetworkJobPrinter(ctx, id)
		if err != nil || !ok || !g.Shared(p) {
			return "", false, err
		}
		for _, u := range q.PrinterURIs {
			if uriID(printerURI, u) != p {
				return "", false, nil
			}
		}
		return p, true, nil
	}
	return "", false, nil
}

func uriID(re *regexp.Regexp, uri string) string {
	if m := re.FindStringSubmatch(uri); m != nil {
		return m[1]
	}
	return ""
}

func answer(w http.ResponseWriter, q request, status uint16) {
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(reply(q, status))
}

type body struct {
	io.Reader
	io.Closer
}

func (g *Gateway) forward(w http.ResponseWriter, r *http.Request, head []byte, q request, pid string) {
	host := r.Host
	r.Body = body{io.MultiReader(bytes.NewReader(head), r.Body), r.Body}
	// Without the client's cancellation: cupsd may accept a job just as the phone hangs up, and
	// that job must still be recorded.
	r = r.WithContext(context.WithoutCancel(r.Context()))
	(&httputil.ReverseProxy{
		Transport: g.Backend,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host, p.Out.Host = "http", "localhost", "localhost"
			p.Out.URL.RawQuery = ""
			for _, h := range []string{"Authorization", "Cookie", "Expect", "Accept-Encoding"} {
				p.Out.Header.Del(h)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("cupsd answered HTTP %d", resp.StatusCode)
			}
			b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
			resp.Body.Close()
			if err != nil {
				return err
			}
			if len(b) > maxResponse {
				return errors.New("cupsd's answer is too large")
			}
			out, jobID, err := rewriteResponse(b, host, UUID(pid))
			if err != nil {
				return err
			}
			accepted := b[2] == 0 // statuses below 0x0100 are successful
			if accepted && jobID > 0 && (q.Op == opPrintJob || q.Op == opCreateJob) {
				if err := g.Jobs.RecordNetwork(r.Context(), pid, jobID, q.Title); err != nil {
					return fmt.Errorf("record job: %w", err)
				}
			}
			resp.Header = http.Header{"Content-Type": {contentType}, "Content-Length": {strconv.Itoa(len(out))}}
			resp.Body, resp.ContentLength, resp.TransferEncoding = io.NopCloser(bytes.NewReader(out)), int64(len(out)), nil
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			slog.Warn("airprint gateway", "err", err)
			http.Error(w, "printing is not available", http.StatusBadGateway)
		},
	}).ServeHTTP(w, r)
}

// SocketTransport talks HTTP to cupsd over its Unix socket.
func SocketTransport(socket string) http.RoundTripper {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
		},
		DisableCompression:    true,
		DisableKeepAlives:     true, // a reused connection that cupsd just closed would lose a document
		ResponseHeaderTimeout: 2 * time.Minute,
	}
}

// LocalAddr reports whether a belongs to the local network: a private, loopback or link-local
// address, or one inside nets (the host's own subnets; phones often use public IPv6 at home).
func LocalAddr(a netip.Addr, nets []netip.Prefix) bool {
	a = a.Unmap().WithZone("")
	if a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return true
	}
	for _, n := range nets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

// HostNets returns the subnets of the host's network interfaces.
func HostNets() (out []netip.Prefix) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		slog.Warn("airprint: read interface addresses", "err", err)
	}
	for _, a := range addrs {
		if p, err := netip.ParsePrefix(a.String()); err == nil {
			out = append(out, p)
		}
	}
	return out
}
