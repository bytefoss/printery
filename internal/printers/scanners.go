package printers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"

	"github.com/bytefoss/printery/internal/discovery"
	"github.com/bytefoss/printery/internal/escl"
)

// Scanner is the scanning half of a device. On a multifunction device its ID is the printer's.
type Scanner struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Host string `json:"host"`
	URI  string `json:"uri"`
}

// ScannerClient is implemented by *escl.Client.
type ScannerClient interface {
	Capabilities(ctx context.Context, uri string) (escl.Capabilities, error)
	Probe(ctx context.Context, host string) (string, escl.Capabilities, error)
}

const selectScanners = `SELECT d.id, d.name, d.host, s.uri FROM scanners s JOIN devices d ON d.id = s.device_id`

func (s *Service) Scanners(ctx context.Context) ([]Scanner, error) {
	rows, err := s.DB.QueryContext(ctx, selectScanners+` ORDER BY d.name COLLATE NOCASE, d.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Scanner{}
	for rows.Next() {
		var x Scanner
		if err := rows.Scan(&x.ID, &x.Name, &x.Host, &x.URI); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Service) Scanner(ctx context.Context, id string) (x Scanner, err error) {
	err = s.DB.QueryRowContext(ctx, selectScanners+` WHERE d.id = ?`, id).Scan(&x.ID, &x.Name, &x.Host, &x.URI)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return x, err
}

// device is any added device, with or without a printer.
type device struct {
	id, scanURI string
	printer     bool
}

// devices lists every device; found[i] is device i in the form discovery.PrinterOf matches on.
func (s *Service) devices(ctx context.Context) (ds []device, found []discovery.Found, err error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT d.id, COALESCE(d.uuid,''), d.host, COALESCE(s.uri,''), p.device_id IS NOT NULL
		FROM devices d LEFT JOIN scanners s ON s.device_id = d.id LEFT JOIN printers p ON p.device_id = d.id ORDER BY d.id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d device
		var f discovery.Found
		if err := rows.Scan(&d.id, &f.UUID, &f.Host, &d.scanURI, &d.printer); err != nil {
			return nil, nil, err
		}
		ds, found = append(ds, d), append(found, f)
	}
	return ds, found, rows.Err()
}

func (s *Service) saveScanner(ctx context.Context, id, uri string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO scanners(device_id,uri) VALUES(?,?)
		ON CONFLICT(device_id) DO UPDATE SET uri = excluded.uri`, id, uri)
	return err
}

// AddScanner adds a scanner, or gives an added printer on the same device its scanning half.
func (s *Service) AddScanner(ctx context.Context, name, uri string) (Scanner, error) {
	name, err := cleanName(name)
	if err != nil {
		return Scanner{}, err
	}
	uri = strings.TrimRight(strings.TrimSpace(uri), "/")
	if err := escl.ValidateURI(uri); err != nil {
		return Scanner{}, err
	}
	caps, err := s.Scan.Capabilities(ctx, uri)
	if err != nil {
		return Scanner{}, err
	}
	ds, found, err := s.devices(ctx)
	if err != nil {
		return Scanner{}, err
	}
	uuid := discovery.NormUUID(caps.UUID)
	if i := discovery.PrinterOf(discovery.Found{UUID: uuid, Host: hostOf(uri)}, found); i >= 0 {
		if ds[i].scanURI != "" {
			return Scanner{}, ErrDuplicate
		}
		if err := s.saveScanner(ctx, ds[i].id, uri); err != nil {
			return Scanner{}, err
		}
		return s.Scanner(ctx, ds[i].id)
	}
	id, err := newID()
	if err != nil {
		return Scanner{}, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Scanner{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO devices(id,name,uuid,host,created_at) VALUES(?,?,NULLIF(?,''),?,?)`,
		id, name, uuid, hostOf(uri), s.now().Unix()); err != nil {
		return Scanner{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO scanners(device_id,uri) VALUES(?,?)`, id, uri); err != nil {
		return Scanner{}, err
	}
	if err := tx.Commit(); err != nil {
		return Scanner{}, err
	}
	return s.Scanner(ctx, id)
}

// LinkScanner gives device id its scanner. With no uri it asks the device's host, unless several
// devices live there and the scanner could be any of theirs.
func (s *Service) LinkScanner(ctx context.Context, id, uri string) error {
	if s.Scan == nil {
		return nil
	}
	if uri == "" {
		p, err := s.Get(ctx, id)
		if err != nil {
			return err
		}
		var n int
		if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices WHERE host = ?`, p.Host).Scan(&n); err != nil || n > 1 {
			return err
		}
		if uri, _, err = s.Scan.Probe(ctx, p.Host); err != nil {
			return err
		}
	} else if err := escl.ValidateURI(uri); err != nil {
		return err
	}
	return s.saveScanner(ctx, id, uri)
}

// heardScanner matches a scan-only announcement to an added device, and keeps its address current.
func (s *Service) heardScanner(ctx context.Context, f discovery.Found) (id string, err error) {
	ds, found, err := s.devices(ctx)
	if err != nil {
		return "", err
	}
	i := discovery.PrinterOf(f, found)
	if i < 0 {
		return "", nil
	}
	s.heardScanURI(ctx, ds[i], f)
	return ds[i].id, nil
}

func (s *Service) heardScanURI(ctx context.Context, d device, f discovery.Found) {
	if f.ScanURI == "" || d.scanURI == f.ScanURI {
		return
	}
	err := s.saveScanner(ctx, d.id, f.ScanURI)
	if err == nil && !d.printer { // a printer's own address decides its host
		_, err = s.DB.ExecContext(ctx, `UPDATE devices SET host = ? WHERE id = ?`, f.Host, d.id)
	}
	if err != nil {
		slog.Error("save scanner address", "id", d.id, "err", err)
	}
}
