package jobs

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/ipp"
	"github.com/bytefoss/printery/internal/testpage"
)

// TestPage saves the built-in test PDF and prints it like any other job, with the
// printer's still-valid defaults, so it shows up in Jobs.
func (s *Service) TestPage(ctx context.Context, u auth.User, printerID string) ([]Job, error) {
	p, err := s.Printers.Get(ctx, printerID)
	if err != nil {
		return nil, err
	}
	caps, err := s.capabilities(ctx, p)
	if err != nil {
		return nil, err
	}
	f, err := s.Files.Save(ctx, u.ID, "Test page.pdf", bytes.NewReader(testpage.PDF(p.Name, s.now())))
	if err != nil {
		return nil, err
	}
	return s.Submit(ctx, u, p.ID, []string{f.ID}, CleanDefaults(p.Defaults, caps))
}

// CleanDefaults returns the saved defaults the printer still supports. Each field is checked
// on its own, so one stale option (e.g. duplex removed) doesn't throw away the rest.
func CleanDefaults(raw json.RawMessage, c ipp.Capabilities) Options {
	var s Options
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return Options{}
	}
	var o Options
	keep := func(one Options, apply func()) {
		if Validate(one, c, 0) == nil {
			apply()
		}
	}
	keep(Options{Copies: s.Copies}, func() { o.Copies = s.Copies })
	keep(Options{Sides: s.Sides}, func() { o.Sides = s.Sides })
	keep(Options{ColorMode: s.ColorMode}, func() { o.ColorMode = s.ColorMode })
	keep(Options{Media: s.Media}, func() { o.Media = s.Media })
	keep(Options{Orientation: s.Orientation}, func() { o.Orientation = s.Orientation })
	keep(Options{NumberUp: s.NumberUp}, func() { o.NumberUp = s.NumberUp })
	keep(Options{Quality: s.Quality}, func() { o.Quality = s.Quality })
	keep(Options{FitToPage: s.FitToPage}, func() { o.FitToPage = s.FitToPage })
	keep(Options{Collate: s.Collate}, func() { o.Collate = s.Collate })
	return o
}
