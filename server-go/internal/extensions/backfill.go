package extensions

import (
	"log"
	"math"
	"sort"
	"time"

	"helios-server/internal/ha"
	"helios-server/internal/install"
)

// DailyDeltasFromHistory: incrementos positivos por día de un contador creciente.
// Un reset (bajada) no suma ni resta; los saltos > glitch se ignoran.
func DailyDeltasFromHistory(rows []HistoryPoint, divisor int) map[string]float64 {
	perDay := map[string]float64{}
	prevKey := ""
	prevV := 0.0

	div := float64(divisor)
	if div == 0 {
		div = 1
	}
	// Bajada reciente: valor previo, cuándo empezó y lo sumado desde entonces.
	dropping := false
	var dropFrom, dropAdded float64
	var dropAt time.Time

	for _, r := range rows {
		v := parseFloatStrict(r.State)
		if v == nil {
			continue
		}
		key := r.lastChangedDay()
		if key == "" {
			continue
		}
		if key != prevKey {
			prevKey = key
			prevV = *v
			dropping = false
			if _, ok := perDay[key]; !ok {
				perDay[key] = 0
			}
			continue
		}
		at, _ := r.changedAt()
		if dropping && at.Sub(dropAt) >= chargerResetWindow {
			dropping = false
		}
		if dropping && *v >= dropFrom {
			// Era una lectura suelta, no un reset: se sigue desde antes de bajar.
			perDay[key] = round3(perDay[key] - dropAdded)
			prevV = dropFrom
			dropping = false
		} else if !dropping && *v < prevV {
			dropping, dropFrom, dropAdded, dropAt = true, prevV, 0, at
		}
		diff := (*v - prevV) / div
		if diff > 0 {
			if diff <= chargerGlitchKwh {
				perDay[key] = round3(perDay[key] + diff)
				dropAdded += diff
			} else {
				log.Printf("[extensions] cargador: salto anomalo %v kWh ignorado en backfill", diff)
			}
		}
		prevV = *v
	}
	return perDay
}

// HistoryPoint normaliza una fila de historial con su fecha de cambio.
type HistoryPoint struct {
	State       string
	LastChanged string
}

func (p HistoryPoint) changedAt() (time.Time, error) {
	t, err := time.Parse(time.RFC3339, p.LastChanged)
	if err != nil {
		return time.Parse("2006-01-02T15:04:05", p.LastChanged)
	}
	return t, nil
}

func (p HistoryPoint) lastChangedDay() string {
	t, err := p.changedAt()
	if err != nil {
		return ""
	}
	return t.In(time.Local).Format("2006-01-02")
}

func toHistoryPoints(rows []ha.HistoryRow) []HistoryPoint {
	out := make([]HistoryPoint, 0, len(rows))
	for _, r := range rows {
		out = append(out, HistoryPoint{State: r.State, LastChanged: r.LastChanged})
	}
	return out
}

// ChargerPVFromCurves integra min(cargador, max(0, producción - resto casa))
// sobre buckets de 5 min. Devuelve kWh por día. El resto de casa sale del
// contador de consumo del balance (el mismo que consolida los días y que integra
// la serie de 5 minutos), no de las pinzas, que no cubren la casa. Los buckets
// sin balance no se reparten: el día queda sin dato de FV en vez de con una
// cifra calculada sobre una base falsa.
func (e *Ext) ChargerPVFromCurves(h HA, startTime, endTime string, c Charger) map[string]float64 {
	t := e.Inst.Get()

	startParsed, err := time.Parse(time.RFC3339, startTime)
	if err != nil {
		return map[string]float64{}
	}
	endParsed, err := time.Parse(time.RFC3339, endTime)
	if err != nil {
		return map[string]float64{}
	}

	consID := t.Energy.ConsumptionID
	idSet := map[string]struct{}{}
	for _, inv := range t.Inverters {
		if inv.PowerID != "" {
			idSet[inv.PowerID] = struct{}{}
		}
	}
	if consID != "" {
		idSet[consID] = struct{}{}
	}
	if len(idSet) == 0 {
		return map[string]float64{}
	}
	statIDs := make([]string, 0, len(idSet))
	for id := range idSet {
		statIDs = append(statIDs, id)
	}
	sort.Strings(statIDs)

	// Un bucket más atrás para que el primero tenga su lectura previa del
	// contador y pueda dar delta.
	queryStart := startParsed.Add(-5 * time.Minute)
	stats, err := h.StatisticsDuringPeriod(queryStart.Format(time.RFC3339), endTime, statIDs, "5minute", []string{"mean", "sum"})
	if err != nil {
		return map[string]float64{}
	}

	// bucketStartMs -> mean, por sensor. El contador del balance se guarda por
	// separado con su sum acumulado.
	bySensor := map[string]map[int64]float64{}
	sums := map[int64]float64{}
	for id, rows := range stats {
		m := map[int64]float64{}
		for _, r := range rows {
			ts := r.Start.Time
			if r.Mean != nil {
				m[ts.UnixMilli()] = *r.Mean
			}
			if id == consID && r.Sum != nil {
				sums[ts.UnixMilli()] = *r.Sum
			}
		}
		if len(m) > 0 {
			bySensor[id] = m
		}
	}
	if len(bySensor) == 0 || len(sums) == 0 {
		return map[string]float64{}
	}

	// Escalón de potencia del cargador desde historial REST.
	// unavailable/unknown = 0 kW (nunca hold-last: fabrica cargas fantasma).
	type step struct {
		t  int64
		kw float64
	}
	var steps []step
	if c.PowerID != "" {
		rows, err := h.HistoryDuringPeriod(startTime, endTime, c.PowerID)
		if err == nil {
			for _, r := range rows {
				v := parseFloatStrict(r.State)
				kw := 0.0
				if v != nil {
					if c.PowerUnit == UnitW {
						kw = *v / 1000
					} else {
						kw = *v
					}
				}
				ts, err := time.Parse(time.RFC3339, r.LastChanged)
				if err != nil {
					continue
				}
				steps = append(steps, step{t: ts.UnixMilli(), kw: kw})
			}
			sort.SliceStable(steps, func(i, j int) bool { return steps[i].t < steps[j].t })
		}
	}
	if len(steps) == 0 {
		return map[string]float64{}
	}
	chgAt := func(ms int64) float64 {
		v := 0.0
		for _, st := range steps {
			if st.t > ms {
				break
			}
			v = st.kw
		}
		return v
	}

	bucket := int64(5 * 60 * 1000)
	bucketHours := float64(bucket) / 3600000.0

	// houseKwh da la energía de la casa en el bucket desde el contador del
	// balance. Un contador que retrocede (reset) no aporta delta.
	houseKwh := func(ms int64) (float64, bool) {
		cur, ok := sums[ms]
		if !ok {
			return 0, false
		}
		prev, ok := sums[ms-bucket]
		if !ok {
			return 0, false
		}
		d := cur - prev
		if d < 0 {
			return 0, false
		}
		return d, true
	}

	pvByDay := map[string]float64{}

	startMs := ((startParsed.UnixMilli() + bucket - 1) / bucket) * bucket
	endMs := endParsed.UnixMilli()
	if now := time.Now().UnixMilli(); now < endMs {
		endMs = now
	}

	for ms := startMs; ms < endMs; ms += bucket {
		k := chgAt(ms)
		if !(k > 0.05) {
			continue
		}
		prod := 0.0
		for _, inv := range t.Inverters {
			if v, ok := bySensor[inv.PowerID][ms]; ok {
				if inv.PowerUnit == install.UnitW {
					prod += v / 1000
				} else {
					prod += v
				}
			}
		}
		kwh, ok := houseKwh(ms)
		if !ok {
			continue
		}
		// El balance es de casa entera y siempre incluye el cargador.
		other := kwh/bucketHours - k
		if other < 0 {
			other = 0
		}
		solar := math.Min(k, math.Max(0, prod-other)) * bucketHours
		if solar <= 0 {
			continue
		}
		key := time.UnixMilli(ms).In(time.Local).Format("2006-01-02")
		pvByDay[key] = round3(pvByDay[key] + solar)
	}
	return pvByDay
}

// BackfillOneCharger rellena días a NULL desde el recorder. Devuelve días escritos.
func (e *Ext) BackfillOneCharger(h HA, c Charger) int {
	if c.EnergyTotalID == "" {
		return 0
	}
	e.counterMu.Lock()
	defer e.counterMu.Unlock()
	n, err := e.backfillCounter(h, c)
	if err != nil {
		log.Printf("[extensions] cargador %s: backfill: %v", c.Key, err)
	}
	return n
}

// backfillCounter hace el relleno; requiere counterMu.
func (e *Ext) backfillCounter(h HA, c Charger) (int, error) {
	today := todayStr()
	from := time.Now().AddDate(0, 0, -chargerHistoryDays)
	fromKey := from.In(time.Local).Format("2006-01-02")

	missing, err := e.DB.MissingChargerDays(fromKey, today, c.Key)
	if err != nil {
		return 0, err
	}

	startTime := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.Local).Format(time.RFC3339)
	endTime := time.Now().Format(time.RFC3339)

	rows, err := h.HistoryDuringPeriod(startTime, endTime, c.EnergyTotalID)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}

	perDay := DailyDeltasFromHistory(toHistoryPoints(rows), c.EnergyDivisor)

	needCurves := false
	for _, date := range missing {
		if v, ok := perDay[date]; ok && v > 0 {
			needCurves = true
			break
		}
	}
	pvByDay := map[string]float64{}
	if needCurves {
		pvByDay = e.ChargerPVFromCurves(h, startTime, endTime, c)
	}

	firstRowKey := ""
	for _, r := range rows {
		if parseFloatStrict(r.State) != nil {
			hp := HistoryPoint{State: r.State, LastChanged: r.LastChanged}
			firstRowKey = hp.lastChangedDay()
			break
		}
	}

	lastOfDay := lastCounterOfDay(rows, c)
	n := 0
	written := map[string]float64{}
	for _, date := range missing {
		if v, ok := perDay[date]; ok {
			var pv *float64
			if p, ok := pvByDay[date]; ok {
				pv = &p
			}
			if err := e.writeBackfilledDay(c.Key, date, v, pv, lastOfDay[date]); err == nil {
				n++
				written[date] = v
			}
		} else if firstRowKey != "" && date >= firstRowKey {
			// Día dentro de la ventana sin estados: contador estático -> 0.
			if err := e.DB.SetChargerKwhIfNull(date, c.Key, 0, nil); err == nil {
				n++
				written[date] = 0
			}
		}
	}

	e.advanceCounterBase(rows, c, written)
	return n, nil
}

// lastCounterOfDay devuelve la última lectura del contador de cada día, en kWh.
func lastCounterOfDay(rows []ha.HistoryRow, c Charger) map[string]float64 {
	div := float64(c.EnergyDivisor)
	if div == 0 {
		div = 1
	}
	out := map[string]float64{}
	for _, r := range rows {
		if v := parseFloatStrict(r.State); v != nil {
			out[HistoryPoint{State: r.State, LastChanged: r.LastChanged}.lastChangedDay()] = *v / div
		}
	}
	return out
}

// advanceCounterBase deja la base detrás de la energía que el relleno acaba de
// escribir, para que el acumulador no la sume otra vez. Sin base previa la
// siembra con la primera lectura de hoy, o con la última si hoy ya se escribió.
func (e *Ext) advanceCounterBase(rows []ha.HistoryRow, c Charger, written map[string]float64) {
	div := float64(c.EnergyDivisor)
	if div == 0 {
		div = 1
	}
	today := todayStr()
	firstToday, last := (*float64)(nil), (*float64)(nil)
	lastOfDay := lastCounterOfDay(rows, c)
	for _, r := range rows {
		v := parseFloatStrict(r.State)
		if v == nil {
			continue
		}
		total := *v / div
		day := HistoryPoint{State: r.State, LastChanged: r.LastChanged}.lastChangedDay()
		if day == today && firstToday == nil {
			firstToday = &total
		}
		last = &total
	}
	if last == nil {
		return
	}

	_, todayWritten := written[today]
	base := e.readCounterBase(c.Key)
	if base == nil {
		if todayWritten {
			e.writeCounterBase(c.Key, *last)
		} else if firstToday != nil {
			e.writeCounterBase(c.Key, *firstToday)
			log.Printf("[extensions] cargador %s: hoy via acumulador (base sembrada)", c.Key)
		}
		return
	}

	// La base queda en el último día escrito, no en hoy: los que sigan sin
	// escribir hasta ayer todavía tienen que pasar por fillGap.
	total, until := base.Total, base.Date
	for day, kwh := range written {
		until = max(until, day)
		if day > base.Date {
			total += kwh
		} else if day == base.Date {
			// La base se tomó durante ese día: solo cuenta lo posterior.
			total += math.Max(0, math.Min(kwh, lastOfDay[day]-base.Total))
		}
	}
	if total = math.Min(total, *last); total > base.Total {
		e.writeCounterBaseAt(c.Key, until, total)
	}
}

// BackfillChargerHistory ejecuta el backfill de todos los cargadores activos.
func (e *Ext) BackfillChargerHistory(h HA) int {
	c := e.Store.Get()
	if !ChargerActive(c) {
		return 0
	}
	n := 0
	now := time.Now()
	for _, ch := range c.CarCharger.Chargers {
		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[extensions] cargador %s: backfill fallo: %v", ch.Key, r)
				}
			}()
			if ch.EnergyTotalID == "" {
				n += e.BackfillChargerPower(h, ch, now)
				return
			}
			n += e.BackfillOneCharger(h, ch)
		}()
	}
	return n
}
