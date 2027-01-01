package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/extensions"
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
	in, err := c.Install(ctx)
	if err != nil {
		return install.Topology{}, err
	}
	return in.Topology, nil
}

// RemoteInstall is what the hub needs to know about how an installation is set
// up: its layout and its energy prices. The prices matter because the euros and
// the CO2 of a site must be computed with that site's tariffs, never with the
// hub's own defaults.
type RemoteInstall struct {
	Topology install.Topology
	Prices   solar.PriceConfig
}

// Install reads the installation description in one go.
func (c *SiteClient) Install(ctx context.Context) (RemoteInstall, error) {
	var body struct {
		Topology    install.Topology `json:"topology"`
		PriceImport float64          `json:"priceImportEur"`
		PriceExport float64          `json:"priceExportEur"`
		Co2PerKwh   float64          `json:"co2KgPerKwh"`
	}
	if err := c.getJSON(ctx, "/api/install", &body); err != nil {
		return RemoteInstall{}, err
	}
	if err := checkInverterKeys(body.Topology); err != nil {
		return RemoteInstall{}, err
	}
	return RemoteInstall{
		Topology: body.Topology,
		Prices: solar.PriceConfig{
			PriceImport: body.PriceImport,
			PriceExport: body.PriceExport,
			Co2PerKwh:   body.Co2PerKwh,
		},
	}, nil
}

// checkInverterKeys refuses a layout whose keys do not have the format an
// installation publishes: the pages use them as signal names.
func checkInverterKeys(t install.Topology) error {
	for _, inv := range t.Inverters {
		if !install.ValidInverterKey(inv.Key) {
			return fmt.Errorf("clave de inversor no válida: %q", inv.Key)
		}
	}
	return nil
}

// RemoteSettings is the full settings payload of an installation, read through
// GET /api/settings. It carries no secret: the HA connection is a boolean and
// the extensions hold only entity ids and names.
type RemoteSettings struct {
	InstallName     string            `json:"installName"`
	InstallLocation string            `json:"installLocation"`
	InstallLat      string            `json:"installLat"`
	InstallLon      string            `json:"installLon"`
	PriceImport     float64           `json:"priceImport"`
	PriceExport     float64           `json:"priceExport"`
	Co2Factor       float64           `json:"co2Factor"`
	Topology        install.Topology  `json:"topology"`
	Extensions      extensions.Config `json:"extensions"`
	AutoUpdate      bool              `json:"autoUpdate"`
	ResumenHora     string            `json:"resumenHora"`
	HAConnected     bool              `json:"haConnected"`
	Version         string            `json:"version"`
}

// Settings reads the installation settings in one go.
func (c *SiteClient) Settings(ctx context.Context) (*RemoteSettings, error) {
	var out RemoteSettings
	if err := c.getJSON(ctx, "/api/settings", &out); err != nil {
		return nil, err
	}
	if err := checkInverterKeys(out.Topology); err != nil {
		return nil, err
	}
	return &out, nil
}

// SettingsResult is the answer of POST /api/settings/{section} on an
// installation: the HTTP status and the flag (saved or error) it returned.
type SettingsResult struct {
	Status int
	OK     bool
	Flag   string
}

// PostSettings forwards a settings form (already parsed url.Values) to the
// installation, preserving the exact fields. The 200/400/401/403/404 status is
// returned as-is so the hub can tell a read-only token (403) from a section
// validation error (400) and an old installation without /api/settings (404).
func (c *SiteClient) PostSettings(ctx context.Context, section string, form url.Values) (*SettingsResult, error) {
	if c == nil || c.BaseURL == "" {
		return nil, fmt.Errorf("instalación sin dirección")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: siteReadTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/settings/"+section, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	res := &SettingsResult{Status: resp.StatusCode}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSiteBytes))
	if err != nil {
		return nil, err
	}
	var parsed struct {
		OK    bool   `json:"ok"`
		Flag  string `json:"flag"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		// Non-JSON answer (proxy error page): keep the status only.
		return res, nil
	}
	res.OK = parsed.OK
	res.Flag = parsed.Flag
	if parsed.Error != "" {
		res.Flag = parsed.Error
	}
	return res, nil
}

// Kpis reads the consolidated figures of one day, already decorated by the
// installation with its own prices.
func (c *SiteClient) Kpis(ctx context.Context, date string) (solar.DayKpis, error) {
	var k solar.DayKpis
	if err := c.getJSON(ctx, "/api/solar/kpis?date="+url.QueryEscape(date), &k); err != nil {
		return solar.DayKpis{}, err
	}
	return k, nil
}

// historyPage is how many days one read asks for. The endpoint refuses more
// than a thousand, so this is its ceiling and not a guess.
const historyPage = 1000

// historySpanDays is how far back the hub asks for daily rows. An installation
// does not publish when its records start, so the window is simply wide enough
// for the year view and its previous-period comparison.
const historySpanDays = 1095

// History reads the daily rows of a window, following the pagination until the
// site says there is nothing left. Dates are inclusive and both are required by
// the endpoint.
func (c *SiteClient) History(ctx context.Context, from, to string) ([]db.DailyRow, error) {
	var rows []db.DailyRow
	for offset := 0; ; offset += historyPage {
		var body struct {
			Total int              `json:"total"`
			Days  []remoteDailyRow `json:"days"`
		}
		q := fmt.Sprintf("/api/solar/history?from=%s&to=%s&limit=%d&offset=%d",
			url.QueryEscape(from), url.QueryEscape(to), historyPage, offset)
		if err := c.getJSON(ctx, q, &body); err != nil {
			return rows, err
		}
		for _, d := range body.Days {
			rows = append(rows, d.row())
		}
		if len(body.Days) < historyPage {
			return rows, nil
		}
	}
}

// HistoryWindow reads the widest window the hub asks for, ending today.
func (c *SiteClient) HistoryWindow(ctx context.Context) ([]db.DailyRow, error) {
	to := time.Now()
	from := to.AddDate(0, 0, -historySpanDays)
	return c.History(ctx, from.Format("2006-01-02"), to.Format("2006-01-02"))
}

// remoteDailyRow mirrors the camelCase payload of /api/solar/history, which is
// not the snake_case shape db.DailyRow serialises to. The endpoint flattens the
// optional figures to zero, so a day with no record and a day with a true zero
// cannot be told apart here: whatever arrives is taken at face value.
type remoteDailyRow struct {
	Date                 string   `json:"date"`
	ProductionKwh        *float64 `json:"productionKwh"`
	SolisKwh             *float64 `json:"solisKwh"`
	FoxKwh               *float64 `json:"foxKwh"`
	ConsumptionKwh       *float64 `json:"consumptionKwh"`
	GridImportKwh        *float64 `json:"gridImportKwh"`
	GridExportKwh        *float64 `json:"gridExportKwh"`
	BatteryChargedKwh    *float64 `json:"batteryChargedKwh"`
	BatteryDischargedKwh *float64 `json:"batteryDischargedKwh"`
	// InvertersKwh is the per-inverter production of the day. Installations
	// older than this feature do not send it, and then solisKwh/foxKwh are
	// all there is: the fallback the page already applies.
	InvertersKwh map[string]float64 `json:"invertersKwh"`
}

func (d remoteDailyRow) row() db.DailyRow {
	return db.DailyRow{
		Date:                 d.Date,
		ProductionKwh:        d.ProductionKwh,
		ConsumptionKwh:       d.ConsumptionKwh,
		GridImportKwh:        d.GridImportKwh,
		GridExportKwh:        d.GridExportKwh,
		BatteryChargedKwh:    d.BatteryChargedKwh,
		BatteryDischargedKwh: d.BatteryDischargedKwh,
		SolisKwh:             d.SolisKwh,
		FoxKwh:               d.FoxKwh,
		InvertersKwh:         invJSON(d.InvertersKwh),
	}
}

// invJSON re-encodes the per-inverter map into the JSON string db.DailyRow
// carries, which is what the page reads.
func invJSON(m map[string]float64) *string {
	if len(m) == 0 {
		return nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	s := string(b)
	return &s
}

// RemoteChargerState is the answer of GET /api/charger/state of one
// installation: whether its charger is active and the live state of each
// charger.
type RemoteChargerState struct {
	Active   bool
	Chargers []extensions.LiveCharger
}

// ChargerState reads the charger live state of an installation. The endpoint
// answers 200 with an empty list when the extension is off, so "no charger"
// and "request failed" stay tellable apart by the caller.
func (c *SiteClient) ChargerState(ctx context.Context) (RemoteChargerState, error) {
	var out RemoteChargerState
	if err := c.getJSON(ctx, "/api/charger/state", &out); err != nil {
		return RemoteChargerState{}, err
	}
	for _, ch := range out.Chargers {
		if !extensions.ValidChargerKey(ch.Key) {
			return RemoteChargerState{}, fmt.Errorf("clave de cargador no válida: %q", ch.Key)
		}
	}
	return out, nil
}

// ChargerAction is the body of POST /api/charger/action on an installation.
type ChargerAction struct {
	Charger string   `json:"charger"`
	Action  string   `json:"action"`
	Amps    *float64 `json:"amps,omitempty"`
	Time    string   `json:"schedTime,omitempty"`
	Hours   *float64 `json:"schedHours,omitempty"`
}

// ChargerActionError is a refused action: the HTTP status and the message the
// installation gave (its validation errors are the extensions errors).
type ChargerActionError struct {
	Status  int
	Message string
}

func (e *ChargerActionError) Error() string {
	return fmt.Sprintf("acción rechazada (HTTP %d): %s", e.Status, e.Message)
}

// ChargerAction sends one action to a charger of the installation. It needs a
// token with write scope whose owner is an admin there; anything else comes
// back as a *ChargerActionError with status 403.
func (c *SiteClient) ChargerAction(ctx context.Context, a ChargerAction) error {
	if c == nil || c.BaseURL == "" {
		return fmt.Errorf("instalación sin dirección")
	}
	payload, err := json.Marshal(a)
	if err != nil {
		return err
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: siteReadTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/api/charger/action", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	var out struct {
		Error string `json:"error"`
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = json.Unmarshal(body, &out)
	return &ChargerActionError{Status: resp.StatusCode, Message: out.Error}
}

// PutChargerImage stores the picture of one charger at the installation
// (#386). The data URL is the one the hub already cropped and capped, the same
// the installation's own page would store. A 401/403 (token without write
// scope, or not an admin's) comes back as a ChargerActionError.
func (c *SiteClient) PutChargerImage(ctx context.Context, key, dataURL string) error {
	if c == nil || c.BaseURL == "" {
		return fmt.Errorf("instalación sin dirección")
	}
	payload, err := json.Marshal(map[string]string{"image": dataURL})
	if err != nil {
		return err
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: siteReadTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.BaseURL+"/api/charger/image/"+url.PathEscape(key), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	var out struct {
		Error string `json:"error"`
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	_ = json.Unmarshal(body, &out)
	return &ChargerActionError{Status: resp.StatusCode, Message: out.Error}
}

// ChargerImage fetches the picture of one charger and returns the raw response
// so the caller can stream its body straight through: the hub never buffers a
// picture in memory. It forwards the browser's If-None-Match, so the
// installation answers 304 instead of sending the picture again.
func (c *SiteClient) ChargerImage(ctx context.Context, key, ifNoneMatch string) (*http.Response, error) {
	if c == nil || c.BaseURL == "" {
		return nil, fmt.Errorf("instalación sin dirección")
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: siteReadTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/api/charger/image/"+key, nil)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	return client.Do(req)
}

// RemoteChargerDay is the answer of GET /api/charger/day: the 5-minute curve
// plus the two energy figures the page prints beside it. The energy comes from
// the installation's own accounting, never from integrating the curve here.
type RemoteChargerDay struct {
	Date     string
	Points   []extensions.CurvePoint
	DayKwh   float64
	TotalKwh float64
}

// ChargerDay reads the day curve and energy figures of one charger.
func (c *SiteClient) ChargerDay(ctx context.Context, key, date string) (RemoteChargerDay, error) {
	var body struct {
		Date     string                  `json:"date"`
		Points   []extensions.CurvePoint `json:"points"`
		DayKwh   float64                 `json:"day_kwh"`
		TotalKwh float64                 `json:"total_kwh"`
	}
	q := "/api/charger/day?charger=" + url.QueryEscape(key) + "&date=" + url.QueryEscape(date)
	if err := c.getJSON(ctx, q, &body); err != nil {
		return RemoteChargerDay{}, err
	}
	return RemoteChargerDay{Date: body.Date, Points: body.Points, DayKwh: body.DayKwh, TotalKwh: body.TotalKwh}, nil
}

// RemoteChargerHistory is the answer of GET /api/charger/history?times=1: the
// daily charged energy plus the charging windows, which are the slow read of
// the page and therefore only travel when asked for.
type RemoteChargerHistory struct {
	Days  []extensions.ChargerHistoryRow
	Times map[string]extensions.ChargerDayTimes
}

// ChargerHistory reads the daily history and charging windows of one charger.
func (c *SiteClient) ChargerHistory(ctx context.Context, from, to, key string) (RemoteChargerHistory, error) {
	var body struct {
		Days  []extensions.ChargerHistoryRow        `json:"days"`
		Times map[string]extensions.ChargerDayTimes `json:"times"`
	}
	q := "/api/charger/history?from=" + url.QueryEscape(from) + "&to=" + url.QueryEscape(to) +
		"&charger=" + url.QueryEscape(key) + "&times=1"
	if err := c.getJSON(ctx, q, &body); err != nil {
		return RemoteChargerHistory{}, err
	}
	return RemoteChargerHistory{Days: body.Days, Times: body.Times}, nil
}
