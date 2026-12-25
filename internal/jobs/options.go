// Package jobs turns user print options into validated `lp` arguments.
package jobs

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bytefoss/printery/internal/ipp"
)

var (
	// ErrUnsupportedOption: the printer does not offer the requested option or value.
	ErrUnsupportedOption = errors.New("unsupported option")
	// ErrBadRange: the page range string is malformed or out of bounds.
	ErrBadRange = errors.New("bad page range")
)

// Options zero values mean "printer default / not sent".
type Options struct {
	Copies      int    `json:"copies"`
	PageRanges  string `json:"page_ranges"`
	Sides       string `json:"sides"`
	ColorMode   string `json:"color_mode"`
	Media       string `json:"media"`
	Orientation int    `json:"orientation"`
	NumberUp    int    `json:"number_up"`
	FitToPage   bool   `json:"fit_to_page"`
	Collate     bool   `json:"collate"`
	Quality     int    `json:"quality"`
}

// safeValue keeps printer-advertised values from smuggling extra -o keys (CUPS splits on space, comma and '=').
var safeValue = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// compact canonicalises a range list: whitespace is allowed only around "-" and ",".
func compact(s string) (string, error) {
	var parts []string
	for _, part := range strings.Split(strings.TrimSpace(s), ",") {
		lo, hi, isRange := strings.Cut(part, "-")
		lo, hi = strings.TrimSpace(lo), strings.TrimSpace(hi)
		if strings.ContainsAny(lo+hi, " \t\r\n") {
			return "", fmt.Errorf("%w: %q is not a page or range like 3 or 2-5", ErrBadRange, strings.TrimSpace(part))
		}
		if isRange {
			lo += "-" + hi
		}
		parts = append(parts, lo)
	}
	return strings.Join(parts, ","), nil
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// ParseRanges returns how many distinct pages the ranges select ("" = all pages).
// pages == 0 means the page count is unknown: only syntax is checked.
func ParseRanges(s string, pages int) (int, error) {
	s, err := compact(s)
	if err != nil {
		return 0, err
	}
	if s == "" {
		return pages, nil
	}
	var spans [][2]int
	for _, part := range strings.Split(s, ",") {
		lo, hi, isRange := strings.Cut(part, "-")
		if !isRange {
			hi = lo
		}
		a, errA := strconv.Atoi(lo)
		b, errB := strconv.Atoi(hi)
		if !isDigits(lo) || !isDigits(hi) || errA != nil || errB != nil {
			return 0, fmt.Errorf("%w: %q is not a page or range like 3 or 2-5", ErrBadRange, part)
		}
		switch {
		case a < 1:
			return 0, fmt.Errorf("%w: %q starts before page 1", ErrBadRange, part)
		case a > b:
			return 0, fmt.Errorf("%w: %q ends before it starts", ErrBadRange, part)
		case pages > 0 && b > pages:
			return 0, fmt.Errorf("%w: %q is past the last page (%d)", ErrBadRange, part, pages)
		}
		spans = append(spans, [2]int{a, b})
	}
	slices.SortFunc(spans, func(x, y [2]int) int { return x[0] - y[0] })
	n, end := 0, 0
	for _, sp := range spans {
		if sp[1] > end {
			n += sp[1] - max(sp[0], end+1) + 1
			end = sp[1]
		}
	}
	return n, nil
}

func checkStr(name, v string, allowed []string) error {
	if v == "" {
		return nil
	}
	if !slices.Contains(allowed, v) || !safeValue.MatchString(v) {
		return fmt.Errorf("%w: %s %q is not supported by this printer", ErrUnsupportedOption, name, v)
	}
	return nil
}

func checkInt(name string, v int, allowed []int) error {
	if v != 0 && !slices.Contains(allowed, v) {
		return fmt.Errorf("%w: %s %d is not supported by this printer", ErrUnsupportedOption, name, v)
	}
	return nil
}

// Validate checks o against what the printer advertises; pages is the document page count (0 = unknown).
func Validate(o Options, c ipp.Capabilities, pages int) error {
	maxCopies := c.MaxCopies
	if maxCopies <= 0 {
		maxCopies = 999
	}
	if o.Copies < 0 || o.Copies > maxCopies {
		return fmt.Errorf("%w: copies must be between 1 and %d", ErrUnsupportedOption, maxCopies)
	}
	if o.FitToPage && !c.FitToPage {
		return fmt.Errorf("%w: fit_to_page is not supported by this printer", ErrUnsupportedOption)
	}
	if o.Collate && !c.Collate {
		return fmt.Errorf("%w: collate is not supported by this printer", ErrUnsupportedOption)
	}
	for _, err := range []error{
		checkStr("sides", o.Sides, c.Sides),
		checkStr("color_mode", o.ColorMode, c.ColorModes),
		checkStr("media", o.Media, c.Media),
		checkInt("orientation", o.Orientation, c.Orientations),
		checkInt("number_up", o.NumberUp, c.NumberUp),
		checkInt("quality", o.Quality, c.Qualities),
	} {
		if err != nil {
			return err
		}
	}
	_, err := ParseRanges(o.PageRanges, pages)
	return err
}

// LpArgs builds `lp` flags from already-validated options; each value is a single argv element.
// page-ranges counts sheets when number-up > 1; Submit cuts the pages out instead.
func LpArgs(o Options) []string {
	var a []string
	opt := func(kv string) { a = append(a, "-o", kv) }
	if o.Copies > 1 {
		a = append(a, "-n", strconv.Itoa(o.Copies))
	}
	if r, err := compact(o.PageRanges); err == nil && r != "" {
		opt("page-ranges=" + r)
	}
	if o.Sides != "" {
		opt("sides=" + o.Sides)
	}
	if o.ColorMode != "" {
		opt("print-color-mode=" + o.ColorMode)
	}
	if o.Media != "" {
		opt("media=" + o.Media)
	}
	if o.Orientation != 0 {
		opt("orientation-requested=" + strconv.Itoa(o.Orientation))
	}
	if o.NumberUp != 0 {
		opt("number-up=" + strconv.Itoa(o.NumberUp))
	}
	if o.FitToPage {
		opt("fit-to-page")
	}
	if o.Quality != 0 {
		opt("print-quality=" + strconv.Itoa(o.Quality))
	}
	if o.Copies > 1 && o.Collate {
		opt("collate=true")
	}
	return a
}
