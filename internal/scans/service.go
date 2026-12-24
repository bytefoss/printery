package scans

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/bytefoss/printery/internal/auth"
	"github.com/bytefoss/printery/internal/escl"
	"github.com/bytefoss/printery/internal/printers"
)

const (
	maxPages     = 200
	maxPageBytes = 64 << 20
	maxPixels    = 100_000_000
	idleLimit    = 10 * time.Minute
	resultGrace  = time.Minute // after a download, for a browser that asks twice
	logLimit     = 50
)

var (
	ErrNotFound = errors.New("scan not found")
	ErrInUse    = errors.New("scanner in use")
	ErrWorking  = errors.New("wait until the scanner or the save is done")
	ErrFinished = errors.New("this scan is already saved")
	ErrNoPages  = errors.New("there are no pages to save")
	ErrFormat   = errors.New("format must be pdf, jpeg or png")

	errLimit   = fmt.Errorf("a scan holds at most %d pages. Save this one, then start another", maxPages)
	errBadPage = errors.New("unusable page")
	errDisk    = errors.New("couldn't store the page")
)

// inUse names who holds the scanner.
type inUse struct{ by string }

func (e inUse) Error() string        { return "Scanner busy (in use by " + e.by + ")" }
func (e inUse) Is(target error) bool { return target == ErrInUse }

// Session is one person's use of one scanner, from the first page to the saved file.
type Session struct {
	ID          string `json:"id"` // 128 random bits, hex
	ScannerID   string `json:"scanner_id"`
	ScannerName string `json:"scanner_name"`
	State       string `json:"state"` // "ready", "scanning", "saving", "finished"
	Error       string `json:"error"` // why the last scan or save stopped; "" when it went well
	Pages       []Page `json:"pages"`
	FileName    string `json:"file_name,omitempty"` // once finished
}

type Page struct {
	ID     int `json:"id"` // never reused within a session
	Width  int `json:"width"`
	Height int `json:"height"`
	dpi    int
	BW     bool `json:"bw"`
}

// Entry is one line of the scan log.
type Entry struct {
	ID          int64     `json:"id"`
	Username    string    `json:"username"`
	ScannerName string    `json:"scanner_name"`
	Pages       int       `json:"pages"`
	Format      string    `json:"format"` // "pdf", "jpeg", "png"
	CreatedAt   time.Time `json:"created_at"`
}

type session struct {
	Session
	user       auth.User
	guest      bool // started without a login: several people share this user
	dir        string
	lastPage   int
	touched    time.Time
	downloaded time.Time // first complete download of the result
	ctx        context.Context
	cancel     context.CancelFunc
	work       sync.WaitGroup // the running scan or save; Add only under Service.mu
}

// Service keeps sessions in memory: a restart ends them, and their files are deleted.
type Service struct {
	DB       *sql.DB
	Dir      string // DATA_DIR/scans
	Scanners interface {
		Scanner(context.Context, string) (printers.Scanner, error)
	}
	Client interface {
		Capabilities(context.Context, string) (escl.Capabilities, error)
		Scan(context.Context, string, escl.Settings, func(io.Reader) error) error
	}
	Now func() time.Time

	mu       sync.Mutex // guards sessions and everything in them; never held during network or disk work
	sessions map[string]*session
}

// converting admits one save at a time, so two can't exhaust a small Pi's memory.
var converting = make(chan struct{}, 1)

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (x *session) view() Session {
	v := x.Session
	v.Pages = append([]Page{}, x.Pages...)
	return v
}

// find returns u's session. Call it with mu held.
func (s *Service) find(u auth.User, id string) (*session, error) {
	x := s.sessions[id]
	if x == nil || x.user.ID != u.ID {
		return nil, ErrNotFound
	}
	return x, nil
}

// free says whether x can take new work.
func (x *session) free() error {
	switch x.State {
	case "ready":
		return nil
	case "finished":
		return ErrFinished
	}
	return ErrWorking
}

// Start opens a session on a scanner, or returns the one u already has there. Guests share one
// account, so a guest never gets an existing session: it could be a stranger's.
func (s *Service) Start(ctx context.Context, u auth.User, guest bool, scannerID string) (Session, bool, error) {
	sc, err := s.Scanners.Scanner(ctx, scannerID)
	if err != nil {
		return Session{}, false, err
	}
	s.sweep()
	id := make([]byte, 16)
	rand.Read(id)

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.sessions {
		if x.ScannerID != sc.ID || x.State == "finished" {
			continue
		}
		if x.user.ID != u.ID || x.guest || guest {
			return Session{}, false, inUse{x.user.Username}
		}
		x.touched = s.now()
		return x.view(), false, nil
	}
	x := &session{
		Session: Session{ID: hex.EncodeToString(id), ScannerID: sc.ID, ScannerName: sc.Name, State: "ready"},
		user:    u, guest: guest, touched: s.now(),
	}
	x.dir = filepath.Join(s.Dir, x.ID)
	x.ctx, x.cancel = context.WithCancel(context.Background())
	if s.sessions == nil {
		s.sessions = map[string]*session{}
	}
	s.sessions[x.ID] = x
	return x.view(), true, nil
}

// Get is what the app polls, so it doesn't count as activity.
func (s *Service) Get(u auth.User, id string) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.find(u, id)
	if err != nil {
		return Session{}, err
	}
	return x.view(), nil
}

// done ends the running work: back to "ready", or "finished" when a file name is given.
func (s *Service) done(x *session, problem, fileName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x.State, x.Error, x.touched = "ready", problem, s.now()
	if fileName != "" {
		x.State, x.FileName = "finished", fileName
	}
	x.work.Done()
}

// Scan starts scanning in the background; pages are added to the session as they arrive.
func (s *Service) Scan(ctx context.Context, u auth.User, id string, set escl.Settings) error {
	s.mu.Lock()
	x, err := s.find(u, id)
	if err == nil {
		err = x.free()
	}
	if err == nil && len(x.Pages) >= maxPages {
		err = errLimit
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	before := x.Error
	x.State, x.Error = "scanning", ""
	x.work.Add(1)
	s.mu.Unlock()

	uri, err := s.check(ctx, x.ScannerID, set)
	if err != nil {
		s.done(x, before, "")
		return err
	}
	go func() {
		err := os.MkdirAll(x.dir, 0o700)
		if err != nil {
			err = fmt.Errorf("%w: %v", errDisk, err)
		} else {
			err = s.Client.Scan(x.ctx, uri, set, func(r io.Reader) error { return s.addPage(x, set, r) })
		}
		problem := ""
		if err != nil && x.ctx.Err() == nil {
			slog.Warn("scan stopped", "scanner", x.ScannerID, "err", err)
			problem = message(err)
		}
		s.done(x, problem, "")
	}()
	return nil
}

func (s *Service) check(ctx context.Context, scannerID string, set escl.Settings) (uri string, err error) {
	sc, err := s.Scanners.Scanner(ctx, scannerID) // its address may have changed since the start
	if err != nil {
		return "", err
	}
	caps, err := s.Client.Capabilities(ctx, sc.URI)
	if err != nil {
		return "", err
	}
	return sc.URI, caps.Check(set)
}

func (s *Service) addPage(x *session, set escl.Settings, r io.Reader) error {
	s.mu.Lock()
	full := len(x.Pages) >= maxPages
	x.lastPage++
	n := x.lastPage
	s.mu.Unlock()
	if full {
		return errLimit
	}
	w, h, err := storePage(x.page(n), r)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	x.Pages = append(x.Pages, Page{ID: n, Width: w, Height: h, dpi: set.Resolution, BW: set.Color == "bw"})
	return nil
}

func (x *session) page(n int) string { return filepath.Join(x.dir, fmt.Sprintf("page-%d.jpg", n)) }

// storePage writes one JPEG to path, leaving nothing behind when it is too big or not a JPEG.
func storePage(path string, r io.Reader) (w, h int, err error) {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %v", errDisk, err)
	}
	defer os.Remove(tmp) // gone already when all went well
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(r, maxPageBytes+1))
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %v", errDisk, err)
	}
	if n > maxPageBytes {
		return 0, 0, fmt.Errorf("%w: over %d MB", errBadPage, maxPageBytes>>20)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, 0, fmt.Errorf("%w: %v", errDisk, err)
	}
	cfg, err := jpeg.DecodeConfig(bufio.NewReader(f))
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %v", errBadPage, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return 0, 0, fmt.Errorf("%w: %d×%d pixels", errBadPage, cfg.Width, cfg.Height)
	}
	if err := errors.Join(f.Close(), os.Rename(tmp, path)); err != nil {
		return 0, 0, fmt.Errorf("%w: %v", errDisk, err)
	}
	return cfg.Width, cfg.Height, nil
}

// message says in plain words why a scan stopped.
func message(err error) string {
	for _, m := range []struct {
		err  error
		text string
	}{
		{escl.ErrFeederEmpty, "The feeder is empty. Load the pages and try again."},
		{escl.ErrJam, "Paper jam. Clear it, then scan the remaining pages."},
		{escl.ErrCoverOpen, "The scanner's cover is open. Close it and try again."},
		{escl.ErrUnreachable, "Couldn't reach the scanner. Check it's on."},
		{escl.ErrBusy, "The scanner is busy. Try again in a moment."},
		{errLimit, fmt.Sprintf("A scan holds at most %d pages. Save this one, then start another.", maxPages)},
		{errBadPage, "The scanner sent a page that can't be used. Try again, or pick a lower resolution."},
		{errDisk, "Couldn't store the page. Check the server's free disk space."},
	} {
		if errors.Is(err, m.err) {
			return m.text
		}
	}
	return "The scanner stopped before finishing. Try again."
}

// PageFile is the path of one page's JPEG.
func (s *Service) PageFile(u auth.User, id string, page int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.find(u, id)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(x.Pages, func(p Page) bool { return p.ID == page }) {
		return "", ErrNotFound
	}
	return x.page(page), nil
}

func (s *Service) RemovePage(u auth.User, id string, page int) error {
	s.mu.Lock()
	x, err := s.find(u, id)
	if err == nil && x.State != "scanning" { // earlier pages can go while more arrive
		err = x.free()
	}
	if err != nil {
		s.mu.Unlock()
		return err
	}
	i := slices.IndexFunc(x.Pages, func(p Page) bool { return p.ID == page })
	if i < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	x.Pages = slices.Delete(x.Pages, i, i+1)
	x.touched = s.now()
	s.mu.Unlock()
	if err := os.Remove(x.page(page)); err != nil {
		slog.Warn("remove scanned page", "err", err) // it goes with the session's folder
	}
	return nil
}

// Finish builds the file in the background.
func (s *Service) Finish(u auth.User, id, format string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.find(u, id)
	if err != nil {
		return err
	}
	if format != "pdf" && format != "jpeg" && format != "png" {
		return ErrFormat
	}
	if err := x.free(); err != nil {
		return err
	}
	if len(x.Pages) == 0 {
		return ErrNoPages
	}
	var pages []pageFile
	for _, p := range x.Pages {
		pages = append(pages, pageFile{Path: x.page(p.ID), Width: p.Width, Height: p.Height, DPI: p.dpi, BW: p.BW})
	}
	x.State, x.Error = "saving", ""
	x.work.Add(1)
	go func() {
		name, err := s.save(x, format, pages)
		problem := ""
		if err != nil && x.ctx.Err() == nil {
			slog.Error("save scan", "err", err)
			problem = "Couldn't save the file. Check the server's free disk space, then try again."
		}
		s.done(x, problem, name)
	}()
	return nil
}

func (x *session) result() string { return filepath.Join(x.dir, "result") }

func (s *Service) save(x *session, format string, pages []pageFile) (name string, err error) {
	select {
	case converting <- struct{}{}:
		defer func() { <-converting }()
	case <-x.ctx.Done():
		return "", x.ctx.Err()
	}
	f, err := os.OpenFile(x.result(), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	now := s.now()
	base := baseName(x.ScannerName, now)
	b := bufio.NewWriterSize(f, 64<<10)
	ext, err := write(x.ctx, b, format, base, pages)
	if err != nil {
		return "", err
	}
	if err := errors.Join(b.Flush(), f.Close()); err != nil {
		return "", err
	}
	// The user may have been deleted meanwhile; the log keeps the name.
	if _, err := s.DB.ExecContext(x.ctx, `INSERT INTO scans(user_id,username,device_name,pages,format,created_at)
		VALUES((SELECT id FROM users WHERE id = ?),?,?,?,?,?)`, x.user.ID, x.user.Username, x.ScannerName, len(pages), format, now.Unix()); err != nil {
		slog.Error("scan log", "err", err)
	}
	return base + "." + ext, nil
}

// baseName is the saved file's name without its extension.
func baseName(device string, at time.Time) string {
	safe := strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '-'
		}
		return r
	}, device)
	return "scan-" + safe + "-" + at.Format("2006-01-02-1504")
}

// Result is the finished file's path and name.
func (s *Service) Result(u auth.User, id string) (path, name string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, err := s.find(u, id)
	if err != nil {
		return "", "", err
	}
	if x.State != "finished" {
		return "", "", ErrWorking
	}
	return x.result(), x.FileName, nil
}

// Downloaded starts the countdown to deleting the result.
func (s *Service) Downloaded(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if x := s.sessions[id]; x != nil && x.downloaded.IsZero() {
		x.downloaded = s.now()
	}
}

// Cancel stops the scanner and deletes everything.
func (s *Service) Cancel(u auth.User, id string) error {
	s.mu.Lock()
	x, err := s.find(u, id)
	if err == nil {
		delete(s.sessions, id)
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	discard(x)
	return nil
}

// discard ends sessions already taken out of the map and deletes their files.
func discard(xs ...*session) {
	for _, x := range xs {
		x.cancel()
	}
	for _, x := range xs {
		x.work.Wait()
		if err := os.RemoveAll(x.dir); err != nil {
			slog.Warn("delete scan", "err", err) // the next sweep tries again
		}
	}
}

// take removes the sessions that match from the map.
func (s *Service) take(match func(*session) bool) (out []*session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, x := range s.sessions {
		if match(x) {
			delete(s.sessions, id)
			out = append(out, x)
		}
	}
	return out
}

// sweep ends expired sessions and deletes folders that belong to none.
func (s *Service) sweep() {
	now := s.now()
	discard(s.take(func(x *session) bool {
		if x.State == "scanning" || x.State == "saving" {
			return false
		}
		return now.Sub(x.touched) >= idleLimit || !x.downloaded.IsZero() && now.Sub(x.downloaded) >= resultGrace
	})...)
	dirs, err := os.ReadDir(s.Dir) // before looking at the map: a folder is only made for a session in it
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Error("sweep scans", "err", err)
		}
		return
	}
	for _, d := range dirs {
		s.mu.Lock()
		_, used := s.sessions[d.Name()]
		s.mu.Unlock()
		if !used {
			if err := os.RemoveAll(filepath.Join(s.Dir, d.Name())); err != nil {
				slog.Warn("delete leftover scan", "err", err)
			}
		}
	}
}

func (s *Service) close() {
	discard(s.take(func(*session) bool { return true })...)
	s.sweep()
}

// Run empties Dir, sweeps every 30 seconds, and cleans up when ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		s.sweep()
		select {
		case <-ctx.Done():
			s.close()
			return
		case <-t.C:
		}
	}
}

// Log returns the latest scans, of one user or of all.
func (s *Service) Log(ctx context.Context, userID int64, all bool) ([]Entry, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,username,device_name,pages,format,created_at FROM scans
		WHERE ? OR user_id = ? ORDER BY id DESC LIMIT ?`, all, userID, logLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Entry{}
	for rows.Next() {
		var e Entry
		var at int64
		if err := rows.Scan(&e.ID, &e.Username, &e.ScannerName, &e.Pages, &e.Format, &at); err != nil {
			return nil, err
		}
		e.CreatedAt = time.Unix(at, 0)
		out = append(out, e)
	}
	return out, rows.Err()
}
