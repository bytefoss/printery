// Package escl talks to network scanners over eSCL (AirScan): capabilities, status and scan jobs.
package escl

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/bytefoss/printery/internal/ipp"
)

var (
	// ErrUnreachable marks network-level failures and hosts that don't speak eSCL.
	ErrUnreachable = errors.New("couldn't reach the scanner")
	ErrBusy        = errors.New("the scanner is busy")
	ErrFeederEmpty = errors.New("the feeder is empty")
	ErrJam         = errors.New("paper jam")
	ErrCoverOpen   = errors.New("the scanner's cover is open")
	ErrStopped     = errors.New("the scanner stopped before finishing")
	ErrUnsupported = errors.New("the scanner doesn't support that")
	ErrBadURI      = errors.New("scanner address must be an http:// or https:// URL")
)

// Source is a place pages come from: "glass", "feeder" or "feeder-duplex".
type Source struct {
	ID          string   `json:"id"`
	Colors      []string `json:"colors"` // "color", "gray", "bw"
	Resolutions []int    `json:"resolutions"`
	Sizes       []Size   `json:"sizes"`
}

type Size struct {
	ID     string `json:"id"` // "a4", "letter", "legal", "a5", "max"
	Width  int    `json:"-"`  // 1/300 inch
	Height int    `json:"-"`
}

type Capabilities struct {
	MakeModel string   `json:"make_model"`
	UUID      string   `json:"-"`
	Sources   []Source `json:"sources"`
}

type Settings struct {
	Source     string `json:"source"`
	Color      string `json:"color"`
	Resolution int    `json:"resolution"`
	Size       string `json:"size"`
}

// Check says whether the scanner can do s; the error names the option it can't.
func (c Capabilities) Check(s Settings) error {
	_, err := c.region(s)
	return err
}

func (c Capabilities) region(s Settings) (Size, error) {
	i := slices.IndexFunc(c.Sources, func(x Source) bool { return x.ID == s.Source })
	if i < 0 {
		return Size{}, fmt.Errorf("%w: source %q", ErrUnsupported, s.Source)
	}
	src := c.Sources[i]
	if !slices.Contains(src.Colors, s.Color) {
		return Size{}, fmt.Errorf("%w: color %q", ErrUnsupported, s.Color)
	}
	if !slices.Contains(src.Resolutions, s.Resolution) {
		return Size{}, fmt.Errorf("%w: resolution %d", ErrUnsupported, s.Resolution)
	}
	j := slices.IndexFunc(src.Sizes, func(z Size) bool { return z.ID == s.Size })
	if j < 0 {
		return Size{}, fmt.Errorf("%w: size %q", ErrUnsupported, s.Size)
	}
	return src.Sizes[j], nil
}

type Client struct {
	Retry time.Duration // wait between tries while the next page isn't ready; 0 = 1 s
}

const (
	shortWait  = 10 * time.Second // capabilities, status, starting a job
	headerWait = 3 * time.Minute  // some scanners hold the request until the page is scanned
	pageWait   = 5 * time.Minute  // one page, body included
	readyWait  = 2 * time.Minute  // 503s in a row before giving up
	maxXML     = 1 << 20
)

// do sends one request. Redirects are followed only on the scanner's own host.
func (c *Client) do(ctx context.Context, method, uri, body string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, uri, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != "" {
		req.Header.Set("Content-Type", "text/xml")
	}
	hc := &http.Client{
		Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: ipp.DeviceTLS(), ResponseHeaderTimeout: headerWait},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 3 || !strings.EqualFold(r.URL.Hostname(), req.URL.Hostname()) {
				return errors.New("redirected away from the scanner")
			}
			return nil
		},
	}
	resp, err := hc.Do(req)
	if err != nil {
		if cerr := context.Cause(ctx); errors.Is(cerr, context.Canceled) {
			return nil, cerr
		}
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	return resp, nil
}

// getXML also returns the address that answered: some scanners redirect http to https.
func (c *Client) getXML(ctx context.Context, uri string, dst any) (final string, err error) {
	ctx, cancel := context.WithTimeout(ctx, shortWait)
	defer cancel()
	resp, err := c.do(ctx, http.MethodGet, uri, "")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusServiceUnavailable {
		return "", ErrBusy
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: HTTP %d", ErrUnreachable, resp.StatusCode)
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, maxXML)).Decode(dst); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	return resp.Request.URL.String(), nil
}

// ValidateURI checks a scanner's base address.
func ValidateURI(uri string) error {
	u, err := url.Parse(uri)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ErrBadURI
	}
	return nil
}

type xmlResolution struct {
	Min int `xml:"Min"`
	Max int `xml:"Max"`
}

type xmlInput struct {
	MaxWidth  int `xml:"MaxWidth"`
	MaxHeight int `xml:"MaxHeight"`
	Profiles  []struct {
		Colors   []string       `xml:"ColorModes>ColorMode"`
		Discrete []int          `xml:"SupportedResolutions>DiscreteResolutions>DiscreteResolution>XResolution"`
		Range    *xmlResolution `xml:"SupportedResolutions>ResolutionRange>XResolutionRange"`
	} `xml:"SettingProfiles>SettingProfile"`
}

// Capabilities asks what the scanner at base address uri can do.
func (c *Client) Capabilities(ctx context.Context, uri string) (Capabilities, error) {
	_, caps, err := c.capabilities(ctx, uri)
	return caps, err
}

// capabilities also returns the base address to use from here on. A redirected GET works, but Go
// turns a redirected POST into a GET, so a job must go to the final address directly.
func (c *Client) capabilities(ctx context.Context, uri string) (string, Capabilities, error) {
	if err := ValidateURI(uri); err != nil {
		return "", Capabilities{}, err
	}
	var x struct {
		MakeModel string    `xml:"MakeAndModel"`
		UUID      string    `xml:"UUID"`
		Glass     *xmlInput `xml:"Platen>PlatenInputCaps"`
		Feeder    *xmlInput `xml:"Adf>AdfSimplexInputCaps"`
		Duplex    *xmlInput `xml:"Adf>AdfDuplexInputCaps"`
	}
	final, err := c.getXML(ctx, uri+"/ScannerCapabilities", &x)
	if err != nil {
		return "", Capabilities{}, err
	}
	if base, ok := strings.CutSuffix(final, "/ScannerCapabilities"); ok {
		uri = base
	}
	out := Capabilities{MakeModel: strings.TrimSpace(x.MakeModel), UUID: strings.TrimSpace(x.UUID), Sources: []Source{}}
	for _, in := range []struct {
		id string
		x  *xmlInput
	}{{"glass", x.Glass}, {"feeder", x.Feeder}, {"feeder-duplex", x.Duplex}} {
		if in.x == nil {
			continue
		}
		if s := in.x.source(in.id); len(s.Colors) > 0 && len(s.Resolutions) > 0 && len(s.Sizes) > 0 {
			out.Sources = append(out.Sources, s)
		}
	}
	if len(out.Sources) == 0 {
		return "", Capabilities{}, fmt.Errorf("%w: it reports nothing it can scan", ErrUnreachable)
	}
	return uri, out, nil
}

func (x *xmlInput) source(id string) Source {
	s := Source{ID: id}
	has := func(mode string) bool {
		for _, p := range x.Profiles {
			if slices.Contains(p.Colors, mode) {
				return true
			}
		}
		return false
	}
	if has("RGB24") {
		s.Colors = append(s.Colors, "color")
	}
	if has("Grayscale8") { // black and white is scanned in grey and converted: JPEG has no 1-bit form
		s.Colors = append(s.Colors, "gray", "bw")
	}
	for _, r := range []int{75, 100, 150, 200, 300, 400, 600} {
		for _, p := range x.Profiles {
			if slices.Contains(p.Discrete, r) || p.Range != nil && r >= p.Range.Min && r <= p.Range.Max {
				s.Resolutions = append(s.Resolutions, r)
				break
			}
		}
	}
	const slack = 10 // makers round their glass a little under the paper size
	for _, z := range []Size{{"a4", 2480, 3508}, {"letter", 2550, 3300}, {"legal", 2550, 4200}, {"a5", 1748, 2480}, {"max", x.MaxWidth, x.MaxHeight}} {
		if z.Width > 0 && z.Height > 0 && z.Width <= x.MaxWidth+slack && z.Height <= x.MaxHeight+slack {
			z.Width, z.Height = min(z.Width, x.MaxWidth), min(z.Height, x.MaxHeight)
			s.Sizes = append(s.Sizes, z)
		}
	}
	return s
}

// Probe finds the scanner on host, which may also be a full http(s) base address.
func (c *Client) Probe(ctx context.Context, host string) (string, Capabilities, error) {
	host = strings.TrimSpace(host)
	var uris []string
	if strings.Contains(host, "://") {
		uris = []string{strings.TrimRight(host, "/")}
	} else {
		h := strings.Trim(host, "[]")
		if net.ParseIP(h) != nil && strings.Contains(h, ":") {
			host = "[" + h + "]"
		}
		uris = []string{"http://" + host + "/eSCL", "https://" + host + "/eSCL"}
		if u, err := url.Parse("http://" + host); err == nil && u.Port() == "" {
			uris = append(uris, "http://"+host+":8080/eSCL")
		}
	}
	var err error
	for _, uri := range uris {
		if err = ValidateURI(uri); err != nil {
			break
		}
		pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		var caps Capabilities
		uri, caps, err = c.capabilities(pctx, uri)
		cancel()
		if err == nil {
			return uri, caps, nil
		}
	}
	return "", Capabilities{}, err
}

type status struct {
	State string `xml:"State"`
	Adf   string `xml:"AdfState"`
}

// feederError maps the feeder's state to an error; nil for states that aren't a problem.
func (s status) feederError() error {
	switch s.Adf {
	case "ScannerAdfEmpty":
		return ErrFeederEmpty
	case "ScannerAdfJam", "ScannerAdfMispick", "ScannerAdfMultipickDetected":
		return ErrJam
	case "ScannerAdfHatchOpen":
		return ErrCoverOpen
	}
	return nil
}

// failure explains a job that broke off. The feeder's state says nothing about a scan from the glass.
func (c *Client) failure(ctx context.Context, uri string, feeder bool) error {
	var st status
	if _, err := c.getXML(ctx, uri+"/ScannerStatus", &st); err != nil {
		return err
	}
	if err := st.feederError(); feeder && err != nil {
		return err
	}
	return ErrStopped
}

// blocked tells a jam from an empty feeder after "no more pages", which some scanners answer to both.
func (c *Client) blocked(ctx context.Context, uri string) error {
	var st status
	if _, err := c.getXML(ctx, uri+"/ScannerStatus", &st); err != nil {
		return nil // the pages are here; a silent scanner doesn't make them wrong
	}
	if err := st.feederError(); !errors.Is(err, ErrFeederEmpty) {
		return err
	}
	return nil
}

// Scan runs one job and calls page once per page, in order. A nil error means the scanner finished.
func (c *Client) Scan(ctx context.Context, uri string, s Settings, page func(io.Reader) error) error {
	uri, caps, err := c.capabilities(ctx, uri)
	if err != nil {
		return err
	}
	size, err := caps.region(s)
	if err != nil {
		return err
	}
	feeder := s.Source != "glass"
	var st status
	if _, err := c.getXML(ctx, uri+"/ScannerStatus", &st); err != nil {
		return err
	}
	if st.State == "Processing" {
		return ErrBusy
	}
	if feeder {
		if err := st.feederError(); err != nil {
			return err
		}
	}
	job, err := c.start(ctx, uri, s, size)
	if err != nil {
		return err
	}
	// Always end the job, or some scanners stay busy. The job may be over already, so ignore the answer.
	defer func() {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if resp, err := c.do(dctx, http.MethodDelete, job, ""); err == nil {
			resp.Body.Close()
		}
	}()

	for n := 0; ; n++ {
		more, err := c.next(ctx, uri, job, feeder, page)
		if err == nil && !more && feeder {
			err = c.blocked(ctx, uri)
		}
		switch {
		case n > 0 && errors.Is(err, ErrFeederEmpty): // how some scanners say "no more pages"
			return nil
		case err != nil:
			return err
		case !more && n == 0 && feeder:
			return ErrFeederEmpty
		case !more && n == 0:
			return ErrStopped
		case !more, !feeder: // the glass holds one page; asking again makes some scanners scan it twice
			return nil
		}
	}
}

func (c *Client) start(ctx context.Context, uri string, s Settings, z Size) (job string, err error) {
	source, duplex := "Platen", ""
	if s.Source != "glass" {
		source, duplex = "Feeder", fmt.Sprintf("<scan:Duplex>%t</scan:Duplex>", s.Source == "feeder-duplex")
	}
	mode := "Grayscale8"
	if s.Color == "color" {
		mode = "RGB24"
	}
	body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>`+
		`<scan:ScanSettings xmlns:scan="http://schemas.hp.com/imaging/escl/2011/05/03" xmlns:pwg="http://www.pwg.org/schemas/2010/12/sm">`+
		`<pwg:Version>2.0</pwg:Version><pwg:ScanRegions><pwg:ScanRegion><pwg:ContentRegionUnits>escl:ThreeHundredthsOfInches</pwg:ContentRegionUnits>`+
		`<pwg:XOffset>0</pwg:XOffset><pwg:YOffset>0</pwg:YOffset><pwg:Width>%d</pwg:Width><pwg:Height>%d</pwg:Height></pwg:ScanRegion></pwg:ScanRegions>`+
		`<pwg:InputSource>%s</pwg:InputSource>%s<scan:ColorMode>%s</scan:ColorMode><pwg:DocumentFormat>image/jpeg</pwg:DocumentFormat>`+
		`<scan:XResolution>%d</scan:XResolution><scan:YResolution>%d</scan:YResolution></scan:ScanSettings>`,
		z.Width, z.Height, source, duplex, mode, s.Resolution, s.Resolution)
	ctx, cancel := context.WithTimeout(ctx, 3*shortWait) // some warm up before they answer
	defer cancel()
	resp, err := c.do(ctx, http.MethodPost, uri+"/ScanJobs", body)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated:
	case http.StatusServiceUnavailable:
		return "", ErrBusy
	default:
		return "", fmt.Errorf("%w: job refused with HTTP %d", ErrStopped, resp.StatusCode)
	}
	base, err := url.Parse(uri)
	if err != nil {
		return "", err
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || loc.Path == "" {
		return "", fmt.Errorf("%w: no job address", ErrStopped)
	}
	// Only the path counts: scanners name hosts we can't resolve, and it must not send us elsewhere.
	loc = base.ResolveReference(&url.URL{Path: loc.Path})
	return strings.TrimRight(loc.String(), "/"), nil
}

// next fetches one page; more is false once the scanner has none left.
func (c *Client) next(ctx context.Context, uri, job string, feeder bool, page func(io.Reader) error) (more bool, err error) {
	retry := c.Retry
	if retry == 0 {
		retry = time.Second
	}
	deadline := time.Now().Add(readyWait)
	for {
		wait := false
		more, err = func() (bool, error) {
			ctx, cancel := context.WithTimeout(ctx, pageWait)
			defer cancel()
			resp, err := c.do(ctx, http.MethodGet, job+"/NextDocument", "")
			if err != nil {
				return false, err
			}
			defer resp.Body.Close()
			switch resp.StatusCode {
			case http.StatusOK:
				body := &netReader{r: resp.Body}
				if err := page(body); body.err != nil {
					return false, fmt.Errorf("%w: %v", ErrStopped, body.err)
				} else if err != nil {
					return false, err
				}
				return true, nil
			case http.StatusNotFound:
				return false, nil
			case http.StatusServiceUnavailable:
				if wait = time.Now().Before(deadline); wait {
					return false, nil
				}
			}
			return false, c.failure(ctx, uri, feeder)
		}()
		if err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			return false, err
		}
		if !wait {
			return more, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(retry):
		}
	}
}

// netReader remembers a network failure, so it isn't mistaken for a bad page or a full disk.
type netReader struct {
	r   io.Reader
	err error
}

func (n *netReader) Read(p []byte) (int, error) {
	c, err := n.r.Read(p)
	if err != nil && err != io.EOF {
		n.err = err
	}
	return c, err
}
