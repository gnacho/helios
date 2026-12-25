package web

import (
	"strconv"

	"helios-server/internal/hub"
)

// hubGlobalView is the Global summary card of the board (#382): what all the
// installations that answer add up to, now and today, plus how today's
// production splits between them.
type hubGlobalView struct {
	Online, Total int

	// Live power, summed over the sites whose Home Assistant answers.
	LiveN         int
	LiveProdKw    float64
	LiveConsKw    float64
	LiveConsKnown bool

	HasToday    bool
	ProdKwh     float64
	ConsKwh     float64
	ImportKwh   float64
	ExportKwh   float64
	Autoconsumo string // "" when it cannot be worked out
	Autosuf     string

	D7, D30 hub.Window

	Shares []hubShare
}

var sharePalette = []string{"#f59e0b", "#3b82f6", "#10b981", "#8b5cf6", "#ef4444", "#14b8a6"}

// hubShare is one site's slice of today's production.
type hubShare struct {
	Name  string
	Color string
	Kwh   float64
	Pct   float64
}

func (s hubShare) Style() string {
	c := s.Color
	if c == "" {
		c = "#f59e0b"
	}
	return "width:" + strconv.FormatFloat(s.Pct, 'f', 2, 64) + "%;background:" + c
}

func (s hubShare) Dot() string {
	c := s.Color
	if c == "" {
		c = "#f59e0b"
	}
	return "background:" + c
}

// buildHubGlobal adds up the cards. Self-consumption and self-sufficiency are
// each installation's own figure weighted by its production or consumption:
// a small roof at 100 % must not weigh as much as a big one at 40 %. They are
// not recomputed from the summed grid figures because a site without an export
// meter reports 0 kWh exported, and that would read as 100 % self-consumption.
func buildHubGlobal(v hubView) hubGlobalView {
	g := hubGlobalView{Total: len(v.Cards), D7: v.TotalsD7, D30: v.TotalsD30}
	consMissing := false
	for _, c := range v.Cards {
		if c.State == hub.StateOK {
			g.Online++
		}
		if c.Live != nil && c.Live.HaOnline {
			g.LiveN++
			g.LiveProdKw += c.Live.ProductionKw
			if c.Live.ConsumptionKw != nil {
				g.LiveConsKw += *c.Live.ConsumptionKw
			} else {
				consMissing = true
			}
		}
	}
	g.LiveConsKnown = g.LiveN > 0 && !consMissing
	g.LiveProdKw = roundTo(g.LiveProdKw, 2)
	g.LiveConsKw = roundTo(g.LiveConsKw, 2)

	if v.HasToday > 0 {
		g.HasToday = true
		g.ProdKwh, g.ConsKwh = v.Totals.ProductionKwh, v.Totals.ConsumptionKwh
		g.ImportKwh, g.ExportKwh = v.Totals.GridImportKwh, v.Totals.GridExportKwh
		var acW, acP, asW, asC float64
		for _, c := range v.Cards {
			if !c.HasToday {
				continue
			}
			if c.Today.ProductionKwh > 0 {
				acW += c.Today.AutoconsumoPct * c.Today.ProductionKwh
				acP += c.Today.ProductionKwh
			}
			if c.Today.ConsumptionKwh > 0 {
				asW += c.Today.AutosuficienciaPct * c.Today.ConsumptionKwh
				asC += c.Today.ConsumptionKwh
			}
		}
		if acP > 0 {
			g.Autoconsumo = fmtPct(v.Lang, clampPct(acW/acP))
		}
		if asC > 0 {
			g.Autosuf = fmtPct(v.Lang, clampPct(asW/asC))
		}
		if g.ProdKwh > 0 {
			for _, c := range v.Cards {
				if !c.HasToday || c.Today.ProductionKwh <= 0 {
					continue
				}
				color := c.Color
				if color == "" {
					// Sin color propio, uno de la paleta por orden: con el
					// mismo ámbar para todas, la barra no distinguía nada.
					color = sharePalette[len(g.Shares)%len(sharePalette)]
				}
				g.Shares = append(g.Shares, hubShare{
					Name: c.Name, Color: color, Kwh: c.Today.ProductionKwh,
					Pct: roundTo(c.Today.ProductionKwh/g.ProdKwh*100, 2),
				})
			}
		}
	}
	return g
}
