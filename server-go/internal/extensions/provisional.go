package extensions

import (
	"encoding/json"
	"log"
	"math"
	"time"

	"helios-server/internal/db"
)

// chargerHistoryDays es la ventana hacia atrás del relleno del contador.
const chargerHistoryDays = 9

func provisionalKey(key string) string { return "charger_provisional:" + key }

// provisional es energía de días parados que se sumó al día de la vuelta porque
// el histórico no estaba. Cuando el relleno escriba esos días, sale de ahí.
type provisional struct {
	Since string   `json:"since"` // día de la base: el primero que puede faltar
	Base  float64  `json:"base"`  // contador en la base
	Date  string   `json:"date"`  // día al que se sumó
	Kwh   float64  `json:"kwh"`   // lo que queda por mover
	PvKwh *float64 `json:"pvKwh,omitempty"`
}

// readProvisional devuelve los apuntes que aún se pueden mover: los de días que
// el relleno ya no alcanza se olvidan.
func (e *Ext) readProvisional(key string) []provisional {
	raw, err := e.DB.KVGet(provisionalKey(key))
	if err != nil || raw == "" {
		return nil
	}
	var all, live []provisional
	if err := json.Unmarshal([]byte(raw), &all); err != nil {
		return nil
	}
	oldest := time.Now().AddDate(0, 0, -chargerHistoryDays).Format("2006-01-02")
	for _, p := range all {
		if p.Date > oldest && p.Kwh > 0 {
			live = append(live, p)
		}
	}
	return live
}

// gapUncovered dice si entre la base y ayer queda algún día sin fila: el relleno
// puede escribirlo más tarde.
func (e *Ext) gapUncovered(key, since string) bool {
	yesterday := time.Now().AddDate(0, 0, -1)
	last := yesterday.Format("2006-01-02")
	if since > last {
		return false
	}
	rows, err := e.DB.ChargerHistoryRange(since, last, key)
	if err != nil {
		return true
	}
	have := map[string]bool{}
	for _, r := range rows {
		have[r.Date] = r.Kwh != nil
	}
	for i := 0; i <= chargerHistoryDays; i++ {
		day := yesterday.AddDate(0, 0, -i).Format("2006-01-02")
		if day < since {
			break
		}
		if !have[day] {
			return true
		}
	}
	return false
}

// addProvisional suma a hoy y apunta de dónde viene la energía.
func (e *Ext) addProvisional(key, since string, base, kwh float64, pv *float64) error {
	p := provisional{Since: since, Base: base, Date: todayStr(), Kwh: kwh, PvKwh: pv}
	raw, err := json.Marshal(append(e.readProvisional(key), p))
	if err != nil {
		return err
	}
	return e.DB.AddChargerKwhProvisional(p.Date, key, kwh, pv, provisionalKey(key), string(raw))
}

// writeBackfilledDay escribe un día del relleno. Si su energía ya se había
// sumado al día de la vuelta, la mueve.
func (e *Ext) writeBackfilledDay(key, date string, kwh float64, pv *float64, lastOfDay float64) error {
	list := e.readProvisional(key)
	for i, p := range list {
		if date < p.Since || date >= p.Date {
			continue
		}
		take := kwh
		if date == p.Since {
			// La base se tomó durante ese día: solo se sumó lo posterior.
			take = math.Max(0, math.Min(kwh, lastOfDay-p.Base))
		}
		take = round3(math.Min(take, p.Kwh))
		if take <= 0 {
			break
		}
		move := db.ChargerMove{Date: p.Date, Kwh: take}
		if p.PvKwh != nil {
			v := round3(*p.PvKwh * take / p.Kwh)
			move.PvKwh = &v
			rest := round3(*p.PvKwh - v)
			list[i].PvKwh = &rest
		}
		list[i].Kwh = round3(p.Kwh - take)
		raw, err := json.Marshal(list)
		if err != nil {
			return err
		}
		log.Printf("[extensions] cargador %s: %v kWh pasan del %s al %s", key, take, p.Date, date)
		return e.DB.SetChargerKwhMoving(date, key, kwh, pv, move, provisionalKey(key), string(raw))
	}
	return e.DB.SetChargerKwhIfNull(date, key, kwh, pv)
}

// SettleProvisional vuelve a pedir el histórico de los cargadores con energía
// por mover. Sin nada pendiente no llama a Home Assistant.
func (e *Ext) SettleProvisional(h HA) int {
	c := e.Store.Get()
	if !ChargerActive(c) {
		return 0
	}
	n := 0
	for _, ch := range c.CarCharger.Chargers {
		if ch.EnergyTotalID == "" {
			continue
		}
		e.counterMu.Lock()
		pending := false
		for _, p := range e.readProvisional(ch.Key) {
			missing, err := e.DB.MissingChargerDays(p.Since, p.Date, ch.Key)
			pending = pending || (err == nil && len(missing) > 0)
		}
		e.counterMu.Unlock()
		if pending {
			n += e.BackfillOneCharger(h, ch)
		}
	}
	return n
}
