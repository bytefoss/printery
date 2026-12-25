//go:build integration

package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/cups"
	"github.com/bytefoss/printery/internal/files"
)

const sheetQueue = "p_sheets01"

var (
	ppdLines     = regexp.MustCompile(`(?m)^\*(DefaultPageSize|(PageSize|ImageableArea|PaperDimension) (A4|Letter)\b|LandscapeOrientation|cupsFilter2).*`)
	scalingLines = regexp.MustCompile(`(?m)^DEBUG: (pdftopdf: .*scal|Using .* orientation).*`)
)

// sheetPPD starts cupsd with a driverless queue, as Printery adds one, and returns the queue's PPD.
func sheetPPD(t *testing.T) string {
	t.Helper()
	ctx := startCupsd(t)
	startPrinter(t)
	cl := cups.Client{R: cups.ExecRunner{Env: []string{"CUPS_SERVER=" + testSocket}}}
	require.NoError(t, cl.AddQueue(ctx, sheetQueue, "ipp://localhost:8631/ipp/print", ""))
	t.Cleanup(func() { _ = cl.RemoveQueue(context.Background(), sheetQueue) })
	// cupsd keeps its files next to the cupsd.conf it was given.
	ppd, err := filepath.Abs("../../docker/ppd/" + sheetQueue + ".ppd")
	require.NoError(t, err)
	b, err := os.ReadFile(ppd)
	require.NoError(t, err)
	for _, l := range ppdLines.FindAllString(string(b), -1) {
		t.Log("PPD: " + l)
	}
	require.Contains(t, string(b), "*PageSize A4:")
	require.Contains(t, string(b), "*PageSize Letter:")
	return ppd
}

// filterRunner stands in for lp: cupsfilter takes the same flags, and writes what the printer
// would get to out. cupsd also turns media into PageSize first; the filters look it up in the
// PPD with the same CUPS function (cupsMarkOptions), so the size is the same without that.
type filterRunner struct{ ppd, mime, out, log string }

// newFilterRunner shows everything cupsfilter said if the test fails, wherever it fails.
func newFilterRunner(t *testing.T, ppd, mime, out string) *filterRunner {
	r := &filterRunner{ppd: ppd, mime: mime, out: out}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("cupsfilter said:\n%s", r.log)
		}
	})
	return r
}

func (r *filterRunner) Run(ctx context.Context, _ string, args ...string) ([]byte, error) {
	f, err := os.Create(r.out)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "cupsfilter",
		append([]string{"-p", r.ppd, "-i", r.mime, "-m", "application/vnd.cups-pdf"}, args...)...)
	cmd.Env = append(os.Environ(), "CUPS_SERVER="+testSocket)
	cmd.WaitDelay = 2 * time.Second // a stuck filter it started must not hold up Run
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = f, &stderr
	err = cmd.Run()
	r.log = stderr.String()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("cupsfilter: %w", ctx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("cupsfilter: %w", err)
	}
	return []byte("request id is " + sheetQueue + "-1 (1 file(s))\n"), nil
}

func poppler(t *testing.T, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	require.NoError(t, err, "%s: %s", name, stderr.String())
	return string(out)
}

// measure reads the sides of a printed PDF as they lie on the paper.
func measure(t *testing.T, path string) ([]paper, []side) {
	t.Helper()
	info := poppler(t, "pdfinfo", "-f", "1", "-l", "9999", path)
	bbox := poppler(t, "pdftotext", "-bbox", path, "-")
	ps := parsePapers(info)
	ss, err := parseSides(bbox, ps)
	if err != nil || len(ps) == 0 {
		t.Fatalf("can't read the printed PDF: %d pages, err %v\npdfinfo:\n%s\npdftotext:\n%s", len(ps), err, info, bbox)
	}
	return ps, ss
}

func TestSheetsMatchTheFilter(t *testing.T) {
	ppd := sheetPPD(t)
	for _, c := range loadSheets(t) {
		t.Run(c.Name, func(t *testing.T) {
			dir := t.TempDir()
			f := files.File{ID: "f", OriginalName: "in." + c.Kind, Kind: files.Kind(c.Kind), PrintPath: filepath.Join(dir, "in."+c.Kind)}
			in, mime := wordsPDF(c.Pages), "application/pdf"
			if c.Kind == "png" {
				var b bytes.Buffer
				require.NoError(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, int(c.Pages[0][0]), int(c.Pages[0][1])))))
				in, mime = b.Bytes(), "image/png"
			}
			require.NoError(t, os.WriteFile(f.PrintPath, in, 0o644))

			r := newFilterRunner(t, ppd, mime, filepath.Join(dir, "out.pdf"))
			svc := &Service{Files: &files.Store{Dir: dir, MaxBytes: 1 << 20}, Cups: &cups.Client{R: r}}
			_, err := svc.print(context.Background(), sheetQueue, f, c.Options)
			require.NoError(t, err)
			for _, l := range scalingLines.FindAllString(r.log, -1) {
				t.Log(l)
			}

			papers, got := measure(t, r.out)
			if c.Kind == "png" {
				t.Logf("papers %+v, sides %+v", papers, got)
				require.Len(t, got, 1)
				s, ink, err := photoSide([]byte(poppler(t, "pdftoppm", "-gray", "-r", "36", r.out)))
				require.NoError(t, err)
				t.Log(ink)
				got[0] = s
			}
			for i := range got {
				quarters := 0
				if i < len(c.Sides) {
					var missed int
					got[i], quarters, missed = align(c.Sides[i], got[i])
					if missed > 0 {
						t.Errorf("side %d differs from sheets.json in %d places", i+1, missed)
					}
				}
				t.Logf("side %d: paper %.1f x %.1f, shown here turned %d quarters clockwise", i+1, papers[i].W, papers[i].H, quarters)
			}
			b, err := json.Marshal(got)
			require.NoError(t, err)
			t.Logf(`measured "sides": %s`, b)
			if len(got) != len(c.Sides) {
				t.Errorf("%d sides, want %d", len(got), len(c.Sides))
			}
		})
	}
}

// Why Submit cuts the pages out itself: pdftopdf counts sheets, so 3-4 with two on a sheet is pages 5 to 8.
func TestRangeCountsSheetsInTheFilter(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.pdf")
	require.NoError(t, os.WriteFile(in, wordsPDF(slices.Repeat([][2]float64{{595.276, 841.89}}, 8)), 0o644))
	r := newFilterRunner(t, sheetPPD(t), "application/pdf", filepath.Join(dir, "out.pdf"))
	_, err := cups.Client{R: r}.Print(context.Background(), sheetQueue, in, "range",
		LpArgs(Options{Media: "iso_a4_210x297mm", NumberUp: 2, PageRanges: "3-4"}))
	require.NoError(t, err)

	_, ss := measure(t, r.out)
	var got [][]string
	for _, s := range ss {
		var ws []string
		for _, w := range s.Words {
			ws = append(ws, w.Text)
		}
		slices.Sort(ws)
		got = append(got, ws)
	}
	t.Logf("pages printed: %v", got)
	require.Equal(t, [][]string{{"A5", "A6", "B5", "B6"}, {"A7", "A8", "B7", "B8"}}, got)
}
