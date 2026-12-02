package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

func enabledInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// ErrHubSiteExists means the same URL is already registered.
var ErrHubSiteExists = errors.New("ya hay una instalación registrada con esa URL")

// HubSite is one installation registered in a hub. Token holds the sealed API
// token of that installation, never the plain text.
type HubSite struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Token     string `json:"-"`
	Color     string `json:"color"`
	SortOrder int    `json:"sort_order"`
	Enabled   bool   `json:"enabled"`
	CreatedAt int64  `json:"created_at"`
}

// InsertHubSite registers an installation.
func (d *DB) InsertHubSite(s HubSite) (*HubSite, error) {
	if s.ID == "" {
		s.ID = cryptoRandomID()
	}
	if s.CreatedAt == 0 {
		s.CreatedAt = time.Now().UnixMilli()
	}
	_, err := d.db.Exec(
		`INSERT INTO hub_sites (id, name, url, token, color, sort_order, enabled, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.Name, s.URL, s.Token, s.Color, s.SortOrder, enabledInt(s.Enabled), s.CreatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrHubSiteExists
		}
		return nil, fmt.Errorf("insert hub site: %w", err)
	}
	return &s, nil
}

// ListHubSites returns every registered installation in display order.
func (d *DB) ListHubSites() ([]HubSite, error) {
	rows, err := d.db.Query(
		`SELECT id, name, url, token, color, sort_order, enabled, created_at
		 FROM hub_sites ORDER BY sort_order, created_at, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HubSite
	for rows.Next() {
		s, err := scanHubSite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

// GetHubSite returns one installation or nil.
func (d *DB) GetHubSite(id string) (*HubSite, error) {
	s, err := scanHubSite(d.db.QueryRow(
		`SELECT id, name, url, token, color, sort_order, enabled, created_at FROM hub_sites WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return s, err
}

// UpdateHubSite writes the mutable fields.
func (d *DB) UpdateHubSite(s HubSite) error {
	if s.ID == "" {
		return errors.New("update hub site: falta el id")
	}
	_, err := d.db.Exec(
		`UPDATE hub_sites SET name = ?, url = ?, token = ?, color = ?, sort_order = ?, enabled = ? WHERE id = ?`,
		s.Name, s.URL, s.Token, s.Color, s.SortOrder, enabledInt(s.Enabled), s.ID,
	)
	if err != nil && isUniqueViolation(err) {
		return ErrHubSiteExists
	}
	return err
}

// DeleteHubSite removes an installation from the registry. It does not touch
// the installation itself: they are independent deployments.
func (d *DB) DeleteHubSite(id string) error {
	_, err := d.db.Exec(`DELETE FROM hub_sites WHERE id = ?`, id)
	return err
}

// CountHubSites reports how many installations are registered.
func (d *DB) CountHubSites() (int, error) {
	var n int
	err := d.db.QueryRow(`SELECT COUNT(*) FROM hub_sites`).Scan(&n)
	return n, err
}

type hubSiteScanner interface{ Scan(dest ...any) error }

func scanHubSite(row hubSiteScanner) (*HubSite, error) {
	var (
		s       HubSite
		enabled int
	)
	if err := row.Scan(&s.ID, &s.Name, &s.URL, &s.Token, &s.Color, &s.SortOrder, &enabled, &s.CreatedAt); err != nil {
		return nil, err
	}
	s.Enabled = enabled != 0
	return &s, nil
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE")
}
