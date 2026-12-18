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

// Modes an installation can be aggregated with.
const (
	// ModePull is the original one: the hub fetches the summary over HTTP, so
	// the installation has to be reachable.
	ModePull = "pull"
	// ModePush is for installations that cannot accept inbound connections:
	// they post their summary to the hub instead.
	ModePush = "push"
)

// HubSite is one installation registered in a hub. Token holds the sealed API
// token of that installation, never the plain text. PushHash holds the stored
// form of the push credential: the plain token is shown once, at issue time,
// and never again.
type HubSite struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	Token      string `json:"-"`
	Color      string `json:"color"`
	SortOrder  int    `json:"sort_order"`
	Enabled    bool   `json:"enabled"`
	CreatedAt  int64  `json:"created_at"`
	Mode       string `json:"mode"`
	PushPrefix string `json:"-"`
	PushHash   string `json:"-"`
}

// NewHubSiteID mints the identifier of an installation, so a caller that needs
// it before the insert (a push site derives its placeholder URL from it) does
// not have to invent its own.
func NewHubSiteID() string { return cryptoRandomID() }

// InsertHubSite registers an installation.
func (d *DB) InsertHubSite(s HubSite) (*HubSite, error) {
	if s.ID == "" {
		s.ID = cryptoRandomID()
	}
	if s.CreatedAt == 0 {
		s.CreatedAt = time.Now().UnixMilli()
	}
	if s.Mode == "" {
		s.Mode = ModePull
	}
	_, err := d.db.Exec(
		`INSERT INTO hub_sites (id, name, url, token, color, sort_order, enabled, created_at, mode, push_prefix, push_hash)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.Name, s.URL, s.Token, s.Color, s.SortOrder, enabledInt(s.Enabled), s.CreatedAt,
		s.Mode, s.PushPrefix, s.PushHash,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrHubSiteExists
		}
		return nil, fmt.Errorf("insert hub site: %w", err)
	}
	return &s, nil
}

// hubSiteColumns is the single source of the read shape, so every scan stays
// aligned with scanHubSite.
const hubSiteColumns = `id, name, url, token, color, sort_order, enabled, created_at, mode, push_prefix, push_hash`

// ListHubSites returns every registered installation in display order.
func (d *DB) ListHubSites() ([]HubSite, error) {
	rows, err := d.db.Query(
		`SELECT ` + hubSiteColumns + `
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
		`SELECT `+hubSiteColumns+` FROM hub_sites WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return s, err
}

// GetHubSiteByPushPrefix finds the installation a push credential belongs to.
// The prefix is the visible half of the token: it identifies the row, and the
// secret half still has to match the stored hash.
func (d *DB) GetHubSiteByPushPrefix(prefix string) (*HubSite, error) {
	if prefix == "" {
		return nil, nil
	}
	s, err := scanHubSite(d.db.QueryRow(
		`SELECT `+hubSiteColumns+` FROM hub_sites WHERE push_prefix = ?`, prefix))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return s, err
}

// SetHubSitePushCredential stores a freshly issued push credential. Rotating it
// overwrites the previous hash, which is what revokes the old token.
func (d *DB) SetHubSitePushCredential(id, prefix, hash string) error {
	if id == "" {
		return errors.New("set hub push credential: falta el id")
	}
	_, err := d.db.Exec(
		`UPDATE hub_sites SET push_prefix = ?, push_hash = ? WHERE id = ?`, prefix, hash, id)
	return err
}

// UpdateHubSite writes the mutable fields.
func (d *DB) UpdateHubSite(s HubSite) error {
	if s.ID == "" {
		return errors.New("update hub site: falta el id")
	}
	if s.Mode == "" {
		s.Mode = ModePull
	}
	_, err := d.db.Exec(
		`UPDATE hub_sites SET name = ?, url = ?, token = ?, color = ?, sort_order = ?, enabled = ?, mode = ? WHERE id = ?`,
		s.Name, s.URL, s.Token, s.Color, s.SortOrder, enabledInt(s.Enabled), s.Mode, s.ID,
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
	if err := row.Scan(
		&s.ID, &s.Name, &s.URL, &s.Token, &s.Color, &s.SortOrder, &enabled, &s.CreatedAt,
		&s.Mode, &s.PushPrefix, &s.PushHash,
	); err != nil {
		return nil, err
	}
	s.Enabled = enabled != 0
	if s.Mode == "" {
		s.Mode = ModePull
	}
	return &s, nil
}

func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE")
}
