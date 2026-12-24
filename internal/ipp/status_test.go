package ipp

import (
	"reflect"
	"testing"

	goipp "github.com/phin1x/go-ipp"
)

func TestParseStatus(t *testing.T) {
	for _, c := range []struct {
		state int
		want  string
	}{{3, "idle"}, {4, "printing"}, {5, "stopped"}} {
		s := ParseStatus(goipp.Attributes{"printer-state": {{Tag: goipp.TagEnum, Value: c.state}}})
		if s.State != c.want {
			t.Errorf("state %d = %q", c.state, s.State)
		}
	}

	s := ParseStatus(goipp.Attributes{
		"printer-state": {{Tag: goipp.TagEnum, Value: 3}},
		"printer-state-reasons": kw("none", "media-empty-error", "toner-low-report", "media-jam", "cover-open", "door-open",
			"marker-supply-empty-error", "spool-area-full-warning"),
	})
	want := []Reason{
		{Code: "media-empty", Label: "Out of paper", Severity: "error"},
		{Code: "toner-low", Label: "Ink or toner low", Severity: "warning"},
		{Code: "media-jam", Label: "Paper jam", Severity: "error"},
		{Code: "cover-open", Label: "Cover open", Severity: "error"},
		{Code: "door-open", Label: "Cover open", Severity: "error"},
		{Code: "marker-supply-empty", Label: "Ink or toner empty", Severity: "error"},
		{Code: "spool-area-full", Label: "Spool area full", Severity: "warning"},
	}
	if !reflect.DeepEqual(s.Reasons, want) {
		t.Errorf("reasons = %+v", s.Reasons)
	}

	s = ParseStatus(goipp.Attributes{
		"printer-state": {{Tag: goipp.TagEnum, Value: 3}},
		"marker-names":  {{Tag: goipp.TagName, Value: "Black"}, {Tag: goipp.TagName, Value: "Cyan"}, {Tag: goipp.TagName, Value: "Waste"}, {Tag: goipp.TagName, Value: "Odd"}},
		"marker-levels": ints(20, -2, 150, -1),
		"marker-colors": {{Tag: goipp.TagName, Value: "#000000"}, {Tag: goipp.TagName, Value: "#00FFFF"}},
	})
	wantM := []Marker{{"Black", 20, "#000000"}, {"Cyan", -1, "#00FFFF"}, {"Waste", 100, ""}, {"Odd", -1, ""}}
	if !reflect.DeepEqual(s.Markers, wantM) {
		t.Errorf("markers = %+v", s.Markers)
	}
	if s := ParseStatus(goipp.Attributes{}); s.Reasons == nil || s.Markers == nil {
		t.Error("empty lists must be non-nil so JSON says []")
	}
}

// Buggy firmware: a bare suffix must not panic, and one code reported twice shows once, most severe.
func TestParseStatusOddReasons(t *testing.T) {
	s := ParseStatus(goipp.Attributes{"printer-state-reasons": kw("-error", "-report", "toner-low-report", "toner-low-error", "toner-low-warning")})
	if len(s.Reasons) != 1 || s.Reasons[0].Code != "toner-low" || s.Reasons[0].Severity != "error" {
		t.Fatalf("got %+v", s.Reasons)
	}
}
