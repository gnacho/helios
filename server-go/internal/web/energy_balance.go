package web

import (
	"math"

	"helios-server/internal/solar"
)

// Daily energy balance chart (Home Assistant Energy style): hourly grid
// import/export and battery charge/discharge in kWh, built from the 5-minute
// day series (Grid is positive while importing, BatteryPower positive while
// charging).

const (
	energyBalanceW      = 1160.0
	energyBalanceH      = 290.0
	energyBalanceTop    = 12.0
	energyBalanceBottom = 26.0
	energyBalanceLeft   = 44.0
	energyBalanceRight  = 14.0
)

type energyBalanceBar struct {
	X, Y, W, H float64
	Color      string
}

type energyBalanceLegend struct {
	Label     string
	Color     string
	TotalText string
}

type energyBalanceModel struct {
	W, H      float64
	Lang      string
	Aria      string
	EmptyText string
	HasData   bool
	TicksX    []chartTick
	TicksY    []chartTick
	Bars      []energyBalanceBar
	Legend    []energyBalanceLegend
	Hover     []hoverCol
}

// BuildEnergyBalance aggregates the day series into 24 hourly buckets of kWh
// for the four flows. The chart is rendered server-side like the rest of the
// dashboard; no extra data has to be stored.
func BuildEnergyBalance(lang string, points []solar.DayPoint, pal Palette) energyBalanceModel {
	var imp, exp, chg, dis [24]float64
	dtH := float64(stepMin) / 60
	for _, p := range points {
		h := p.T / 60
		if h < 0 || h > 23 {
			continue
		}
		if p.Grid != nil {
			if *p.Grid > 0 {
				imp[h] += *p.Grid * dtH
			} else {
				exp[h] += -*p.Grid * dtH
			}
		}
		if p.BatteryPower > 0 {
			chg[h] += p.BatteryPower * dtH
		} else {
			dis[h] += -p.BatteryPower * dtH
		}
	}

	var totImp, totExp, totChg, totDis float64
	maxV := 0.0
	for h := 0; h < 24; h++ {
		totImp += imp[h]
		totExp += exp[h]
		totChg += chg[h]
		totDis += dis[h]
		for _, v := range []float64{imp[h], exp[h], chg[h], dis[h]} {
			if v > maxV {
				maxV = v
			}
		}
	}

	m := energyBalanceModel{
		W:         energyBalanceW,
		H:         energyBalanceH,
		Lang:      lang,
		Aria:      T(lang, "energia.aria"),
		EmptyText: T(lang, "energia.noData"),
		HasData:   maxV > 0.0005,
		Legend: []energyBalanceLegend{
			{Label: T(lang, "energia.import"), Color: pal.RedCompra, TotalText: fmtEnergy(lang, totImp)},
			{Label: T(lang, "energia.export"), Color: pal.RedVertido, TotalText: fmtEnergy(lang, totExp)},
			{Label: T(lang, "energia.charge"), Color: pal.Bateria, TotalText: fmtEnergy(lang, totChg)},
			{Label: T(lang, "energia.discharge"), Color: pal.Solar, TotalText: fmtEnergy(lang, totDis)},
		},
	}
	if !m.HasData {
		return m
	}

	plotL, plotR := energyBalanceLeft, energyBalanceW-energyBalanceRight
	plotT, plotB := energyBalanceTop, energyBalanceH-energyBalanceBottom
	yMax, step, dec := energyScale(maxV)

	for v := 0.0; v <= yMax+step/2; v += step {
		y := plotT + (1-v/yMax)*(plotB-plotT)
		m.TicksY = append(m.TicksY, chartTick{X: plotL - 6, Y: y + 4, Label: formatNumber(lang, v, dec)})
	}
	slot := (plotR - plotL) / 24
	for h := 0; h < 24; h += 3 {
		x := plotL + (float64(h)+0.5)*slot
		m.TicksX = append(m.TicksX, chartTick{X: x, Y: energyBalanceH - 6, Label: fmtTime(h * 60)})
	}

	groupW := slot * 0.72
	barGap := 1.0
	barW := (groupW - 3*barGap) / 4
	series := []struct {
		vals  *[24]float64
		color string
	}{
		{&imp, pal.RedCompra},
		{&exp, pal.RedVertido},
		{&chg, pal.Bateria},
		{&dis, pal.Solar},
	}
	for h := 0; h < 24; h++ {
		gx := plotL + float64(h)*slot + (slot-groupW)/2
		for s, se := range series {
			v := se.vals[h]
			if v <= 0.0005 {
				continue
			}
			hpx := v / yMax * (plotB - plotT)
			if hpx < 1 {
				hpx = 1
			}
			m.Bars = append(m.Bars, energyBalanceBar{
				X:     gx + float64(s)*(barW+barGap),
				Y:     plotB - hpx,
				W:     barW,
				H:     hpx,
				Color: se.color,
			})
		}
	}

	samples := make([]hoverSample, 0, 24)
	for h := 0; h < 24; h++ {
		samples = append(samples, hoverSample{
			X:     plotL + (float64(h)+0.5)*slot,
			W:     slot,
			Title: fmtTime(h * 60),
			Rows: []hoverRow{
				{Color: pal.RedCompra, Label: T(lang, "energia.import"), Value: fmtEnergy(lang, imp[h]) + " kWh"},
				{Color: pal.RedVertido, Label: T(lang, "energia.export"), Value: fmtEnergy(lang, exp[h]) + " kWh"},
				{Color: pal.Bateria, Label: T(lang, "energia.charge"), Value: fmtEnergy(lang, chg[h]) + " kWh"},
				{Color: pal.Solar, Label: T(lang, "energia.discharge"), Value: fmtEnergy(lang, dis[h]) + " kWh"},
			},
		})
	}
	m.Hover = buildHoverCols(samples, hoverBox{Left: plotL, Right: plotR, Top: plotT, Bottom: plotB})
	return m
}

// energyScale picks a round kWh step so the axis has at most five intervals.
func energyScale(maxV float64) (yMax, step float64, dec int) {
	for _, s := range []float64{0.1, 0.2, 0.5, 1, 2, 5, 10, 20, 50, 100} {
		if maxV/s <= 5 {
			yMax = math.Ceil(maxV/s-1e-9) * s
			if yMax <= 0 {
				yMax = s
			}
			if s < 1 {
				return yMax, s, 1
			}
			return yMax, s, 0
		}
	}
	s := math.Pow(10, math.Floor(math.Log10(maxV)))
	yMax = math.Ceil(maxV/s-1e-9) * s
	return yMax, s, 0
}
