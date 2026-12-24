package jobs

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/bytefoss/printery/internal/ipp"
)

func TestParseRanges(t *testing.T) {
	ok := []struct {
		s     string
		pages int
		want  int
	}{
		{"", 3, 3}, {"1-2,3", 3, 3}, {"2", 3, 1}, {" 1 - 2 ", 3, 2},
		{"1-3,2-4", 4, 4}, {"1 , 2 - 3", 3, 3}, {"", 0, 0}, {"7-9", 0, 3},
	}
	for _, c := range ok {
		got, err := ParseRanges(c.s, c.pages)
		if err != nil || got != c.want {
			t.Errorf("ParseRanges(%q,%d) = %d, %v; want %d", c.s, c.pages, got, err, c.want)
		}
	}
	bad := []struct {
		s     string
		pages int
		in    string
	}{
		{"5-2", 9, "5-2"}, {"0", 3, "0"}, {"1-999", 3, "999"}, {"a", 3, "a"},
		{"1,,2", 3, ""}, {"1-", 3, "1-"}, {"-2", 3, "-2"}, {"1-2-3", 3, "1-2-3"},
		{"99999999999999999999", 0, "99999999999999999999"}, {"1;2", 3, "1;2"},
		{"1 2", 3, "1 2"}, {"1-2 3", 3, "1-2 3"}, {"1, 2 3", 3, "2 3"},
	}
	for _, c := range bad {
		_, err := ParseRanges(c.s, c.pages)
		if err == nil || !errors.Is(err, ErrBadRange) || !strings.Contains(err.Error(), c.in) {
			t.Errorf("ParseRanges(%q,%d) err = %v; want ErrBadRange containing %q", c.s, c.pages, err, c.in)
		}
	}
}

var duplexCaps = ipp.Capabilities{
	Sides: []string{"one-sided", "two-sided-long-edge"}, ColorModes: []string{"color", "monochrome"},
	Media: []string{"iso_a4_210x297mm", "na_letter_8.5x11in"}, MaxCopies: 99,
	NumberUp: []int{1, 2, 4}, Qualities: []int{3, 4, 5}, Orientations: []int{3, 4},
	FitToPage: true, Collate: true,
}

func TestValidateRejectsUnsupported(t *testing.T) {
	simplex := ipp.Capabilities{Sides: []string{"one-sided"}, MaxCopies: 5}
	cases := []struct {
		name string
		o    Options
		c    ipp.Capabilities
		want string
	}{
		{"sides", Options{Sides: "two-sided-long-edge"}, simplex, "sides"},
		{"color", Options{ColorMode: "color"}, simplex, "color"},
		{"media", Options{Media: "iso_a3_297x420mm"}, duplexCaps, "media"},
		{"orientation", Options{Orientation: 5}, duplexCaps, "orientation"},
		{"number_up", Options{NumberUp: 6}, duplexCaps, "number"},
		{"quality", Options{Quality: 9}, duplexCaps, "quality"},
		{"fit", Options{FitToPage: true}, simplex, "fit"},
		{"collate", Options{Copies: 2, Collate: true}, simplex, "collate"},
		{"hostile value", Options{Media: "a,b=c"}, ipp.Capabilities{Media: []string{"a,b=c"}}, "media"},
	}
	for _, c := range cases {
		err := Validate(c.o, c.c, 3)
		if !errors.Is(err, ErrUnsupportedOption) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v; want ErrUnsupportedOption mentioning %q", c.name, err, c.want)
		}
	}
	if err := Validate(Options{Sides: "two-sided-long-edge", ColorMode: "color", Media: "iso_a4_210x297mm",
		Orientation: 3, NumberUp: 2, Quality: 4, FitToPage: true, Copies: 2, Collate: true, PageRanges: "1-2"}, duplexCaps, 3); err != nil {
		t.Errorf("valid options rejected: %v", err)
	}
	if err := Validate(Options{PageRanges: "1-999"}, duplexCaps, 3); !errors.Is(err, ErrBadRange) {
		t.Errorf("range err = %v", err)
	}
}

func TestValidateCopiesBounds(t *testing.T) {
	cases := []struct {
		copies, max int
		ok          bool
	}{{0, 99, true}, {99, 99, true}, {100, 99, false}, {-1, 99, false}, {999, 0, true}, {1000, 0, false}}
	for _, c := range cases {
		err := Validate(Options{Copies: c.copies}, ipp.Capabilities{MaxCopies: c.max}, 1)
		if (err == nil) != c.ok {
			t.Errorf("copies %d max %d: err = %v", c.copies, c.max, err)
		}
		if err != nil && !errors.Is(err, ErrUnsupportedOption) {
			t.Errorf("copies err not ErrUnsupportedOption: %v", err)
		}
	}
}

func TestLpArgsOrderAndOmission(t *testing.T) {
	if got := LpArgs(Options{}); len(got) != 0 {
		t.Errorf("zero options = %v", got)
	}
	if got := LpArgs(Options{Copies: 1, Collate: true}); len(got) != 0 {
		t.Errorf("single copy = %v", got)
	}
	got := LpArgs(Options{Copies: 3, PageRanges: " 1 - 2, 4 ", Sides: "two-sided-long-edge", ColorMode: "monochrome",
		Media: "iso_a4_210x297mm", Orientation: 4, NumberUp: 2, FitToPage: true, Quality: 5, Collate: true})
	want := []string{"-n", "3", "-o", "page-ranges=1-2,4", "-o", "sides=two-sided-long-edge", "-o", "print-color-mode=monochrome",
		"-o", "media=iso_a4_210x297mm", "-o", "orientation-requested=4", "-o", "number-up=2", "-o", "fit-to-page",
		"-o", "print-quality=5", "-o", "collate=true"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}
