package files

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
)

// trimPattern names Trim's temp files; the janitor removes any that a crash left behind.
const trimPattern = "trim-*.pdf"

// Trim writes the pages of f.PrintPath named by ranges (e.g. "2-3,5"), in document order, to a
// temp PDF in Dir. The caller removes it.
func (s *Store) Trim(ctx context.Context, f File, ranges string) (path string, err error) {
	in, err := os.Open(f.PrintPath)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp(s.Dir, trimPattern)
	if err != nil {
		return "", err
	}
	defer func() {
		if r := recover(); r != nil {
			slog.Error("pdf trim panicked", "panic", r)
			err = ErrCorrupt
		}
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(out.Name())
			path = ""
		}
	}()
	pages := strings.Split(strings.Join(strings.Fields(ranges), ""), ",")
	err = s.bounded(ctx, func(c context.Context) error {
		err := api.Trim(c, in, out, pages, pdfConf(s.MaxBytes))
		switch {
		case err == nil:
			return nil
		case errors.Is(err, pdfcpu.ErrWrongPassword):
			return ErrEncrypted
		case c.Err() != nil:
			return c.Err()
		}
		slog.Error("pdf trim failed", "file", f.ID, "err", err)
		return ErrCorrupt
	})
	return out.Name(), err
}
