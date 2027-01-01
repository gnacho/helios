package extensions

import (
	"encoding/json"
	"log"
	"math"
	"sync"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/install"
)

const chargerGlitchKwh = 50.0

// Una bajada del contador solo es un reset si se mantiene: algunos firmwares
// publican un 0 suelto al reconectar.
const (
	chargerResetTicks  = 3
	chargerResetWindow = chargerResetTicks * time.Minute
)

// Ticks que se espera al histórico de los días parados antes de sumar sin él.
const chargerGapTicks = 10

// Ext agrupa estado resuelto + BD + topología para el acumulador.
type Ext struct {
	Store *Store
	DB    *db.DB
	Inst  *install.Store

	curveMu    sync.Mutex
	curveCache map[string]curveEntry

	timesMu    sync.Mutex
	timesCache map[string]timesEntry

	// counterMu serializa acumulador y relleno: los dos mueven la base.
	counterMu   sync.Mutex
	counterLow  map[string]counterDrop
	counterWait map[string]int
}

// counterDrop es una bajada del contador pendiente de confirmar.
type counterDrop struct {
	first float64
	ticks int
}

func New(store *Store, database *db.DB, inst *install.Store) *Ext {
	return &Ext{
		Store: store, DB: database, Inst: inst,
		counterLow: map[string]counterDrop{}, counterWait: map[string]int{},
	}
}

func todayStr() string {
	return time.Now().Format("2006-01-02")
}

func counterKey(key string) string { return "charger_counter:" + key }

type counterBase struct {
	Date  string  `json:"date"`
	Total float64 `json:"total"`
}

func (e *Ext) readCounterBase(key string) *counterBase {
	if raw, err := e.DB.KVGet(counterKey(key)); err == nil && raw != "" {
		var cb counterBase
		if err := json.Unmarshal([]byte(raw), &cb); err == nil {
			return &cb
		}
	}
	// Base legacy plana heredada por 'main'.
	if key == "main" {
		if raw, err := e.DB.KVGet("charger_counter"); err == nil && raw != "" {
			var cb counterBase
			if err := json.Unmarshal([]byte(raw), &cb); err == nil {
				return &cb
			}
		}
	}
	return nil
}

func (e *Ext) writeCounterBase(key string, total float64) {
	e.writeCounterBaseAt(key, todayStr(), total)
}

func (e *Ext) writeCounterBaseAt(key, day string, total float64) {
	raw, err := json.Marshal(counterBase{Date: day, Total: total})
	if err != nil {
		return
	}
	e.DB.KVSet(counterKey(key), string(raw))
}

// dropConfirmed cuenta una lectura por debajo de la base. Al llegar al límite
// devuelve la primera lectura baja, que pasa a ser la base.
func (e *Ext) dropConfirmed(key string, total float64) (float64, bool) {
	d, ok := e.counterLow[key]
	if !ok {
		d.first = total
	}
	d.first = math.Min(d.first, total)
	d.ticks++
	if d.ticks < chargerResetTicks {
		e.counterLow[key] = d
		return 0, false
	}
	delete(e.counterLow, key)
	return d.first, true
}

// fillGap escribe, antes de sumar a hoy, los días cerrados sin fila desde la
// base: si no, su energía contaría hoy y otra vez al rellenarlos. Devuelve false
// si hay que esperar al siguiente tick.
func (e *Ext) fillGap(h HA, c Charger, since string) bool {
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	if since > yesterday {
		return true
	}
	missing, err := e.DB.MissingChargerDays(since, yesterday, c.Key)
	if err == nil && len(missing) > 0 {
		_, err = e.backfillCounter(h, c)
	}
	if err == nil {
		// Sin fila daily de ayer el histórico aún no está consolidado.
		var ok bool
		if ok, err = e.DB.HasDailyRow(yesterday); err == nil && ok {
			delete(e.counterWait, c.Key)
			return true
		}
	}
	e.counterWait[c.Key]++
	if e.counterWait[c.Key] <= chargerGapTicks {
		return false
	}
	delete(e.counterWait, c.Key)
	log.Printf("[extensions] cargador %s: sin histórico de los días parados, se suma a hoy (%v)", c.Key, err)
	return true
}

// AccumulateChargerDaily: tick de acumulación para todos los cargadores.
func (e *Ext) AccumulateChargerDaily(h HA) {
	c := e.Store.Get()
	if !ChargerActive(c) {
		return
	}
	for _, ch := range c.CarCharger.Chargers {
		e.accumulateOne(h, ch)
	}
}

func (e *Ext) accumulateOne(h HA, c Charger) {
	if c.EnergyTotalID == "" {
		// Firmware sin contador fiable: la energía sale de integrar la
		// potencia, que sí es una medida real mientras carga.
		e.accumulateFromPower(h, c, time.Now())
		return
	}
	totalPtr := divOpt(entityNumOrUndefined(h, c.EnergyTotalID), c.EnergyDivisor)
	if totalPtr == nil {
		return
	}
	total := *totalPtr

	e.counterMu.Lock()
	defer e.counterMu.Unlock()

	saved := e.readCounterBase(c.Key)
	if saved == nil {
		// Primera vez o kv perdido: nueva base sin sumar.
		e.writeCounterBase(c.Key, total)
		return
	}
	if saved.Total > total {
		base, ok := e.dropConfirmed(c.Key, total)
		if !ok {
			return
		}
		e.writeCounterBase(c.Key, base)
		saved = &counterBase{Date: todayStr(), Total: base}
	} else {
		delete(e.counterLow, c.Key)
	}

	since := saved.Date
	if total > saved.Total {
		if !e.fillGap(h, c, saved.Date) {
			return
		}
		if b := e.readCounterBase(c.Key); b != nil {
			saved = b
		}
	}

	delta := total - saved.Total
	if delta > 0 && delta <= chargerGlitchKwh {
		rawPower := entityNumOrUndefined(h, c.PowerID)
		var powerKw *float64
		if rawPower != nil {
			v := *rawPower
			if c.PowerUnit == UnitW {
				v = v / 1000
			}
			powerKw = &v
		}
		share, ok := PVShareNow(h, e.Inst, powerKw, c)
		kwh := round3(delta)
		var err error
		if e.gapUncovered(c.Key, since) {
			// Algún día parado sigue vacío: si el relleno lo escribe más tarde,
			// esta energía tiene que salir de hoy.
			var pv *float64
			if ok {
				v := round3(delta * share)
				pv = &v
			}
			err = e.addProvisional(c.Key, since, saved.Total, kwh, pv)
		} else if ok {
			err = e.DB.AddChargerKwh(todayStr(), c.Key, kwh, round3(delta*share))
		} else {
			// Sin balance no se inventa un reparto: la energía se acumula igual y
			// la FV de ese tramo queda sin dato.
			err = e.DB.AddChargerKwhUnknownPV(todayStr(), c.Key, kwh)
		}
		if err != nil {
			log.Printf("[extensions] addChargerKwh %s: %v", c.Key, err)
		}
	} else if delta > chargerGlitchKwh {
		log.Printf("[extensions] cargador %s: salto anomalo %v kWh, ignorado", c.Key, delta)
	}

	if delta != 0 {
		e.writeCounterBase(c.Key, total)
	}
}

type ChargerHistoryRow struct {
	Date  string   `json:"date"`
	Kwh   *float64 `json:"kwh"`
	PvKwh *float64 `json:"pvKwh"`
}

// ChargerHistory devuelve histórico diario y estima la fracción solar cuando
// falta. Sin producción y consumo del día no hay con qué estimarla: queda nil.
func (e *Ext) ChargerHistory(from, to, key string) ([]ChargerHistoryRow, error) {
	if key == "" {
		key = "main"
	}
	rows, err := e.DB.ChargerHistoryRange(from, to, key)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return []ChargerHistoryRow{}, nil
	}

	daily, err := e.DB.ProductionConsumptionRange(from, to)
	if err != nil {
		return nil, err
	}

	c := e.Store.Get()
	inHouse := true
	if ch := GetChargerByKey(c, key); ch != nil {
		inHouse = ch.ChargerInHouseMeters
	}

	out := make([]ChargerHistoryRow, 0, len(rows))
	for _, r := range rows {
		kwh := r.Kwh
		pv := r.PvKwh
		if d, ok := daily[r.Date]; ok && kwh != nil && *kwh > 0 && pv == nil {
			other := d[1] // consumption
			if inHouse {
				other -= *kwh
			}
			if other < 0 {
				other = 0
			}
			val := math.Max(0, math.Min(*kwh, d[0]-other))
			pv = &val
		}
		out = append(out, ChargerHistoryRow{Date: r.Date, Kwh: kwh, PvKwh: pv})
	}
	return out, nil
}
