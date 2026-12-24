package ipp

import (
	"context"
	"slices"
	"strings"

	goipp "github.com/phin1x/go-ipp"
)

// Status is what a printer says about itself right now (spec 6.2).
type Status struct {
	State   string   `json:"state"` // idle, printing, stopped, offline
	Reasons []Reason `json:"reasons"`
	Markers []Marker `json:"markers"`
}

type Reason struct {
	Code     string `json:"code"`
	Label    string `json:"label"`
	Severity string `json:"severity"` // error or warning
}

// Marker is one ink or toner supply. Level is 0–100, or -1 when the printer doesn't know.
type Marker struct {
	Name  string `json:"name"`
	Level int    `json:"level"`
	Color string `json:"color"`
}

var statusAttributes = []string{"printer-state", "printer-state-reasons", "marker-names", "marker-levels", "marker-colors"}

// QueryStatus asks the printer for its state, problems and supply levels.
func QueryStatus(ctx context.Context, uri string) (Status, error) {
	a, err := getAttributes(ctx, uri, statusAttributes)
	if err != nil {
		return Status{}, err
	}
	return ParseStatus(a), nil
}

var reasonLabels = map[string]string{
	"media-empty": "Out of paper", "media-needed": "Load paper", "media-jam": "Paper jam",
	"cover-open": "Cover open", "door-open": "Cover open", "input-tray-missing": "Paper tray missing",
	"output-area-full": "Output tray full", "marker-supply-low": "Ink or toner low", "toner-low": "Ink or toner low",
	"marker-supply-empty": "Ink or toner empty", "toner-empty": "Ink or toner empty", "offline": "Offline",
}

// errorWithoutSuffix are reasons that stop printing even when the printer omits the -error suffix.
var errorWithoutSuffix = map[string]bool{
	"media-jam": true, "media-empty": true, "media-needed": true, "cover-open": true, "door-open": true,
	"input-tray-missing": true, "output-area-full": true, "marker-supply-empty": true, "toner-empty": true,
}

func ParseStatus(a goipp.Attributes) Status {
	s := Status{Reasons: []Reason{}, Markers: []Marker{}}
	if v := intList(a, "printer-state"); len(v) > 0 {
		s.State = map[int]string{3: "idle", 4: "printing", 5: "stopped"}[v[0]]
	}
	for _, r := range strs(a, "printer-state-reasons") {
		if r == "none" || r == "" {
			continue
		}
		code, sev := r, ""
		switch {
		case strings.HasSuffix(r, "-error"):
			code, sev = strings.TrimSuffix(r, "-error"), "error"
		case strings.HasSuffix(r, "-warning"):
			code, sev = strings.TrimSuffix(r, "-warning"), "warning"
		case strings.HasSuffix(r, "-report"):
			code, sev = strings.TrimSuffix(r, "-report"), "warning"
		case errorWithoutSuffix[r]:
			sev = "error"
		default:
			sev = "warning"
		}
		if code == "" { // a bare "-error" from buggy firmware names nothing
			continue
		}
		if i := slices.IndexFunc(s.Reasons, func(x Reason) bool { return x.Code == code }); i >= 0 {
			if sev == "error" { // one code reported twice: keep the worse
				s.Reasons[i].Severity = sev
			}
			continue
		}
		label := reasonLabels[code]
		if label == "" {
			label = strings.ReplaceAll(code, "-", " ")
			label = strings.ToUpper(label[:1]) + label[1:]
		}
		s.Reasons = append(s.Reasons, Reason{Code: code, Label: label, Severity: sev})
	}
	names, levels, colors := strs(a, "marker-names"), intList(a, "marker-levels"), strs(a, "marker-colors")
	for i, n := range names {
		m := Marker{Name: n, Level: -1}
		if i < len(levels) && levels[i] >= 0 {
			m.Level = min(levels[i], 100)
		}
		if i < len(colors) {
			m.Color = colors[i]
		}
		s.Markers = append(s.Markers, m)
	}
	return s
}
