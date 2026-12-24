// Package discovery finds network printers and scanners by browsing mDNS from Go.
package discovery

import (
	"context"
	"errors"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/brutella/dnssd"
)

// Found is one advertised device. URI is its IPP printer, ScanURI its eSCL scanner; either may be empty.
type Found struct {
	Name, Host string
	Port       int
	UUID, URI  string
	ScanURI    string
	Secure     bool
}

// Browser lists printers and scanners advertised on the LAN.
type Browser interface {
	Browse(ctx context.Context, d time.Duration) ([]Found, error)
}

// DNSSDBrowser browses the IPP and eSCL service types with brutella/dnssd.
type DNSSDBrowser struct{}

const defaultBrowse = 4 * time.Second

// Browse returns what it heard when d elapses or ctx ends; timing out is not an error.
// dnssd opens its multicast socket with port reuse (SO_REUSEADDR/PORT), so this
// coexists with an avahi-daemon already bound to 5353 on the host.
func (DNSSDBrowser) Browse(ctx context.Context, d time.Duration) ([]Found, error) {
	if d <= 0 {
		d = defaultBrowse
	}
	// dnssd's readers only exit on context.Canceled; a deadline-derived ctx makes them
	// hot-spin forever. So end the lookup by cancel only, from the timer or the parent.
	parent := ctx
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer time.AfterFunc(d, cancel).Stop()
	defer context.AfterFunc(parent, cancel)()

	var (
		mu       sync.Mutex
		out      []Found
		wg       sync.WaitGroup
		services = []struct {
			typ    string
			found  func(name, host string, ips []net.IP, port int, txt map[string]string, secure bool) Found
			secure bool
		}{
			{"_ipp._tcp.local.", foundFromEntry, false}, {"_ipps._tcp.local.", foundFromEntry, true},
			{"_uscan._tcp.local.", scanFromEntry, false}, {"_uscans._tcp.local.", scanFromEntry, true},
		}
		errs = make([]error, len(services))
	)
	for i, svc := range services {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = dnssd.LookupType(ctx, svc.typ, func(e dnssd.BrowseEntry) {
				f := svc.found(e.Name, e.Host, e.IPs, e.Port, e.Text, svc.secure)
				mu.Lock()
				out = append(out, f)
				mu.Unlock()
			}, func(dnssd.BrowseEntry) {})
		}()
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
			return nil, err
		}
	}
	return out, nil
}

// foundFromEntry turns one mDNS record into a Found, building the printer URI.
func foundFromEntry(name, host string, ips []net.IP, port int, txt map[string]string, secure bool) Found {
	if port == 0 {
		port = 631
	}
	h, uriHost := pickHost(host, ips)
	rp := strings.TrimLeft(txtGet(txt, "rp"), "/")
	if rp == "" {
		rp = "ipp/print"
	}
	scheme := "ipp"
	if secure {
		scheme = "ipps"
	}
	return Found{
		Name: name, Host: h, Port: port, Secure: secure,
		UUID: txtGet(txt, "UUID"),
		URI:  scheme + "://" + uriHost + ":" + strconv.Itoa(port) + "/" + rp,
	}
}

// scanFromEntry does the same for a scanner; rs is the eSCL resource path.
func scanFromEntry(name, host string, ips []net.IP, port int, txt map[string]string, secure bool) Found {
	scheme, def := "http", 80
	if secure {
		scheme, def = "https", 443
	}
	if port == 0 {
		port = def
	}
	h, uriHost := pickHost(host, ips)
	rs := strings.Trim(txtGet(txt, "rs"), "/")
	if rs == "" {
		rs = "eSCL"
	}
	return Found{
		Name: name, Host: h, Port: port, Secure: secure,
		UUID:    txtGet(txt, "UUID"),
		ScanURI: scheme + "://" + uriHost + ":" + strconv.Itoa(port) + "/" + rs,
	}
}

// pickHost prefers an IPv4 address, then the host name; uriHost has IPv6 in brackets.
func pickHost(host string, ips []net.IP) (h, uriHost string) {
	h = strings.TrimSuffix(host, ".")
	for _, ip := range ips {
		if ip.To4() != nil {
			h = ip.String()
			break
		}
	}
	if h == "" && len(ips) > 0 {
		h = ips[0].String()
	}
	uriHost = h
	if strings.Contains(h, ":") {
		uriHost = "[" + h + "]"
	}
	return h, uriHost
}

func txtGet(txt map[string]string, key string) string {
	for k, v := range txt {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

// NormUUID lower-cases a UUID and strips any urn:uuid: prefix.
func NormUUID(u string) string {
	u = strings.ToLower(strings.TrimSpace(u))
	return strings.TrimPrefix(u, "urn:uuid:")
}

// Merge returns one Found per device, sorted by Name. A scanner joins the printer with its UUID,
// else the only printer on its host.
func Merge(in []Found) []Found {
	var prints, scans []Found
	for _, f := range in {
		if f.ScanURI != "" {
			scans = append(scans, f)
		} else {
			prints = append(prints, f)
		}
	}
	out := dedupe(prints)
	printers := len(out)
	for _, s := range dedupe(scans) {
		if i := PrinterOf(s, out[:printers]); i >= 0 && out[i].ScanURI == "" {
			out[i].ScanURI = s.ScanURI
		} else {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].URI+out[i].ScanURI < out[j].URI+out[j].ScanURI
	})
	return out
}

// PrinterOf returns the index in ps of the device that scan record s belongs to, or -1: the one with
// its UUID, else the only one on its host. With several there, guessing could pick the wrong one.
func PrinterOf(s Found, ps []Found) int {
	byHost, n := -1, 0
	for i, p := range ps {
		if u := NormUUID(s.UUID); u != "" && NormUUID(p.UUID) == u {
			return i
		}
		if strings.EqualFold(p.Host, s.Host) {
			byHost = i
			n++
		}
	}
	if n == 1 {
		return byHost
	}
	return -1
}

// dedupe collapses records by UUID, else by host, preferring the TLS one.
func dedupe(in []Found) []Found {
	best := map[string]Found{}
	for _, f := range in {
		key := "h:" + strings.ToLower(f.Host)
		if u := NormUUID(f.UUID); u != "" {
			key = "u:" + u
		}
		if cur, ok := best[key]; !ok || (f.Secure && !cur.Secure) {
			best[key] = f
		}
	}
	out := make([]Found, 0, len(best))
	for _, f := range best {
		out = append(out, f)
	}
	return out
}
