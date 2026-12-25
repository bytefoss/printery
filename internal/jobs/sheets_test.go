package jobs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// sheetCase is one entry of testdata/sheets.json, which the web preview is tested against too.
type sheetCase struct {
	Name    string       `json:"name"`
	Kind    string       `json:"kind"`
	Pages   [][2]float64 `json:"pages"`
	Options Options      `json:"options"`
	Sides   []side       `json:"sides"`
}

type side struct {
	Landscape bool   `json:"landscape"`
	Words     []word `json:"words,omitempty"`
}

// word is ["A1", x, y] in JSON: its centre as a fraction of the side, from the top left.
type word struct {
	Text string
	X, Y float64
}

func (w *word) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &[]any{&w.Text, &w.X, &w.Y})
}

func (w word) MarshalJSON() ([]byte, error) {
	round := func(f float64) float64 { return math.Round(f*1000) / 1000 }
	return json.Marshal([]any{w.Text, round(w.X), round(w.Y)})
}

func loadSheets(t *testing.T) []sheetCase {
	t.Helper()
	b, err := os.ReadFile("testdata/sheets.json")
	require.NoError(t, err)
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var cs []sheetCase
	require.NoError(t, d.Decode(&cs))
	return cs
}

// wordsPDF makes a PDF whose page n has the word A<n> centred at a quarter and B<n> at three
// quarters of its width and height, from the top left.
func wordsPDF(pages [][2]float64) []byte {
	objs := []string{"<</Type/Catalog/Pages 2 0 R>>", "", "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>"}
	kids := ""
	for i, p := range pages {
		w, h := p[0], p[1]
		// At 24 points "A1" is 29.4 wide and its box is centred 6.1 above the baseline.
		s := fmt.Sprintf("BT /F1 24 Tf 1 0 0 1 %.2f %.2f Tm (A%d) Tj 1 0 0 1 %.2f %.2f Tm (B%d) Tj ET",
			w/4-14.7, h*3/4-6.1, i+1, w*3/4-14.7, h/4-6.1, i+1)
		n := len(objs) + 1
		kids += fmt.Sprintf("%d 0 R ", n)
		objs = append(objs,
			fmt.Sprintf("<</Type/Page/Parent 2 0 R/MediaBox[0 0 %g %g]/Contents %d 0 R/Resources<</Font<</F1 3 0 R>>>>>>", w, h, n+1),
			fmt.Sprintf("<</Length %d>>\nstream\n%s\nendstream", len(s), s))
	}
	objs[1] = fmt.Sprintf("<</Type/Pages/Kids[%s]/Count %d>>", kids, len(pages))
	out := "%PDF-1.4\n"
	xref := fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for i, o := range objs {
		xref += fmt.Sprintf("%010d 00000 n \n", len(out))
		out += fmt.Sprintf("%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	return []byte(out + xref + fmt.Sprintf("trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, len(out)))
}

// paper is a side as a viewer shows it, in points, with the page's own /Rotate applied.
type paper struct{ W, H float64 }

var (
	pageRe = regexp.MustCompile(`Page +\d+ size: +([\d.]+) x ([\d.]+) pts.*\r?\nPage +\d+ rot: +(\d+)`)
	wordRe = regexp.MustCompile(`<word xMin="([-\d.]+)" yMin="([-\d.]+)" xMax="([-\d.]+)" yMax="([-\d.]+)">([^<]*)</word>`)
)

func num(s string) float64 { f, _ := strconv.ParseFloat(s, 64); return f }

// parsePapers reads `pdfinfo -f 1 -l N`, which gives the size before /Rotate.
func parsePapers(info string) (ps []paper) {
	for _, m := range pageRe.FindAllStringSubmatch(info, -1) {
		p := paper{num(m[1]), num(m[2])}
		if m[3] == "90" || m[3] == "270" {
			p.W, p.H = p.H, p.W
		}
		ps = append(ps, p)
	}
	return ps
}

// parseSides reads `pdftotext -bbox`. Its word boxes have /Rotate applied but its page sizes
// do not, so the sizes come from parsePapers.
func parseSides(bbox string, ps []paper) ([]side, error) {
	pages := strings.Split(bbox, "<page ")[1:]
	if len(pages) != len(ps) {
		return nil, fmt.Errorf("pdftotext found %d pages, pdfinfo %d", len(pages), len(ps))
	}
	ss := make([]side, len(ps))
	for i, p := range ps {
		ss[i].Landscape = p.W > p.H
		for _, m := range wordRe.FindAllStringSubmatch(pages[i], -1) {
			w := word{m[5], (num(m[1]) + num(m[3])) / 2 / p.W, (num(m[2]) + num(m[4])) / 2 / p.H}
			if w.X > 0 && w.X < 1 && w.Y > 0 && w.Y < 1 {
				ss[i].Words = append(ss[i].Words, w)
			}
		}
	}
	return ss, nil
}

// photoSide reads a side drawn by `pdftoppm -gray` that holds one wide, black photo. imagetopdf
// turns the photo, never the page: a photo lying across the page means the sheet is turned.
func photoSide(pgm []byte) (s side, ink string, err error) {
	r := bytes.NewReader(pgm)
	var w, h, top int
	if _, err := fmt.Fscanf(r, "P5\n%d %d\n%d\n", &w, &h, &top); err != nil {
		return s, "", err
	}
	px, _ := io.ReadAll(r)
	if len(px) < w*h {
		return s, "", errors.New("picture is cut short")
	}
	x0, y0, x1, y1 := w, h, 0, 0
	for i, v := range px[:w*h] {
		if v < 128 {
			x, y := i%w, i/w
			x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x+1), max(y1, y+1)
		}
	}
	if x1 == 0 {
		return s, "", errors.New("side is blank")
	}
	s.Landscape = (x1-x0 > y1-y0) == (w > h)
	return s, fmt.Sprintf("photo from %d,%d to %d,%d on a side of %dx%d", x0, y0, x1, y1, w, h), nil
}

// turn turns a side a quarter clockwise.
func turn(s side) side {
	out := side{Landscape: !s.Landscape}
	for _, w := range s.Words {
		out.Words = append(out.Words, word{w.Text, 1 - w.Y, w.X})
	}
	return out
}

const sheetTolerance = 0.06

// misses counts what differs between two sides; 0 is a match.
func misses(want, got side) int {
	n := max(len(got.Words)-len(want.Words), 0)
	if want.Landscape != got.Landscape {
		n++
	}
	for _, w := range want.Words {
		found := false
		for _, g := range got.Words {
			found = found || g.Text == w.Text && math.Abs(g.X-w.X) <= sheetTolerance && math.Abs(g.Y-w.Y) <= sheetTolerance
		}
		if !found {
			n++
		}
	}
	return n
}

// align turns got by the quarters that bring it closest to want: which way the paper lies in
// the printer doesn't matter. Without words there is nothing to tell a turn by, so none is allowed.
func align(want, got side) (best side, quarters, missed int) {
	best, missed = got, misses(want, got)
	for q := 1; q < 4 && len(want.Words) > 0; q++ {
		got = turn(got)
		if n := misses(want, got); n < missed {
			best, quarters, missed = got, q, n
		}
	}
	return best, quarters, missed
}

func TestSheetCasesAreComplete(t *testing.T) {
	names := map[string]bool{}
	for _, c := range loadSheets(t) {
		require.False(t, names[c.Name], "%s: used twice", c.Name)
		names[c.Name] = true
		require.NotEmpty(t, c.Options.Media, c.Name)
		n, err := ParseRanges(c.Options.PageRanges, len(c.Pages))
		require.NoError(t, err, c.Name)
		charge, err := Charge(c.Options, len(c.Pages))
		require.NoError(t, err, c.Name)
		require.Len(t, c.Sides, charge, "%s: sides differ from the quota", c.Name)
		words := map[string]bool{}
		for _, s := range c.Sides {
			for _, w := range s.Words {
				words[w.Text] = true
			}
		}
		if c.Kind == "png" {
			n = 0
		}
		require.Len(t, words, 2*n, "%s: two words a page", c.Name)
	}
}

func TestReadingMeasuredSides(t *testing.T) {
	ps := parsePapers("Pages:           2\nPage    1 size:  841.89 x 595.276 pts (A4)\nPage    1 rot:   90\n" +
		"Page    2 size:  612 x 792 pts (letter)\nPage    2 rot:   0\n")
	require.Equal(t, []paper{{595.276, 841.89}, {612, 792}}, ps)

	ss, err := parseSides(`<doc>
  <page width="841.890000" height="595.276000">
    <word xMin="138.819000" yMin="200.472500" xMax="158.819000" yMax="220.472500">A1</word>
    <word xMin="-40.000000" yMin="10.000000" xMax="-20.000000" yMax="20.000000">B1</word>
  </page>
  <page width="612.000000" height="792.000000">
  </page>
</doc>`, ps)
	require.NoError(t, err)
	require.Len(t, ss, 2)
	require.False(t, ss[0].Landscape)
	b, err := json.Marshal(ss[0])
	require.NoError(t, err)
	require.JSONEq(t, `{"landscape":false,"words":[["A1",0.25,0.25]]}`, string(b))
	_, err = parseSides("<doc></doc>", ps)
	require.Error(t, err)

	// A wide photo turned on a 3x4 page, then upright on it.
	s, _, err := photoSide([]byte("P5\n3 4\n255\n\xff\x00\xff\xff\x00\xff\xff\x00\xff\xff\xff\xff"))
	require.NoError(t, err)
	require.True(t, s.Landscape)
	s, _, err = photoSide([]byte("P5\n3 4\n255\n\xff\xff\xff\x00\x00\xff\xff\xff\xff\xff\xff\xff"))
	require.NoError(t, err)
	require.False(t, s.Landscape)
}

func TestAlignAllowsOnlyWholeTurns(t *testing.T) {
	want := side{Landscape: true, Words: []word{{"A1", .125, .25}, {"B1", .375, .75}}}
	got := want
	for q := range 4 {
		s, turned, missed := align(want, got)
		require.Zero(t, missed)
		require.Equal(t, want, s)
		require.Equal(t, (4-q)%4, turned)
		got = turn(got)
	}
	_, _, missed := align(want, side{Landscape: true, Words: []word{{"A1", .125, .32}, {"B1", .375, .75}}})
	require.Equal(t, 1, missed)
	_, _, missed = align(want, side{Landscape: true, Words: append([]word{{"A2", .5, .5}}, want.Words...)})
	require.Equal(t, 1, missed)
	_, _, missed = align(side{Landscape: true}, side{})
	require.Equal(t, 1, missed, "a photo has no words, so its turn counts")
}
