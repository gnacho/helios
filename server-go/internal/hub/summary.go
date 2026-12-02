// Package hub implements the contract an installation exposes to a hub and the
// aggregation a hub does over several installations. Nothing in this package
// stores series: the board is painted from what each installation reports.
package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

// Contract is the version of the JSON contract. A hub refuses a contract it
// does not know instead of guessing field meanings.
const Contract = 1

// Summary is one installation's answer. Pointer fields distinguish "no data"
// from zero: a site without a consolidated day returns a null day, never zeros.
type Summary struct {
	Contract    int               `json:"contract"`
	GeneratedAt string            `json:"generated_at"`
	Site        SiteInfo          `json:"site"`
	Today       *Day              `json:"today"`
	Live        *Live             `json:"live"`
	Windows     map[string]Window `json:"windows"`
}

type SiteInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type Day struct {
	Date                 string  `json:"date"`
	ProductionKwh        float64 `json:"production_kwh"`
	ConsumptionKwh       float64 `json:"consumption_kwh"`
	GridImportKwh        float64 `json:"grid_import_kwh"`
	GridExportKwh        float64 `json:"grid_export_kwh"`
	BatteryChargedKwh    float64 `json:"battery_charged_kwh"`
	BatteryDischargedKwh float64 `json:"battery_discharged_kwh"`
	AutoconsumoPct       float64 `json:"autoconsumo_pct"`
	AutosuficienciaPct   float64 `json:"autosuficiencia_pct"`
}

type Live struct {
	ProductionKw   float64  `json:"production_kw"`
	ConsumptionKw  *float64 `json:"consumption_kw"`
	GridKw         *float64 `json:"grid_kw"`
	BatteryKw      float64  `json:"battery_kw"`
	Soc            float64  `json:"soc"`
	BatteryStatus  string   `json:"battery_status"`
	InverterOnline bool     `json:"inverter_online"`
	HaOnline       bool     `json:"ha_online"`
	At             string   `json:"at"`
}

type Point struct {
	Date           string  `json:"date"`
	ProductionKwh  float64 `json:"production_kwh"`
	ConsumptionKwh float64 `json:"consumption_kwh"`
}

type Window struct {
	From           string  `json:"from"`
	To             string  `json:"to"`
	ProductionKwh  float64 `json:"production_kwh"`
	ConsumptionKwh float64 `json:"consumption_kwh"`
	GridImportKwh  float64 `json:"grid_import_kwh"`
	GridExportKwh  float64 `json:"grid_export_kwh"`
	DaysWithData   int     `json:"days_with_data"`
	Daily          []Point `json:"daily"`
}

// WindowFor returns a window by name ("7", "30"). A missing window is an empty
// one, so callers never dereference nil.
func (s *Summary) WindowFor(name string) Window {
	if s == nil {
		return Window{Daily: []Point{}}
	}
	if w, ok := s.Windows[name]; ok {
		if w.Daily == nil {
			w.Daily = []Point{}
		}
		return w
	}
	return Window{Daily: []Point{}}
}

// maxSummaryBytes caps what one installation can make the hub read.
const maxSummaryBytes = 1 << 20

// ErrContract means the installation answered with a contract this hub does not
// understand, or with something that is not a summary at all.
var ErrContract = fmt.Errorf("contrato de resumen no compatible")

// Fetch asks one installation for its summary. The caller owns the timeout
// through ctx: the hub uses a short one so a dead site never blocks the board.
func Fetch(ctx context.Context, client *http.Client, baseURL, token string) (*Summary, error) {
	if client == nil {
		client = &http.Client{Timeout: 3 * time.Second}
	}
	url := strings.TrimRight(baseURL, "/") + "/api/site/summary"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("respuesta HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSummaryBytes))
	if err != nil {
		return nil, err
	}
	var out Summary
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrContract, err)
	}
	if out.Contract != Contract {
		return nil, fmt.Errorf("%w: la instalación habla el contrato %d y el hub el %d", ErrContract, out.Contract, Contract)
	}
	for _, w := range out.Windows {
		for _, p := range w.Daily {
			if math.IsNaN(p.ProductionKwh) || math.IsInf(p.ProductionKwh, 0) {
				return nil, fmt.Errorf("%w: valor no finito", ErrContract)
			}
		}
	}
	return &out, nil
}
