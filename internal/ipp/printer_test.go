package ipp

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	goipp "github.com/phin1x/go-ipp"
)

func kw(vals ...string) []goipp.Attribute {
	out := make([]goipp.Attribute, len(vals))
	for i, v := range vals {
		out[i] = goipp.Attribute{Tag: goipp.TagKeyword, Value: v}
	}
	return out
}

func ints(vals ...int) []goipp.Attribute {
	out := make([]goipp.Attribute, len(vals))
	for i, v := range vals {
		out[i] = goipp.Attribute{Tag: goipp.TagInteger, Value: v}
	}
	return out
}

func colorLaser() goipp.Attributes {
	return goipp.Attributes{
		"printer-make-and-model":               {{Tag: goipp.TagText, Value: "Acme LaserJet 4000"}},
		"printer-uuid":                         {{Tag: goipp.TagUri, Value: "urn:uuid:1234"}},
		"sides-supported":                      kw("one-sided", "two-sided-long-edge", "two-sided-short-edge"),
		"print-color-mode-supported":           kw("color", "monochrome", "auto"),
		"media-supported":                      kw("iso_a4_210x297mm", "na_letter_8.5x11in"),
		"media-default":                        kw("iso_a4_210x297mm"),
		"copies-supported":                     {{Tag: goipp.TagRange, Value: []int32{1, 99}}},
		"number-up-supported":                  ints(1, 2, 4),
		"print-quality-supported":              {{Tag: goipp.TagEnum, Value: 3}, {Tag: goipp.TagEnum, Value: 4}, {Tag: goipp.TagEnum, Value: 5}},
		"orientation-requested-supported":      {{Tag: goipp.TagEnum, Value: 3}, {Tag: goipp.TagEnum, Value: 4}},
		"print-scaling-supported":              kw("auto", "fit", "fill"),
		"multiple-document-handling-supported": kw("separate-documents-uncollated-copies", "separate-documents-collated-copies"),
		"document-format-supported":            {{Tag: goipp.TagMimeType, Value: "application/pdf"}, {Tag: goipp.TagMimeType, Value: "image/jpeg"}},
	}
}

func TestParseCapabilitiesColorLaser(t *testing.T) {
	c := ParseCapabilities(colorLaser())
	if c.MakeModel != "Acme LaserJet 4000" || c.UUID != "urn:uuid:1234" {
		t.Errorf("identity: %+v", c)
	}
	if want := []string{"one-sided", "two-sided-long-edge", "two-sided-short-edge"}; !reflect.DeepEqual(c.Sides, want) {
		t.Errorf("Sides = %v", c.Sides)
	}
	if !reflect.DeepEqual(c.ColorModes, []string{"color", "monochrome", "auto"}) {
		t.Errorf("ColorModes = %v", c.ColorModes)
	}
	if c.MaxCopies != 99 || c.MediaDefault != "iso_a4_210x297mm" || len(c.Media) != 2 {
		t.Errorf("copies/media: %+v", c)
	}
	if !reflect.DeepEqual(c.NumberUp, []int{1, 2, 4}) || !reflect.DeepEqual(c.Qualities, []int{3, 4, 5}) || !reflect.DeepEqual(c.Orientations, []int{3, 4}) {
		t.Errorf("int lists: %+v", c)
	}
	if !c.FitToPage || !c.Collate || len(c.DocumentFormats) != 2 {
		t.Errorf("flags: %+v", c)
	}
}

func TestParseCapabilitiesMonoSimplex(t *testing.T) {
	c := ParseCapabilities(goipp.Attributes{
		"sides-supported":            kw("one-sided"),
		"print-color-mode-supported": kw("monochrome"),
		"fit-to-page-supported":      {{Tag: goipp.TagBoolean, Value: true}},
	})
	if len(c.Sides) != 1 || !reflect.DeepEqual(c.ColorModes, []string{"monochrome"}) {
		t.Errorf("%+v", c)
	}
	if c.MaxCopies != 1 || c.Collate || !c.FitToPage {
		t.Errorf("defaults/flags: %+v", c)
	}
}

func TestParseCapabilitiesSingleIntCopies(t *testing.T) {
	c := ParseCapabilities(goipp.Attributes{"copies-supported": ints(5)})
	if c.MaxCopies != 5 {
		t.Errorf("MaxCopies = %d", c.MaxCopies)
	}
}

func TestProbeOrder(t *testing.T) {
	var calls []string
	q := func(_ context.Context, uri string) (Capabilities, error) {
		calls = append(calls, uri)
		if strings.HasPrefix(uri, "ipps://") {
			return Capabilities{}, ErrUnreachable
		}
		return Capabilities{MakeModel: "x"}, nil
	}
	uri, caps, err := ProbeHost(context.Background(), "h", q)
	if err != nil || uri != "ipp://h/ipp/print" || caps.MakeModel != "x" {
		t.Fatalf("got %q %+v %v", uri, caps, err)
	}
	if want := []string{"ipps://h/ipp/print", "ipp://h/ipp/print"}; !reflect.DeepEqual(calls, want) {
		t.Errorf("calls = %v", calls)
	}
}

func TestProbeAllFail(t *testing.T) {
	var calls []string
	q := func(_ context.Context, uri string) (Capabilities, error) {
		calls = append(calls, uri)
		return Capabilities{}, errors.New("boom")
	}
	_, _, err := ProbeHost(context.Background(), "h", q)
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v", err)
	}
	if len(calls) != 3 || calls[2] != "ipp://h:631/ipp/print" {
		t.Errorf("calls = %v", calls)
	}
}

func TestProbeExplicitURI(t *testing.T) {
	var calls []string
	q := func(_ context.Context, uri string) (Capabilities, error) {
		calls = append(calls, uri)
		return Capabilities{}, ErrUnreachable
	}
	_, _, err := ProbeHost(context.Background(), "ipp://h:8000/x", q)
	if !errors.Is(err, ErrUnreachable) || !reflect.DeepEqual(calls, []string{"ipp://h:8000/x"}) {
		t.Errorf("err=%v calls=%v", err, calls)
	}
}

// ippResponse hand-encodes a Get-Printer-Attributes response (go-ipp's encoder only knows job-related names).
func ippResponse(status int16, make_ string) []byte {
	var b bytes.Buffer
	w := func(v any) { _ = binary.Write(&b, binary.BigEndian, v) }
	str := func(tag int8, name, val string) {
		w(tag)
		w(int16(len(name)))
		b.WriteString(name)
		w(int16(len(val)))
		b.WriteString(val)
	}
	w(int8(1))
	w(int8(1))
	w(status)
	w(int32(1))
	w(goipp.TagDelimiterOperation)
	str(goipp.TagCharset, "attributes-charset", "utf-8")
	str(goipp.TagLanguage, "attributes-natural-language", "en")
	w(goipp.TagDelimiterPrinter)
	str(goipp.TagText, "printer-make-and-model", make_)
	str(goipp.TagKeyword, "sides-supported", "one-sided")
	str(goipp.TagKeyword, "", "two-sided-long-edge")
	w(goipp.TagDelimiterEnd)
	return b.Bytes()
}

func TestQuery(t *testing.T) {
	var gotCT, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCT, gotPath = r.Header.Get("Content-Type"), r.URL.Path
		w.Header().Set("Content-Type", "application/ipp")
		_, _ = w.Write(ippResponse(0, "Acme X"))
	}))
	defer srv.Close()

	c, err := Query(context.Background(), "ipp://"+strings.TrimPrefix(srv.URL, "http://")+"/ipp/print")
	if err != nil {
		t.Fatal(err)
	}
	if c.MakeModel != "Acme X" || !reflect.DeepEqual(c.Sides, []string{"one-sided", "two-sided-long-edge"}) {
		t.Errorf("%+v", c)
	}
	if gotCT != "application/ipp" || gotPath != "/ipp/print" {
		t.Errorf("ct=%q path=%q", gotCT, gotPath)
	}
}

func TestQueryIPPErrorIsNotUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(ippResponse(0x0400, "")) // client-error-bad-request
	}))
	defer srv.Close()
	_, err := Query(context.Background(), "ipp://"+strings.TrimPrefix(srv.URL, "http://")+"/ipp/print")
	if err == nil || errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v", err)
	}
}

func TestQueryDialFailure(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	addr := strings.TrimPrefix(srv.URL, "http://")
	srv.Close()
	_, err := Query(context.Background(), "ipp://"+addr+"/ipp/print")
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v", err)
	}
}

// richResponse adds value tags real printers send: resolution, dateTime and a collection.
func richResponse() []byte {
	var b bytes.Buffer
	w := func(v any) { _ = binary.Write(&b, binary.BigEndian, v) }
	raw := func(tag int8, name string, val []byte) {
		w(tag)
		w(int16(len(name)))
		b.WriteString(name)
		w(int16(len(val)))
		b.Write(val)
	}
	w(int8(1))
	w(int8(1))
	w(int16(0))
	w(int32(1))
	w(goipp.TagDelimiterOperation)
	raw(goipp.TagCharset, "attributes-charset", []byte("utf-8"))
	raw(goipp.TagLanguage, "attributes-natural-language", []byte("en"))
	w(goipp.TagDelimiterPrinter)
	raw(goipp.TagResolution, "printer-resolution-default", []byte{0, 0, 2, 0x58, 0, 0, 2, 0x58, 3}) // 600x600 dpi
	raw(goipp.TagDate, "printer-current-time", []byte{0x07, 0xea, 12, 15, 10, 30, 0, 0, '+', 0, 0})
	raw(goipp.TagBeginCollection, "media-col-default", nil)
	raw(goipp.TagMemberName, "", []byte("media-size-name"))
	raw(goipp.TagKeyword, "", []byte("iso_a4_210x297mm"))
	raw(goipp.TagEndCollection, "", nil)
	raw(goipp.TagText, "printer-make-and-model", []byte("Rich Printer"))
	raw(goipp.TagKeyword, "sides-supported", []byte("one-sided"))
	raw(goipp.TagRange, "copies-supported", []byte{0, 0, 0, 1, 0, 0, 0, 20})
	w(goipp.TagDelimiterEnd)
	return b.Bytes()
}

func TestQueryRealPrinterValueTags(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		_, _ = w.Write(richResponse())
	}))
	defer srv.Close()

	c, err := Query(context.Background(), "ipp://"+strings.TrimPrefix(srv.URL, "http://")+"/ipp/print")
	if err != nil {
		t.Fatal(err)
	}
	if c.MakeModel != "Rich Printer" || c.MaxCopies != 20 || !reflect.DeepEqual(c.Sides, []string{"one-sided"}) {
		t.Errorf("%+v", c)
	}
	// go-ipp's request decoder hits EOF on its own output, so inspect the raw bytes: every requested name is present and no "all" value.
	for _, n := range requestedAttributes {
		if !bytes.Contains(body, []byte(n)) {
			t.Errorf("request lacks %s", n)
		}
	}
	if bytes.Contains(body, []byte("\x00\x03all")) {
		t.Error("request still asks for all")
	}
}

func TestQueryRejectsOversizedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(make([]byte, 4<<20+10))
	}))
	defer srv.Close()
	_, err := Query(context.Background(), "ipp://"+strings.TrimPrefix(srv.URL, "http://")+"/ipp/print")
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("want too large error, got %v", err)
	}
}

// Older printers (e.g. HP Ink Tank 410) offer only RSA key exchange, which Go dropped from its defaults.
func TestQueryRSAKeyExchangeOnlyPrinter(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(ippResponse(0, "Old HP"))
	}))
	srv.TLS = &tls.Config{MaxVersion: tls.VersionTLS12, CipherSuites: []uint16{tls.TLS_RSA_WITH_AES_128_GCM_SHA256}}
	srv.StartTLS()
	defer srv.Close()
	c, err := Query(context.Background(), "ipps://"+strings.TrimPrefix(srv.URL, "https://")+"/ipp/print")
	if err != nil || c.MakeModel != "Old HP" {
		t.Fatalf("caps=%+v err=%v", c, err)
	}
}
