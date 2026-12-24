package printers

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bytefoss/printery/internal/cups"
	"github.com/bytefoss/printery/internal/discovery"
	"github.com/bytefoss/printery/internal/ipp"
)

type Service struct {
	DB          *sql.DB
	Cups        *cups.Client
	Query       func(context.Context, string) (ipp.Capabilities, error)
	QueryStatus func(context.Context, string) (ipp.Status, error)
	Browser     discovery.Browser
	Now         func() time.Time
	Sharing     Sharing       // AirPrint; nil = nothing to keep in step
	Scan        ScannerClient // nil = no scanning

	CupsPPDDir  string // where cupsd writes generated PPDs (/etc/cups/ppd)
	PPDCacheDir string // DATA_DIR/ppd: copies kept so offline printers can be rebuilt
}

// Sharing is implemented by *airprint.Manager.
type Sharing interface {
	Sync(ctx context.Context) error // re-read which printers are shared and apply it
	Problem() string                // "" when sharing works or is off
}

type DiscoveredPrinter struct {
	Name    string `json:"name"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	UUID    string `json:"uuid"`
	URI     string `json:"uri"`      // empty for a device that only scans
	ScanURI string `json:"scan_uri"` // empty for a device that only prints
	Secure  bool   `json:"secure"`
	AddedAs string `json:"added_as"`
}

func cleanName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if c := utf8.RuneCountInString(n); c < 1 || c > 64 {
		return "", ErrBadName
	}
	return n, nil
}

func newID() (string, error) {
	const alpha = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 8)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alpha))))
		if err != nil {
			return "", err
		}
		b[i] = alpha[n.Int64()]
	}
	return "p_" + string(b), nil
}

func hostOf(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Add reads the printer's capabilities, then creates its CUPS queue and rows.
func (s *Service) Add(ctx context.Context, name, uri string) (Printer, error) {
	return s.AddWithPPD(ctx, name, uri, nil)
}

// AddWithPPD adds a printer; a non-nil ppd is the vendor driver for printers that can't print driverless.
// With ErrDuplicate comes the printer that is already there, if it is one of ours.
func (s *Service) AddWithPPD(ctx context.Context, name, uri string, ppd io.Reader) (Printer, error) {
	var driver []byte
	if ppd != nil {
		b, err := readPPD(ppd)
		if err != nil {
			return Printer{}, err
		}
		driver = b
	}
	name, err := cleanName(name)
	if err != nil {
		return Printer{}, err
	}
	uri = strings.TrimSpace(uri)
	key, _, err := parseURI(uri)
	if err != nil {
		return Printer{}, err
	}
	caps, err := s.Query(ctx, uri)
	if err != nil {
		return Printer{}, err
	}
	uuid := discovery.NormUUID(caps.UUID)
	existing, err := s.List(ctx)
	if err != nil {
		return Printer{}, err
	}
	if ownShare(uri, existing) {
		return Printer{}, ErrDuplicate
	}
	for _, p := range existing {
		if pk, _, _ := parseURI(p.URI); (uuid != "" && p.UUID == uuid) || pk == key {
			return p, ErrDuplicate
		}
	}
	// The device may be here already as a scanner; then the printer joins it.
	ds, known, err := s.devices(ctx)
	if err != nil {
		return Printer{}, err
	}
	id := ""
	if i := discovery.PrinterOf(discovery.Found{UUID: uuid, Host: hostOf(uri)}, known); i >= 0 && !ds[i].printer {
		id = ds[i].id
	} else if id, err = newID(); err != nil {
		return Printer{}, err
	}
	vendor := ""
	if driver != nil {
		vendor = s.vendorPPD(id)
		if err := os.MkdirAll(s.PPDCacheDir, 0o755); err != nil {
			return Printer{}, err
		}
		if err := os.WriteFile(vendor, driver, 0o644); err != nil {
			return Printer{}, err
		}
		if err := s.Cups.AddQueue(ctx, id, uri, vendor); err != nil {
			os.Remove(vendor)
			return Printer{}, fmt.Errorf("%w: %v", ErrPPDRejected, err)
		}
	} else {
		if err := s.Cups.AddQueue(ctx, id, uri, ""); err != nil {
			slog.Warn("driverless queue failed", "uri", uri, "err", err)
			return Printer{}, ErrNeedsDriver
		}
		s.cachePPD(id)
	}
	err = s.insert(ctx, id, name, uri, uuid, caps)
	if err == nil && vendor != "" {
		_, err = s.DB.ExecContext(ctx, `UPDATE printers SET ppd_path = ? WHERE device_id = ?`, vendor, id)
	}
	if err != nil {
		if rerr := s.Cups.RemoveQueue(ctx, id); rerr != nil {
			slog.Error("remove queue after failed insert", "id", id, "err", rerr)
		}
		os.Remove(s.ppdCache(id))
		if vendor != "" {
			os.Remove(vendor)
		}
		return Printer{}, err
	}
	return s.Get(ctx, id)
}

func (s *Service) insert(ctx context.Context, id, name, uri, uuid string, caps ipp.Capabilities) error {
	cj, err := json.Marshal(caps)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := s.now().Unix()
	var u any
	if uuid != "" {
		u = uuid
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO devices(id,name,uuid,host,created_at) VALUES(?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, uuid = COALESCE(excluded.uuid, uuid), host = excluded.host`,
		id, name, u, hostOf(uri), now); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO printers(device_id,uri,capabilities_json,capabilities_at) VALUES(?,?,?,?)`,
		id, uri, string(cj), now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) Rename(ctx context.Context, id, name string) error {
	name, err := cleanName(name)
	if err != nil {
		return err
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE devices SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.syncSharing(ctx)
	return nil
}

// SetAirPrint shares a printer on the network, or stops. A share that can't start is not kept.
func (s *Service) SetAirPrint(ctx context.Context, id string, on bool) error {
	set := func(ctx context.Context, on bool) error {
		res, err := s.DB.ExecContext(ctx, `UPDATE printers SET airprint_shared = ? WHERE device_id = ?`, on, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	}
	if err := set(ctx, on); err != nil || s.Sharing == nil {
		return err
	}
	err := s.Sharing.Sync(ctx)
	if err != nil && on {
		ctx = context.WithoutCancel(ctx)
		if rerr := set(ctx, false); rerr != nil {
			slog.Error("undo sharing", "id", id, "err", rerr)
		}
		s.syncSharing(ctx)
	}
	return err
}

// syncSharing brings AirPrint in step with a change that has already been made, so it only logs.
func (s *Service) syncSharing(ctx context.Context) {
	if s.Sharing == nil {
		return
	}
	if err := s.Sharing.Sync(context.WithoutCancel(ctx)); err != nil {
		slog.Error("sync shared printers", "err", err)
	}
}

// ownShare reports whether uri is one of ps as re-shared by this app. Printing there would send
// each job back to us, forever.
func ownShare(uri string, ps []Printer) bool {
	u, err := url.Parse(uri)
	return err == nil && slices.ContainsFunc(ps, func(p Printer) bool { return u.Path == "/printers/"+p.ID })
}

// Remove deletes the queue, if the device prints, then the device row. Job history stays (device_id is set NULL);
// jobs still active are cancelled, since CUPS dropped them with the queue and the poller skips them.
func (s *Service) Remove(ctx context.Context, id string) error {
	if _, err := s.Get(ctx, id); errors.Is(err, ErrNotFound) {
		if _, err := s.Scanner(ctx, id); err != nil {
			return err
		}
		_, err := s.DB.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id)
		return err
	} else if err != nil {
		return err
	}
	if err := s.Cups.RemoveQueue(ctx, id); err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE jobs SET state='cancelled', state_reason='printer was removed', updated_at=?
		WHERE device_id=? AND state IN ('queued','printing')`, time.Now().Unix(), id); err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id); err != nil {
		return err
	}
	if s.PPDCacheDir != "" {
		os.Remove(s.ppdCache(id))
		os.Remove(s.vendorPPD(id))
	}
	s.syncSharing(ctx)
	return nil
}

// Status asks the printer for its live state; the caller decides how to show an unreachable one.
func (s *Service) Status(ctx context.Context, id string) (ipp.Status, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return ipp.Status{}, err
	}
	return s.QueryStatus(ctx, p.URI)
}

// SetDefaults stores already-validated default options as JSON; nil clears them.
func (s *Service) SetDefaults(ctx context.Context, id string, raw []byte) error {
	var v any
	if raw != nil {
		v = string(raw)
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE printers SET defaults_json = ? WHERE device_id = ?`, v, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) RefreshCapabilities(ctx context.Context, id string) (ipp.Capabilities, error) {
	p, err := s.Get(ctx, id)
	if err != nil {
		return ipp.Capabilities{}, err
	}
	caps, err := s.Query(ctx, p.URI)
	if err != nil {
		return ipp.Capabilities{}, err
	}
	cj, err := json.Marshal(caps)
	if err != nil {
		return ipp.Capabilities{}, err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE printers SET capabilities_json = ?, capabilities_at = ? WHERE device_id = ?`,
		string(cj), s.now().Unix(), id)
	return caps, err
}

// Reconcile rebuilds every CUPS queue from the DB; one failing (e.g. offline) printer does not stop the rest.
func (s *Service) Reconcile(ctx context.Context) error {
	ps, err := s.List(ctx)
	if err != nil {
		return err
	}
	for _, p := range ps {
		ppd := p.PPDPath // vendor PPD, else cached everywhere PPD, else -m everywhere
		if ppd == "" && s.PPDCacheDir != "" {
			if _, err := os.Stat(s.ppdCache(p.ID)); err == nil {
				ppd = s.ppdCache(p.ID)
			}
		}
		if err := s.Cups.AddQueue(ctx, p.ID, p.URI, ppd); err != nil {
			slog.Error("reconcile queue", "id", p.ID, "err", err)
		}
	}
	return nil
}

// Discover lists mDNS printers and scanners, marks the ones already added, and moves an added
// printer to its new URI when its address changed. An added device whose scanner is heard gains it.
func (s *Service) Discover(ctx context.Context) ([]DiscoveredPrinter, error) {
	found, err := s.Browser.Browse(ctx, 0)
	if err != nil {
		return nil, err
	}
	ps, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	found = slices.DeleteFunc(slices.Clone(found), func(f discovery.Found) bool { return ownShare(f.URI, ps) })
	out := []DiscoveredPrinter{}
	for _, f := range discovery.Merge(found) {
		d := DiscoveredPrinter{Name: f.Name, Host: f.Host, Port: f.Port, UUID: f.UUID, URI: f.URI, ScanURI: f.ScanURI, Secure: f.Secure}
		if f.URI == "" {
			if d.AddedAs, err = s.heardScanner(ctx, f); err != nil {
				return nil, err
			}
			out = append(out, d)
			continue
		}
		fu := discovery.NormUUID(f.UUID)
		fkey, fhost, ferr := parseURI(f.URI)
		var match *Printer
		for i := range ps {
			if fu != "" && ps[i].UUID == fu {
				match = &ps[i]
				break
			}
		}
		for i := 0; match == nil && ferr == nil && i < len(ps); i++ {
			if pk, _, _ := parseURI(ps[i].URI); pk == fkey {
				match = &ps[i]
			}
		}
		if match != nil {
			d.AddedAs = match.ID
			// Only a changed host:port counts; ipp vs ipps alone is not an address change.
			if _, mhost, _ := parseURI(match.URI); ferr == nil && mhost != fhost {
				s.follow(ctx, match, f.URI)
			}
			sc, err := s.Scanner(ctx, match.ID)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return nil, err
			}
			s.heardScanURI(ctx, device{id: match.ID, scanURI: sc.URI, printer: true}, f)
		}
		out = append(out, d)
	}
	return out, nil
}

// follow re-points a printer at uri; the DB changes only if CUPS accepted it.
func (s *Service) follow(ctx context.Context, p *Printer, uri string) {
	if err := s.Cups.AddQueue(ctx, p.ID, uri, p.PPDPath); err != nil {
		slog.Error("follow printer address", "id", p.ID, "uri", uri, "err", err)
		return
	}
	if p.PPDPath == "" {
		s.cachePPD(p.ID)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		if _, err = tx.ExecContext(ctx, `UPDATE printers SET uri = ? WHERE device_id = ?`, uri, p.ID); err == nil {
			if _, err = tx.ExecContext(ctx, `UPDATE devices SET host = ? WHERE id = ?`, hostOf(uri), p.ID); err == nil {
				err = tx.Commit()
			}
		}
	}
	if err != nil {
		slog.Error("follow printer address: db update", "id", p.ID, "err", err)
		// Put the queue back so CUPS and the DB agree.
		if rerr := s.Cups.AddQueue(ctx, p.ID, p.URI, p.PPDPath); rerr != nil {
			slog.Error("follow printer address: restore queue", "id", p.ID, "err", rerr)
		}
		return
	}
	p.URI = uri
}

var ErrBadURI = errors.New("printer address must be an ipp:// or ipps:// URI")

// parseURI checks a printer URI and returns a scheme-independent key (host:port/path)
// so ipp://h/x, ipps://H:631/x and discovery's URIs compare equal.
func parseURI(uri string) (key, hostport string, err error) {
	u, perr := url.Parse(strings.TrimSpace(uri))
	if perr != nil || (u.Scheme != "ipp" && u.Scheme != "ipps") || u.Hostname() == "" {
		return "", "", ErrBadURI
	}
	port := u.Port()
	if port == "" {
		port = "631"
	}
	hostport = net.JoinHostPort(strings.ToLower(u.Hostname()), port)
	return hostport + "/" + strings.TrimPrefix(u.Path, "/"), hostport, nil
}

// ValidateURI is the client-input check shared with the probe handler.
func ValidateURI(uri string) error { _, _, err := parseURI(uri); return err }

const maxPPD = 4 << 20

func (s *Service) vendorPPD(id string) string { return filepath.Join(s.PPDCacheDir, id+".ppd") }

// SetPPD replaces the printer's driver with an uploaded vendor PPD. If CUPS refuses it,
// the queue, the stored path and any earlier vendor PPD stay as they were.
func (s *Service) SetPPD(ctx context.Context, id string, r io.Reader) error {
	p, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	b, err := readPPD(r)
	if err != nil {
		return err
	}
	final := s.vendorPPD(p.ID) // built from the validated id only, never the upload's name
	tmp := final + ".new"
	if err := os.MkdirAll(s.PPDCacheDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	// lpadmin -P copies the PPD into cupsd's own directory, so the temporary path is fine here.
	if err := s.Cups.AddQueue(ctx, p.ID, p.URI, tmp); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("%w: %v", ErrPPDRejected, err)
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		return err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE printers SET ppd_path = ? WHERE device_id = ?`, final, p.ID)
	return err
}

func readPPD(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxPPD+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxPPD || !bytes.HasPrefix(b, []byte("*PPD-Adobe:")) {
		return nil, ErrBadPPD
	}
	return b, nil
}

// ClearPPD goes back to the driverless queue: the cached everywhere PPD when there is one, else -m everywhere.
func (s *Service) ClearPPD(ctx context.Context, id string) error {
	p, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	ppd := ""
	if s.PPDCacheDir != "" {
		if _, err := os.Stat(s.ppdCache(p.ID)); err == nil {
			ppd = s.ppdCache(p.ID)
		}
	}
	if err := s.Cups.AddQueue(ctx, p.ID, p.URI, ppd); err != nil {
		return fmt.Errorf("%w: %v", ErrPPDRejected, err)
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE printers SET ppd_path = NULL WHERE device_id = ?`, p.ID); err != nil {
		return err
	}
	os.Remove(s.vendorPPD(p.ID))
	return nil
}

func (s *Service) ppdCache(id string) string {
	return filepath.Join(s.PPDCacheDir, id+".everywhere.ppd")
}

// cachePPD keeps cupsd's generated PPD so the queue can be rebuilt while the printer is offline.
func (s *Service) cachePPD(id string) {
	if s.PPDCacheDir == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(s.CupsPPDDir, id+".ppd"))
	if err == nil {
		if err = os.MkdirAll(s.PPDCacheDir, 0o755); err == nil {
			err = os.WriteFile(s.ppdCache(id), b, 0o644)
		}
	}
	if err != nil {
		slog.Warn("cache everywhere ppd", "id", id, "err", err)
	}
}
