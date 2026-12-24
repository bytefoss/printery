// Package printers manages the devices/printers rows and their CUPS queues.
package printers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/bytefoss/printery/internal/ipp"
)

var (
	ErrNotFound  = errors.New("printer not found")
	ErrDuplicate = errors.New("printer already added")
	ErrBadName   = errors.New("name must be 1–64 characters")
	ErrBadPPD    = errors.New("that file isn't a PPD printer driver")
	// ErrPPDRejected wraps lpadmin's own message, so the admin sees why CUPS refused.
	ErrPPDRejected = errors.New("CUPS rejected this driver")
	// ErrSharePort is matched by errors that name the port and what to do about it.
	ErrSharePort   = errors.New("sharing port is in use")
	ErrNeedsDriver = errors.New("this printer can't print driverless; add it with its vendor PPD driver")
)

type Printer struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	URI            string            `json:"uri"`
	Host           string            `json:"host"`
	UUID           string            `json:"uuid"`
	Capabilities   *ipp.Capabilities `json:"capabilities"`
	CapabilitiesAt time.Time         `json:"capabilities_at"`
	PPDPath        string            `json:"-"`
	Driver         string            `json:"driver"`   // "ppd" (vendor driver) or "everywhere" (driverless)
	Defaults       json.RawMessage   `json:"defaults"` // admin-set print options; null when unset
	AirPrint       bool              `json:"airprint"` // offered to iPhones, iPads and Macs on the network
	// AirPrintProblem says why a shared printer can't be used from the network right now.
	AirPrintProblem string `json:"airprint_problem,omitempty"`
}

const selectPrinters = `SELECT d.id, d.name, p.uri, d.host, COALESCE(d.uuid,''), p.capabilities_json, p.capabilities_at, COALESCE(p.ppd_path,''), p.defaults_json, p.airprint_shared
	FROM printers p JOIN devices d ON d.id = p.device_id`

type scanner interface{ Scan(...any) error }

func (s *Service) scan(r scanner) (Printer, error) {
	var p Printer
	var caps sql.NullString
	var at sql.NullInt64
	var defaults sql.NullString
	if err := r.Scan(&p.ID, &p.Name, &p.URI, &p.Host, &p.UUID, &caps, &at, &p.PPDPath, &defaults, &p.AirPrint); err != nil {
		return Printer{}, err
	}
	if p.AirPrint && s.Sharing != nil {
		p.AirPrintProblem = s.Sharing.Problem()
	}
	p.Driver = "everywhere"
	if p.PPDPath != "" {
		p.Driver = "ppd"
	}
	if defaults.Valid && defaults.String != "" {
		p.Defaults = json.RawMessage(defaults.String)
	}
	if caps.Valid && caps.String != "" {
		var c ipp.Capabilities
		if err := json.Unmarshal([]byte(caps.String), &c); err == nil {
			p.Capabilities = &c
		}
	}
	if at.Valid {
		p.CapabilitiesAt = time.Unix(at.Int64, 0).UTC()
	}
	return p, nil
}

func (s *Service) List(ctx context.Context) ([]Printer, error) {
	rows, err := s.DB.QueryContext(ctx, selectPrinters+` ORDER BY d.name COLLATE NOCASE, d.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Printer{}
	for rows.Next() {
		p, err := s.scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Service) Get(ctx context.Context, id string) (Printer, error) {
	p, err := s.scan(s.DB.QueryRowContext(ctx, selectPrinters+` WHERE d.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Printer{}, ErrNotFound
	}
	return p, err
}
