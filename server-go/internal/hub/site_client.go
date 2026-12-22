package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"helios-server/internal/install"
	"helios-server/internal/solar"
)

// maxSiteBytes caps what one installation can make the hub read on a detail
// read. A day series is the biggest of them and stays well under this.
const maxSiteBytes = 4 << 20

// siteReadTimeout is the per-request budget. A detail page can afford more than
// the board (which must never stall behind a dead site), but not a hung page.
const siteReadTimeout = 8 * time.Second

// SiteClient reads one installation through its public API with the stored
// token. It only ever issues GETs: the hub is a window, never a remote control.
type SiteClient struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// NewSiteClient builds a reader for one installation.
func NewSiteClient(baseURL, token string) *SiteClient {
	return &SiteClient{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP:    &http.Client{Timeout: siteReadTimeout},
	}
}

// getJSON performs the authenticated read and decodes the body into out.
func (c *SiteClient) getJSON(ctx context.Context, path string, out any) error {
	if c == nil || c.BaseURL == "" {
		return fmt.Errorf("instalación sin dirección")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: siteReadTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &SiteHTTPError{Status: resp.StatusCode, Path: path}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSiteBytes))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("respuesta ilegible de %s: %w", path, err)
	}
	return nil
}

// SiteHTTPError carries the remote status so the page can tell an expired token
// (401) apart from a site that simply has no Home Assistant (503).
type SiteHTTPError struct {
	Status int
	Path   string
}

func (e *SiteHTTPError) Error() string {
	return fmt.Sprintf("respuesta HTTP %d en %s", e.Status, e.Path)
}

// Unauthorized reports a revoked, expired or wrong token.
func (e *SiteHTTPError) Unauthorized() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden
}

// RemoteLive is the live block of one installation plus its link state.
type RemoteLive struct {
	Live      solar.LiveData
	Connected bool
}

// Live reads the instantaneous figures. The endpoint merges the LiveData fields
// at the root and adds "connected", so the body is decoded twice.
func (c *SiteClient) Live(ctx context.Context) (*RemoteLive, error) {
	var raw json.RawMessage
	if err := c.getJSON(ctx, "/api/solar/live", &raw); err != nil {
		return nil, err
	}
	out := &RemoteLive{}
	if err := json.Unmarshal(raw, &out.Live); err != nil {
		return nil, fmt.Errorf("live ilegible: %w", err)
	}
	var flag struct {
		Connected bool `json:"connected"`
	}
	if err := json.Unmarshal(raw, &flag); err == nil {
		out.Connected = flag.Connected
	}
	return out, nil
}

// Day reads the 5-minute series of one day.
func (c *SiteClient) Day(ctx context.Context, date string) (solar.DaySeries, error) {
	var body struct {
		Date      string           `json:"date"`
		Points    []solar.DayPoint `json:"points"`
		Estimated bool             `json:"estimated"`
	}
	if err := c.getJSON(ctx, "/api/solar/day?date="+url.QueryEscape(date), &body); err != nil {
		return solar.DaySeries{}, err
	}
	return solar.DaySeries{Points: body.Points, Estimated: body.Estimated}, nil
}

// Topology reads the installation layout: inverters and batteries, which the
// pages need to label the charts and size the battery.
func (c *SiteClient) Topology(ctx context.Context) (install.Topology, error) {
	var body struct {
		Topology install.Topology `json:"topology"`
	}
	if err := c.getJSON(ctx, "/api/install", &body); err != nil {
		return install.Topology{}, err
	}
	return body.Topology, nil
}
