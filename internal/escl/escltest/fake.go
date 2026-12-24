// Package escltest is a fake eSCL (AirScan) scanner for tests.
package escltest

import (
	"bytes"
	"cmp"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Fake answers like a multifunction printer. Set its fields before use, or under Lock.
type Fake struct {
	sync.Mutex
	URL       string   // ends in /eSCL
	Pages     [][]byte // served by the next job; a feeder job takes them all
	AdfState  string   // e.g. ScannerAdfEmpty; "" leaves the element out
	State     string   // pwg:State; "" = Idle
	FailAfter int      // that many pages, then 500; 0 = never
	FailState string   // AdfState reported from that failure on
	FailCode  int      // HTTP status of that failure; 0 = 500
	Busy      bool     // refuse jobs with 503
	Unready   int      // 503s before each page
	Location  string   // overrides the job's Location header
	Caps      string   // overrides Capabilities
	Block     chan struct{}

	Settings []string // request bodies of the jobs started
	Deleted  int
	Asked    int // NextDocument requests

	srv    *httptest.Server
	jobs   int
	served int
	waited int
}

func New(t *testing.T) *Fake {
	f := &Fake{Caps: Capabilities}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /eSCL/ScannerCapabilities", func(w http.ResponseWriter, r *http.Request) {
		f.Lock()
		defer f.Unlock()
		w.Header().Set("Content-Type", "text/xml")
		io.WriteString(w, f.Caps)
	})
	mux.HandleFunc("GET /eSCL/ScannerStatus", f.status)
	mux.HandleFunc("POST /eSCL/ScanJobs", f.start)
	mux.HandleFunc("GET /eSCL/ScanJobs/{job}/NextDocument", f.next)
	mux.HandleFunc("GET /eSCL/broken/NextDocument", func(w http.ResponseWriter, r *http.Request) { // for Location
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("DELETE /eSCL/ScanJobs/{job}", func(w http.ResponseWriter, r *http.Request) {
		f.Lock()
		defer f.Unlock()
		f.Deleted++
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	f.URL = f.srv.URL + "/eSCL"
	return f
}

// Close takes the scanner off the network.
func (f *Fake) Close() { f.srv.Close() }

func (f *Fake) status(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	state, adf := f.State, ""
	if state == "" {
		state = "Idle"
	}
	if f.AdfState != "" {
		adf = "<scan:AdfState>" + f.AdfState + "</scan:AdfState>"
	}
	fmt.Fprintf(w, `<?xml version="1.0"?><scan:ScannerStatus %s><pwg:Version>2.6</pwg:Version><pwg:State>%s</pwg:State>%s</scan:ScannerStatus>`, ns, state, adf)
}

func (f *Fake) start(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.Lock()
	defer f.Unlock()
	if f.Busy {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	f.jobs++
	f.served, f.waited = 0, 0
	f.Settings = append(f.Settings, string(b))
	loc := f.Location
	if loc == "" {
		loc = f.URL + "/ScanJobs/" + strconv.Itoa(f.jobs)
	}
	w.Header().Set("Location", loc)
	w.WriteHeader(http.StatusCreated)
}

func (f *Fake) next(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	block := f.Block
	f.Asked++
	f.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-r.Context().Done():
			return
		}
	}
	f.Lock()
	defer f.Unlock()
	switch {
	case f.waited < f.Unready:
		f.waited++
		w.WriteHeader(http.StatusServiceUnavailable)
	case f.FailAfter > 0 && f.served >= f.FailAfter:
		f.AdfState = f.FailState
		w.WriteHeader(cmp.Or(f.FailCode, http.StatusInternalServerError))
	case f.served >= len(f.Pages):
		w.WriteHeader(http.StatusNotFound)
	default:
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(f.Pages[f.served])
		f.served++
		f.waited = 0
	}
}

// JPEG is a page with a dark band on white, so conversions have something to keep.
func JPEG(w, h int, gray bool) []byte {
	r := image.Rect(0, 0, w, h)
	var img image.Image
	if gray {
		g := image.NewGray(r)
		for i := range g.Pix {
			if y := i / g.Stride; y < h/4 || y > h/2 {
				g.Pix[i] = 0xF0
			}
		}
		img = g
	} else {
		c := image.NewRGBA(r)
		for y := range h {
			for x := range w {
				p := color.RGBA{0xF0, 0xF0, 0xF0, 0xFF}
				if y >= h/4 && y <= h/2 {
					p = color.RGBA{0x20, 0x40, 0x80, 0xFF}
				}
				c.SetRGBA(x, y, p)
			}
		}
		img = c
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		panic(err)
	}
	return b.Bytes()
}

const ns = `xmlns:scan="http://schemas.hp.com/imaging/escl/2011/05/03" xmlns:pwg="http://www.pwg.org/schemas/2010/12/sm"`

func caps(tag, inner, resolutions string) string {
	return "<scan:" + tag + "><scan:MinWidth>16</scan:MinWidth><scan:MaxWidth>2550</scan:MaxWidth><scan:MinHeight>16</scan:MinHeight>" +
		inner + "<scan:SettingProfiles><scan:SettingProfile><scan:ColorModes><scan:ColorMode>BlackAndWhite1</scan:ColorMode>" +
		"<scan:ColorMode>Grayscale8</scan:ColorMode><scan:ColorMode>RGB24</scan:ColorMode></scan:ColorModes>" +
		"<scan:SupportedResolutions>" + resolutions + "</scan:SupportedResolutions></scan:SettingProfile></scan:SettingProfiles></scan:" + tag + ">"
}

func discrete(res ...int) string {
	var b strings.Builder
	for _, r := range res {
		fmt.Fprintf(&b, "<scan:DiscreteResolution><scan:XResolution>%d</scan:XResolution><scan:YResolution>%d</scan:YResolution></scan:DiscreteResolution>", r, r)
	}
	return "<scan:DiscreteResolutions>" + b.String() + "</scan:DiscreteResolutions>"
}

const anyResolution = "<scan:ResolutionRange><scan:XResolutionRange><scan:Min>75</scan:Min><scan:Max>600</scan:Max><scan:Normal>300</scan:Normal><scan:Step>1</scan:Step></scan:XResolutionRange>" +
	"<scan:YResolutionRange><scan:Min>75</scan:Min><scan:Max>600</scan:Max><scan:Normal>300</scan:Normal><scan:Step>1</scan:Step></scan:YResolutionRange></scan:ResolutionRange>"

// Capabilities describes a glass (letter wide, A4 high) and a duplex feeder that also takes legal.
var Capabilities = `<?xml version="1.0" encoding="UTF-8"?><scan:ScannerCapabilities ` + ns + `><pwg:Version>2.6</pwg:Version>` +
	`<pwg:MakeAndModel>Acme Scan 9</pwg:MakeAndModel><scan:UUID>urn:uuid:SCAN-1</scan:UUID>` +
	`<scan:Platen>` + caps("PlatenInputCaps", "<scan:MaxHeight>3508</scan:MaxHeight>", discrete(100, 300, 1200)) + `</scan:Platen>` +
	`<scan:Adf>` + caps("AdfSimplexInputCaps", "<scan:MaxHeight>4200</scan:MaxHeight>", anyResolution) +
	caps("AdfDuplexInputCaps", "<scan:MaxHeight>4200</scan:MaxHeight>", anyResolution) + `</scan:Adf></scan:ScannerCapabilities>`
