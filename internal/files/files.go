package files

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

var (
	ErrTooLarge    = errors.New("file is too large")
	ErrEmpty       = errors.New("file is empty")
	ErrUnsupported = errors.New("unsupported file type (PDF, JPEG, PNG and UTF-8 text only)")
	ErrEncrypted   = errors.New("PDF is password-protected")
	ErrCorrupt     = errors.New("PDF is damaged or unreadable")
	ErrTooSlow     = errors.New("PDF took too long to read")
	ErrNotFound    = errors.New("file not found")
	ErrNeedsFull   = errors.New("Office documents (Word, Excel, PowerPoint, OpenDocument, RTF) need the full image")
	ErrConvert     = errors.New("couldn't convert to PDF")
)

type File struct {
	ID, OriginalName string
	Kind             Kind
	Size             int64
	Pages            int
	Path, PrintPath  string
	UserID           int64
	CreatedAt        time.Time
}

type Store struct {
	DB       *sql.DB
	Dir      string
	MaxBytes int64
	ToPDF    func(ctx context.Context, src, dst string) error
	// Office converts Office documents to PDF; nil (the slim image) rejects them with ErrNeedsFull.
	Office func(ctx context.Context, src, dst string) error
	// OfficeSlot serializes conversions (default: shared, one at a time); LibreOffice is heavy on a Pi.
	OfficeSlot chan struct{}
	Now        func() time.Time

	// Optional overrides: page counter, per-operation timeout (default 60s) and the
	// semaphore bounding concurrent parsing/conversion (default: shared, 2 slots).
	Count   func(ctx context.Context, path string) (int, error)
	Timeout time.Duration
	Slots   chan struct{}
}

func init() { api.DisableConfigDir() }

func cleanName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	if name == "." || name == "/" || name == ".." {
		name = "file"
	}
	for len(name) > 255 {
		_, n := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-n]
	}
	return name
}

// Save streams r to Dir/<id>, validates it and records it. On any error nothing is left behind.
func (s *Store) Save(ctx context.Context, userID int64, name string, r io.Reader) (f File, err error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return File{}, err
	}
	id := hex.EncodeToString(b[:])
	path := filepath.Join(s.Dir, id)
	pdfPath := path + ".pdf"
	defer func() {
		if err != nil {
			os.Remove(path)
			os.Remove(pdfPath)
		}
	}()

	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return File{}, err
	}
	n, err := io.Copy(out, io.LimitReader(r, s.MaxBytes+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return File{}, err
	case n > s.MaxBytes:
		return File{}, ErrTooLarge
	case n == 0:
		return File{}, ErrEmpty
	}

	in, err := os.Open(path)
	if err != nil {
		return File{}, err
	}
	head := make([]byte, 512)
	hn, _ := io.ReadFull(in, head)
	in.Close()
	kind, ok := Sniff(head[:hn])
	if !ok {
		return File{}, ErrUnsupported
	}
	if kind == kindZip {
		if !officeZip(path) {
			return File{}, ErrUnsupported
		}
		kind = KindOffice
	}

	f = File{ID: id, OriginalName: cleanName(name), Kind: kind, Size: n, Path: path, PrintPath: path, UserID: userID, Pages: 1}
	switch kind {
	case KindPDF:
		if f.Pages, err = s.count(ctx, path); err != nil {
			return File{}, err
		}
	case KindText:
		if s.ToPDF == nil {
			return File{}, errors.New("text conversion is not configured")
		}
		if err = s.bounded(ctx, func(c context.Context) error { return s.ToPDF(c, path, pdfPath) }); err != nil {
			if errors.Is(err, ErrTooLarge) {
				return File{}, err
			}
			return File{}, fmt.Errorf("convert text to PDF: %w", err)
		}
		f.PrintPath = pdfPath
		if f.Pages, err = s.count(ctx, pdfPath); err != nil {
			return File{}, fmt.Errorf("converted text: %w", err)
		}
	case KindOffice:
		if s.Office == nil {
			return File{}, ErrNeedsFull
		}
		if err = s.convertOffice(ctx, path, pdfPath); err != nil {
			return File{}, err
		}
		f.PrintPath = pdfPath
		if f.Pages, err = s.count(ctx, pdfPath); err != nil {
			return File{}, fmt.Errorf("%w: %v", ErrConvert, err)
		}
	}

	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	f.CreatedAt = now()
	_, err = s.DB.ExecContext(ctx, `INSERT INTO files(id,user_id,original_name,kind,size,pages,path,print_path,created_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, f.ID, userID, f.OriginalName, string(kind), n, f.Pages, f.Path, f.PrintPath, f.CreatedAt.Unix())
	if err != nil {
		return File{}, err
	}
	return f, nil
}

var defaultSlots = make(chan struct{}, 2)

// bounded runs fn under the concurrency semaphore and a deadline. Hostile PDFs can burn
// CPU and memory in the parser, so only a couple run at once and none runs forever.
func (s *Store) bounded(ctx context.Context, fn func(context.Context) error) error {
	slots := s.Slots
	if slots == nil {
		slots = defaultSlots
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	d := s.Timeout
	if d == 0 {
		d = 60 * time.Second
	}
	tctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	err := fn(tctx)
	if err != nil && ctx.Err() == nil && errors.Is(tctx.Err(), context.DeadlineExceeded) {
		return ErrTooSlow
	}
	return err
}

// count returns the page count; the pdfcpu parser can panic on hostile input, which is "corrupt".
func (s *Store) count(ctx context.Context, path string) (pages int, err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("pdf page count panicked", "panic", r)
			pages, err = 0, ErrCorrupt
		}
	}()
	fn := s.Count
	if fn == nil {
		fn = func(c context.Context, p string) (int, error) { return pdfPages(c, p, s.MaxBytes) }
	}
	err = s.bounded(ctx, func(c context.Context) (e error) {
		pages, e = fn(c, path)
		return e
	})
	return pages, err
}

// pdfConf sets tighter limits than pdfcpu's defaults (which allow ~0.5 GiB per stream).
func pdfConf(maxBytes int64) *model.Configuration {
	conf := model.NewDefaultConfiguration()
	const mb = 1 << 20
	conf.Limits.MaxObjectBytes = 16 * mb
	conf.Limits.MaxStreamBytes = maxBytes
	conf.Limits.MaxDecodeBytes = 64 * mb
	conf.Limits.MaxImagePixels = 50_000_000
	conf.Limits.MaxImageBytes = 128 * mb
	conf.Limits.MaxObjectCount = 2_000_000
	conf.Limits.MaxObjectStreamCount = 100_000
	conf.Limits.MaxXRefEntries = 2_000_000
	return conf
}

func pdfPages(ctx context.Context, path string, maxBytes int64) (int, error) {
	fh, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer fh.Close()
	n, err := api.PageCount(ctx, fh, pdfConf(maxBytes))
	switch {
	case err == nil && n > 0:
		return n, nil
	case errors.Is(err, pdfcpu.ErrWrongPassword):
		return 0, ErrEncrypted
	case ctx.Err() != nil:
		return 0, ctx.Err()
	}
	return 0, ErrCorrupt
}
func (s *Store) Get(ctx context.Context, id string) (File, error) {
	var f File
	var kind string
	var created int64
	err := s.DB.QueryRowContext(ctx, `SELECT id,user_id,original_name,kind,size,pages,path,print_path,created_at
		FROM files WHERE id=? AND deleted_at IS NULL`, id).
		Scan(&f.ID, &f.UserID, &f.OriginalName, &kind, &f.Size, &f.Pages, &f.Path, &f.PrintPath, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return File{}, ErrNotFound
	}
	if err != nil {
		return File{}, err
	}
	f.Kind, f.CreatedAt = Kind(kind), time.Unix(created, 0)
	return f, nil
}

// Remove deletes the row and both files; used to roll back a failed multi-file upload.
func (s *Store) Remove(ctx context.Context, id string) error {
	f, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM files WHERE id=?`, id); err != nil {
		return err
	}
	os.Remove(f.Path)
	os.Remove(f.PrintPath)
	return nil
}

type limitWriter struct {
	w io.Writer
	n int64
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.n {
		return 0, ErrTooLarge
	}
	l.n -= int64(len(p))
	return l.w.Write(p)
}

// CupsfilterToPDF returns a ToPDF that renders plain text with cupsfilter (stdout goes to
// dst); output beyond maxBytes aborts with ErrTooLarge.
func CupsfilterToPDF(maxBytes int64) func(ctx context.Context, src, dst string) error {
	return func(ctx context.Context, src, dst string) error {
		out, err := os.Create(dst)
		if err != nil {
			return err
		}
		defer out.Close()
		cmd := exec.CommandContext(ctx, "cupsfilter", "-m", "application/pdf", "-i", "text/plain", src)
		cmd.Stdout = &limitWriter{w: out, n: maxBytes}
		if err := cmd.Run(); err != nil {
			os.Remove(dst)
			return err
		}
		return nil
	}
}
