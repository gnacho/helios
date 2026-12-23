package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"helios-server/internal/auth"
	"helios-server/internal/extensions"
)

// /coche page (port of Coche.tsx from the Node overlay). The BYD module in
// extensions already computes every value the React page consumed; this page
// renders it from the $byd signal subtree and calls the EXISTING JSON API
// (POST /api/byd/action) through Datastar. BYD action button labels stay
// Spanish literals (see bydPressActions in ajustes.go for the reason).

// bydView carries everything CochePage renders.
type bydView struct {
	pageProps
	Signals string

	IsAdmin   bool
	HasLock   bool // lock entity configured: show lock/unlock buttons
	HasAc     bool // AC switch configured: show AC toggle
	HasTires  bool // tire sensors reporting: show the pressure grid
	HasSentry bool // sentry state known: show the chip
	Live      *extensions.BydLive
}

func (u *UI) handleCoche(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	lang := u.userLang(userID)
	p := u.baseProps(r, userID, "/coche", "")
	p.Title = T(lang, "nav.coche")

	if u.ExtStore == nil {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	cfg := u.ExtStore.Get()
	if !extensions.BydActive(cfg) {
		// Módulo desactivado: vuelta al inicio (como el Navigate de React).
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}

	var live *extensions.BydLive
	if u.ExtHA != nil {
		live = extensions.ComputeBydLive(u.ExtHA, cfg)
	}
	_, _, isAdmin := u.currentUserActor(r)

	v := bydView{
		pageProps: p,
		Signals:   string(bydSignalsJSON(lang, live)),
		IsAdmin:   isAdmin,
		HasLock:   cfg.Byd.LockID != nil && *cfg.Byd.LockID != "",
		HasAc:     cfg.Byd.AcSwitchID != nil && *cfg.Byd.AcSwitchID != "",
		HasTires:  live != nil && live.Tires.Fl != nil,
		HasSentry: live != nil && live.Sentry != nil,
		Live:      live,
	}
	_ = CochePage(v).Render(r.Context(), w)
}

// bydStreamSignals builds the $byd subtree of /ui/stream (nil when the module
// is off: pages without byd bindings ignore the key entirely).
func (u *UI) bydStreamSignals(lang string) map[string]any {
	if u.ExtStore == nil {
		return nil
	}
	cfg := u.ExtStore.Get()
	if !extensions.BydActive(cfg) {
		return nil
	}
	var live *extensions.BydLive
	if u.ExtHA != nil {
		live = extensions.ComputeBydLive(u.ExtHA, cfg)
	}
	return bydSignalMap(lang, live)
}

// bydSignalsJSON is the initial data-signals payload of the page: the $byd
// subtree plus the action/busy signals the buttons share with the API.
func bydSignalsJSON(lang string, live *extensions.BydLive) []byte {
	signals := map[string]any{
		"byd":     bydSignalMap(lang, live),
		"action":  "",
		"value":   nil,
		"bydBusy": false,
	}
	b, err := json.Marshal(signals)
	if err != nil {
		return []byte("{}")
	}
	return b
}

// bydSignalMap maps a BydLive into server-formatted signal values: texts ready
// to render plus raw numbers for the reactive bits (gauge color, map source).
// live may be nil (HA down): the page falls back to the offline skeleton.
func bydSignalMap(lang string, live *extensions.BydLive) map[string]any {
	s := map[string]any{
		"online":        false,
		"stateText":     T(lang, "coche.stateOffline"),
		"soc":           0,
		"socText":       "-",
		"rangeText":     "-",
		"odoText":       "-",
		"powerText":     "-",
		"charging":      false,
		"plugged":       false,
		"locked":        false,
		"lockText":      "-",
		"lockUnlocked":  false,
		"doorsOpen":     false,
		"windowsOpen":   false,
		"cabinText":     "-",
		"extText":       "-",
		"lat":           0,
		"lon":           0,
		"mapSrc":        "",
		"locText":       "-",
		"gpsAgeText":    "-",
		"updText":       "-",
		"remainingText": "-",
		"ctf":           false,
		"repeat":        false,
		"schedOn":       false,
		"acOn":          false,
		"schedStart":    "",
		"schedEnd":      "",
		"tireFlText":    "-",
		"tireFrText":    "-",
		"tireRlText":    "-",
		"tireRrText":    "-",
		"tireAvgText":   "-",
		"consRecent":    "-",
		"cons50":        "-",
		"consToday":     "-",
		"consLife":      "-",
	}
	if live == nil {
		return s
	}

	online := live.Online
	s["online"] = online
	if !online {
		return s
	}

	s["stateText"] = T(lang, "coche.stateOnline")
	if live.Charging {
		state := T(lang, "coche.stateCharging")
		if live.PowerKw != nil && *live.PowerKw > 0 {
			state += " · " + fmtKwVal(lang, *live.PowerKw) + " kW"
		}
		s["stateText"] = state
	}
	s["charging"] = live.Charging
	s["plugged"] = live.Plugged
	s["doorsOpen"] = live.DoorsOpen
	s["windowsOpen"] = live.WindowsOpen

	if live.Soc != nil {
		s["soc"] = *live.Soc
		s["socText"] = formatNumber(lang, *live.Soc, 0) + " %"
	}
	if live.RangeKm != nil {
		s["rangeText"] = formatNumber(lang, *live.RangeKm, 0) + " km"
	}
	if live.OdometerKm != nil {
		s["odoText"] = formatNumber(lang, *live.OdometerKm, 0) + " km"
	}
	if live.PowerKw != nil {
		s["powerText"] = fmtKwVal(lang, *live.PowerKw)
	}
	if live.CabinTempC != nil {
		s["cabinText"] = formatNumber(lang, *live.CabinTempC, 1) + " °C"
	}
	if live.ExteriorTempC != nil {
		s["extText"] = formatNumber(lang, *live.ExteriorTempC, 1) + " °C"
	}
	if live.Locked != nil {
		s["locked"] = *live.Locked
		if *live.Locked {
			s["lockText"] = T(lang, "coche.chipClosed")
		} else {
			s["lockText"] = T(lang, "coche.chipOpen")
		}
	}
	if live.LockUnlocked != nil {
		s["lockUnlocked"] = *live.LockUnlocked
	}
	if live.ChargeToFullOn != nil {
		s["ctf"] = *live.ChargeToFullOn
	}
	if live.RepeatDailyOn != nil {
		s["repeat"] = *live.RepeatDailyOn
	}
	if live.ScheduleEnabledOn != nil {
		s["schedOn"] = *live.ScheduleEnabledOn
	}
	if live.AcOn != nil {
		s["acOn"] = *live.AcOn
	}
	s["schedStart"] = hhmm(derefStr(live.ScheduleStart))
	s["schedEnd"] = hhmm(derefStr(live.ScheduleEnd))
	if live.RemainingMin != nil {
		s["remainingText"] = fmtTime(*live.RemainingMin)
	}
	if live.GpsAgeMin != nil {
		s["gpsAgeText"] = fmtTime(*live.GpsAgeMin)
	}
	if live.LastUpdateMin != nil {
		s["updText"] = fmtTime(*live.LastUpdateMin)
	}
	if live.Location != nil && *live.Location != "" {
		s["locText"] = *live.Location
	}
	if live.Lat != nil && live.Lon != nil {
		s["lat"] = *live.Lat
		s["lon"] = *live.Lon
		s["mapSrc"] = osmEmbed(*live.Lat, *live.Lon)
	}
	if live.Tires.Fl != nil {
		s["tireFlText"] = formatNumber(lang, *live.Tires.Fl, 2) + " bar"
	}
	if live.Tires.Fr != nil {
		s["tireFrText"] = formatNumber(lang, *live.Tires.Fr, 2) + " bar"
	}
	if live.Tires.Rl != nil {
		s["tireRlText"] = formatNumber(lang, *live.Tires.Rl, 2) + " bar"
	}
	if live.Tires.Rr != nil {
		s["tireRrText"] = formatNumber(lang, *live.Tires.Rr, 2) + " bar"
	}
	s["tireAvgText"] = bydTireAvg(lang, live.Tires)
	if live.ConsumptionRecent != nil {
		s["consRecent"] = formatNumber(lang, *live.ConsumptionRecent, 1) + " kWh/100"
	}
	if live.Consumption50 != nil {
		s["cons50"] = formatNumber(lang, *live.Consumption50, 1) + " kWh/100"
	}
	if live.ConsumptionToday != nil {
		s["consToday"] = formatNumber(lang, *live.ConsumptionToday, 1) + " kWh/100"
	}
	if live.ConsumptionLifetime != nil {
		s["consLife"] = formatNumber(lang, *live.ConsumptionLifetime, 1) + " kWh/100"
	}
	return s
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// osmEmbed is the OpenStreetMap embed URL for one point (the iframe src).
func osmEmbed(lat, lon float64) string {
	return fmt.Sprintf("https://www.openstreetmap.org/export/embed.html?bbox=%.5f%%2C%.5f%%2C%.5f%%2C%.5f&layer=mapnik&marker=%.5f%%2C%.5f",
		lon-0.004, lat-0.002, lon+0.004, lat+0.002, lat, lon)
}

// bydTireAvg averages the reported tire pressures (bar).
func bydTireAvg(lang string, t extensions.BydTires) string {
	sum, n := 0.0, 0
	for _, v := range []*float64{t.Fl, t.Fr, t.Rl, t.Rr} {
		if v != nil {
			sum += *v
			n++
		}
	}
	if n == 0 {
		return "-"
	}
	return formatNumber(lang, sum/float64(n), 1) + " bar"
}

// hhmm trims a "HH:MM:SS" HA time value to "HH:MM" for the time inputs.
func hhmm(s string) string {
	parts := strings.Split(s, ":")
	if len(parts) >= 2 {
		return parts[0] + ":" + parts[1]
	}
	return s
}

// bydCarActions is the press-action list of the car page (superset of the
// ajustes panel: it adds close_windows). Spanish literals, same convention.
func bydCarActions() []bydActionView {
	return []bydActionView{
		{Action: "start_charging", Label: "Iniciar carga"},
		{Action: "stop_charging", Label: "Detener carga"},
		{Action: "force_poll", Label: "Forzar sondeo"},
		{Action: "flash_lights", Label: "Luces"},
		{Action: "find_car", Label: "Buscar coche"},
		{Action: "close_windows", Label: "Cerrar ventanas"},
	}
}
