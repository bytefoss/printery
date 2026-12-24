// Package ipp reads printer capabilities straight from the printer over IPP.
package ipp

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	goipp "github.com/phin1x/go-ipp"
)

// ErrUnreachable marks network-level failures (dial, timeout, TLS); an IPP error from a reachable printer is not one.
var ErrUnreachable = errors.New("printer unreachable")

type Capabilities struct {
	MakeModel       string   `json:"make_model"`
	UUID            string   `json:"uuid"`
	Sides           []string `json:"sides"`
	ColorModes      []string `json:"color_modes"`
	Media           []string `json:"media"`
	MediaDefault    string   `json:"media_default"`
	MaxCopies       int      `json:"max_copies"`
	NumberUp        []int    `json:"number_up"`
	Qualities       []int    `json:"qualities"`
	Orientations    []int    `json:"orientations"`
	FitToPage       bool     `json:"fit_to_page"`
	Collate         bool     `json:"collate"`
	DocumentFormats []string `json:"document_formats"`
}

// requestedAttributes is exactly what ParseCapabilities reads. Asking for "all" returns collections
// (e.g. job-presets-supported) that go-ipp's decoder can't parse, which would fail the whole query.
var requestedAttributes = []string{
	"printer-make-and-model", "printer-uuid", "sides-supported", "print-color-mode-supported",
	"media-supported", "media-default", "copies-supported", "number-up-supported",
	"print-quality-supported", "orientation-requested-supported", "print-scaling-supported",
	"fit-to-page-supported", "multiple-document-handling-supported", "document-format-supported",
}

func ParseCapabilities(a goipp.Attributes) Capabilities {
	c := Capabilities{
		MakeModel:       first(a, "printer-make-and-model"),
		UUID:            first(a, "printer-uuid"),
		Sides:           strs(a, "sides-supported"),
		ColorModes:      strs(a, "print-color-mode-supported"),
		Media:           strs(a, "media-supported"),
		MediaDefault:    first(a, "media-default"),
		MaxCopies:       1,
		NumberUp:        intList(a, "number-up-supported"),
		Qualities:       intList(a, "print-quality-supported"),
		Orientations:    intList(a, "orientation-requested-supported"),
		DocumentFormats: strs(a, "document-format-supported"),
	}
	if v := a["copies-supported"]; len(v) > 0 {
		if m := maxInt(v[0].Value); m > 0 {
			c.MaxCopies = m
		}
	}
	c.FitToPage = contains(strs(a, "print-scaling-supported"), "fit")
	if v := a["fit-to-page-supported"]; len(v) > 0 {
		if b, _ := v[0].Value.(bool); b {
			c.FitToPage = true
		}
	}
	c.Collate = contains(strs(a, "multiple-document-handling-supported"), "separate-documents-collated-copies")
	return c
}

func first(a goipp.Attributes, name string) string {
	if v := strs(a, name); len(v) > 0 {
		return v[0]
	}
	return ""
}

func strs(a goipp.Attributes, name string) []string {
	var out []string
	for _, v := range a[name] {
		if s, ok := v.Value.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// intList flattens integer/enum values; a range contributes its bounds.
func intList(a goipp.Attributes, name string) []int {
	var out []int
	for _, v := range a[name] {
		switch x := v.Value.(type) {
		case int:
			out = append(out, x)
		case []int32:
			for _, n := range x {
				out = append(out, int(n))
			}
		}
	}
	return out
}

// maxInt is the upper bound of a range, or the value itself for a plain integer.
func maxInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case []int32:
		m := 0
		for _, n := range x {
			m = max(m, int(n))
		}
		return m
	}
	return 0
}

func contains(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

// printerCipherSuites is Go's default list plus RSA key exchange, which Go 1.22 dropped from its defaults
// but many printers (e.g. HP Ink Tank 410) still require. CUPS accepts them, so we must too.
var printerCipherSuites = func() []uint16 {
	var ids []uint16
	for _, c := range tls.CipherSuites() {
		ids = append(ids, c.ID)
	}
	return append(ids, tls.TLS_RSA_WITH_AES_128_GCM_SHA256, tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_RSA_WITH_AES_128_CBC_SHA, tls.TLS_RSA_WITH_AES_256_CBC_SHA)
}()

// DeviceTLS is the client config for printers and scanners. They use self-signed certificates, so
// verification would reject nearly all of them.
func DeviceTLS() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true, CipherSuites: printerCipherSuites}
}

// Query sends Get-Printer-Attributes directly to the printer. go-ipp's client builds CUPS-style paths,
// so the request is sent with our own http.Client.
func Query(ctx context.Context, uri string) (Capabilities, error) {
	a, err := getAttributes(ctx, uri, requestedAttributes)
	if err != nil {
		return Capabilities{}, err
	}
	return ParseCapabilities(a), nil
}

// getAttributes sends Get-Printer-Attributes for the requested names and returns the printer group.
func getAttributes(ctx context.Context, uri string, requested []string) (goipp.Attributes, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return nil, fmt.Errorf("bad printer uri: %w", err)
	}
	switch u.Scheme {
	case "ipp":
		u.Scheme = "http"
	case "ipps":
		u.Scheme = "https"
	default:
		return nil, fmt.Errorf("unsupported printer uri scheme %q", u.Scheme)
	}
	if u.Port() == "" {
		u.Host += ":631"
	}

	req := goipp.NewRequest(goipp.OperationGetPrinterAttributes, 1)
	req.OperationAttributes[goipp.AttributeNaturalLanguage] = "en-us" // go-ipp's "en-US" is rejected by CUPS-based printers
	req.OperationAttributes[goipp.AttributePrinterURI] = uri
	req.OperationAttributes[goipp.AttributeRequestingUserName] = "printery"
	req.OperationAttributes[goipp.AttributeRequestedAttributes] = requested
	payload, err := req.Encode()
	if err != nil {
		return nil, err
	}

	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", goipp.ContentTypeIPP)

	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: DeviceTLS()},
	}
	resp, err := client.Do(hreq)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("printer returned HTTP %d", resp.StatusCode)
	}
	const maxResponse = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	if len(body) > maxResponse {
		return nil, errors.New("printer response too large")
	}
	ir, err := goipp.NewResponseDecoder(bytes.NewReader(body)).Decode(nil)
	if err != nil {
		return nil, fmt.Errorf("decode ipp response: %w", err)
	}
	if err := ir.CheckForErrors(); err != nil {
		return nil, fmt.Errorf("get-printer-attributes: %w", err)
	}
	if len(ir.PrinterAttributes) == 0 {
		return nil, errors.New("printer returned no attributes")
	}
	return ir.PrinterAttributes[0], nil
}
