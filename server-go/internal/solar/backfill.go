package solar

import (
	"encoding/json"
	"log"
	"math"
	"sort"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/ha"
	"helios-server/internal/install"
)

// dateKey formatea una fecha como YYYY-MM-DD en hora local.
func dateKey(t time.Time) string {
	return t.In(time.Local).Format("2006-01-02")
}

// gapBetween devuelve los días intermedios sin fila entre dos claves.
func gapBetween(prevKey, key string) int {
	if prevKey == "" || prevKey >= key {
		return 0
	}
	a, err1 := time.ParseInLocation("2006-01-02", prevKey, time.Local)
	b, err2 := time.ParseInLocation("2006-01-02", key, time.Local)
	if err1 != nil || err2 != nil {
		return 0
	}
	days := int(math.Round(b.Sub(a).Hours() / 24))
	return days - 1
}

// BackfillHistory reconstruye la tabla daily desde las statistics diarias de HAOS.
// Devuelve el número de filas escritas.
// BackfillHistory recalcula todo el histórico diario desde 2024-01-01.
func (s *Solar) BackfillHistory(haReader HAReader) (int, error) {
	return s.backfillHistoryFrom(haReader, time.Date(2024, 1, 1, 0, 0, 0, 0, time.Local))
}

// ConsolidateDaily rellena los días que falten en `daily` desde el último
// consolidado (idempotente: el upsert reescribe los mismos valores). El
// servicio no tenía ningún job que escribiera la tabla, así que solo se llenaba
// con el backfill inicial y el histórico se quedaba parado en esa fecha (bug
// real: 22 y 23 de octubre salían como "sin datos").
func (s *Solar) ConsolidateDaily(haReader HAReader) (int, error) {
	empty, err := s.DB.DailyEmpty()
	if err != nil {
		return 0, err
	}
	if empty {
		return s.BackfillHistory(haReader)
	}
	last, err := s.DB.MaxDailyDate()
	if err != nil || last == "" {
		return 0, err
	}
	d, err := time.ParseInLocation("2006-01-02", last, time.Local)
	if err != nil {
		return 0, err
	}
	// Dos días de margen: el reparto de huecos necesita contexto y el upsert
	// es idempotente.
	start := d.AddDate(0, 0, -2)
	return s.backfillHistoryFrom(haReader, start)
}

func (s *Solar) backfillHistoryFrom(haReader HAReader, start time.Time) (int, error) {
	rows, err := s.computeDailyRows(haReader, start)
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		if err := s.DB.UpsertDaily(row); err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}

// computeDailyRows is the whole reconstruction with the writing left out, so
// the same arithmetic can be compared against what is already stored instead of
// overwriting it. That is what the zero repair needs: the rows written before
// #340 cannot be told apart from measured zeros by looking at the database
// alone, only by recomputing them from the source (#354).
func (s *Solar) computeDailyRows(haReader HAReader, start time.Time) ([]db.DailyRow, error) {
	t := s.Store.Get()

	now := time.Now()
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).AddDate(0, 0, 1)
	queryStart := start.AddDate(0, 0, -2)

	srcs, mapping := s.Store.DeepSourceDailyKeys()

	idSet := map[string]struct{}{}
	for _, src := range srcs {
		for _, id := range src.IDs {
			idSet[id] = struct{}{}
		}
	}
	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	stats, err := haReader.StatisticsDuringPeriod(
		queryStart.Format(time.RFC3339), end.Format(time.RFC3339),
		ids, "day", []string{"state", "sum"},
	)
	if err != nil {
		return nil, err
	}

	minKey := dateKey(start)
	today := TodayStr()

	// Días a descartar al escribir (issue #316). noBaseline: el primer día de un
	// contador acumulativo no tiene fila anterior con la que hacer la diferencia,
	// así que su total de por vida aterrizaría entero como energía de ese día.
	// implausible: un día cuya producción supera el tope del inversor no es un
	// día real (fuga del acumulado o glitch), así que se descarta en vez de
	// recortarse y propagarse a las ventanas.
	noBaseline := map[string]struct{}{}
	implausible := map[string]struct{}{}

	// byDate: fecha -> columna -> valor (se queda con el máximo entre fuentes).
	byDate := map[string]map[string]float64{}
	ensure := func(key string) map[string]float64 {
		if byDate[key] == nil {
			byDate[key] = map[string]float64{}
		}
		return byDate[key]
	}

	for field, src := range srcs {
		perIDDaily := map[string]map[string]float64{}

		for _, id := range src.IDs {
			rows := make([]ha.StatsRow, 0)
			for _, r := range stats[id] {
				var v *float64
				if src.Acc == install.AccSum {
					v = r.Sum
				} else {
					v = r.State
				}
				if v != nil {
					rows = append(rows, r)
				}
			}
			// Orden cronológico (el original no ordenaba; HA ya entrega ordenado).
			sort.SliceStable(rows, func(i, j int) bool { return rows[i].Start.Before(rows[j].Start.Time) })

			// Un contador que se pone a cero cada día ya trae la energía del día:
			// restarle la de ayer guardaba la diferencia entre dos días (#483).
			resetsDaily := false
			if src.Acc != install.AccSum {
				resetsDaily = counterResetsDaily(rows)
				s.dailyCounters.Store(id, resetsDaily)
			}

			daily := map[string]float64{}
			prev := 0.0
			prevKey := ""
			var prevSum *float64

			for _, r := range rows {
				key := rowDayKey(r.Start.Time)
				var raw float64
				if src.Acc == install.AccSum {
					if r.Sum != nil {
						raw = *r.Sum
					}
				} else if r.State != nil {
					raw = *r.State
				}

				if key == today {
					prev = raw
					prevKey = key
					continue
				}

				if src.Acc == install.AccSum {
					value := math.Max(0, raw-prev)
					prev = raw
					prevKey = key
					if key < minKey {
						continue
					}
					daily[key] = value
					continue
				}

				// Contador diario: ni línea base ni reparto. Vale lo que subió la
				// suma de HA, porque si se pone a cero justo antes de medianoche
				// el día acaba en 0; sin la víspera, el valor con el que acaba.
				if resetsDaily {
					value := raw
					if r.Sum != nil && prevSum != nil && gapBetween(prevKey, key) == 0 {
						value = *r.Sum - *prevSum
					}
					prevSum, prevKey = r.Sum, key
					if key >= minKey {
						daily[key] = math.Max(0, value)
					}
					continue
				}

				// acc 'state': acumulador creciente con reparto de huecos.
				if prevKey == "" {
					// Primera fila de este contador acumulativo: no hay valor
					// previo con el que hacer la diferencia, así que el acumulado
					// entero caería como energía de este día. Un día sin línea
					// base es un día sin datos (issue #316): se guarda la
					// referencia y el día queda fuera de la tabla diaria.
					prev = raw
					prevKey = key
					noBaseline[key] = struct{}{}
					continue
				}
				outKey := mapping[field]
				var glitch float64
				if outKey != "" {
					for _, inv := range t.Inverters {
						if inv.Key == outKey {
							glitch = inv.GlitchOffsets[key]
							break
						}
					}
				}
				delta := math.Max(0, raw-prev-glitch)
				gapDays := gapBetween(prevKey, key)
				if prevKey != "" && gapDays > 0 {
					share := delta / float64(gapDays+1)
					anchor, err := time.ParseInLocation("2006-01-02", key, time.Local)
					if err == nil {
						for d := 1; d <= gapDays; d++ {
							gk := dateKey(anchor.AddDate(0, 0, -d))
							if gk >= minKey && gk != today {
								if share > daily[gk] {
									daily[gk] = share
								}
							}
						}
					}
					delta = share
				}
				prev = raw
				prevKey = key
				if key < minKey {
					continue
				}
				if delta > daily[key] {
					daily[key] = delta
				}
			}
			perIDDaily[id] = daily
		}

		allKeys := map[string]struct{}{}
		for _, daily := range perIDDaily {
			for k := range daily {
				allKeys[k] = struct{}{}
			}
		}

		outKey := mapping[field]
		if outKey == "" {
			outKey = field
		}

		for key := range allKeys {
			if src.RequireAll {
				all := true
				for _, daily := range perIDDaily {
					if _, ok := daily[key]; !ok {
						all = false
						break
					}
				}
				if !all {
					continue
				}
			}

			value := 0.0
			for _, daily := range perIDDaily {
				value += daily[key]
			}
			if src.Cap > 0 && value > src.Cap {
				if isInvField(field) {
					// Una producción por encima del tope del inversor no es un
					// día real: es el acumulado colándose (issue #316) o un
					// glitch. Se descarta el día entero en vez de recortarlo y
					// propagar una cifra falsa a las ventanas de 7 y 30 días.
					log.Printf("[backfill] %s: producción implausible (%.2f > %.2f kWh), día descartado",
						key, value, src.Cap)
					implausible[key] = struct{}{}
				} else {
					// Recortar un día en silencio es como falsear el histórico: si
					// pasa, que se vea en el log y se pueda subir el tope.
					log.Printf("[backfill] %s: %s recortado de %.2f a %.2f kWh por el tope configurado",
						key, field, value, src.Cap)
				}
				value = src.Cap
			}

			target := ensure(key)
			cur, exists := target[outKey]
			if !exists {
				target[outKey] = value
			} else if value > cur {
				target[outKey] = value
			}
		}
	}

	dates := make([]string, 0, len(byDate))
	for d := range byDate {
		dates = append(dates, d)
	}
	sort.Strings(dates)

	out := make([]db.DailyRow, 0, len(byDate))
	colForIndex := func(i int) string {
		switch i {
		case 0:
			return "solis"
		case 1:
			return "fox"
		default:
			return "inv" + itoa(i+1)
		}
	}

	// Solo el primer día del conjunto se descarta por falta de línea base. Un
	// contador que aparece a mitad del histórico (un inversor añadido después)
	// también estrena su primera fila ese día, y tirar un día entero con meses
	// de datos buenos detrás por eso sería peor que la enfermedad: ese contador
	// ya se queda fuera de ese día por el salto de arriba, y una producción
	// heredada que se cuele la para la guarda del tope.
	firstDate := ""
	if len(dates) > 0 {
		firstDate = dates[0]
	}
	for _, date := range dates {
		if _, skip := noBaseline[date]; skip && date == firstDate {
			log.Printf("[backfill] %s: día sin línea base previa, descartado (issue #316)", date)
			continue
		}
		if _, skip := implausible[date]; skip {
			log.Printf("[backfill] %s: producción implausible, fila descartada", date)
			continue
		}
		f := byDate[date]

		perInv := map[string]float64{}
		production := 0.0
		hasProduction := false
		for k := range srcs {
			if len(k) < 3 || k[:3] != "inv" {
				continue
			}
			col := mapping[k]
			perInv[col] = f[col]
			production += perInv[col]
			if _, ok := f[col]; ok {
				hasProduction = true
			}
		}

		// A column is present in f only when its source produced a value that
		// day: a sum accumulator always yields a delta (even 0) and a state one
		// yields its difference, so "the source read zero" leaves the column
		// present with 0 and "the source did not exist yet" leaves it out.
		// Telling the two apart is the #340 fix: the first is stored as 0 and
		// the second as NULL, not both as 0.
		_, hasConsumption := f["consumption"]
		_, hasGridImport := f["gridImport"]
		_, hasGridExport := f["gridExport"]
		_, hasBatCharge := f["batCharge"]
		_, hasBatDischarge := f["batDischarge"]
		_, hasSolis := f["solis"]
		_, hasFox := f["fox"]

		// Consumption comes from its meters or is derived from the other daily
		// counters (grid, battery). Production alone is not enough: without the
		// export it would overestimate, so a day with only production has no
		// consumption source and is stored as NULL.
		hasBalance := balanceComplete(srcs, mapping, f)
		hasConsumptionSource := hasConsumption || hasBalance

		medidores := f["consumption"]
		derived := production + f["gridImport"] - f["gridExport"] - f["batCharge"] + f["batDischarge"]
		consumptionCap := install.CapOrDefault(t.Energy.ConsumptionCap, install.DefaultCapConsumption)
		consumption := 0.0
		switch {
		case hasConsumption && hasBalance:
			// The consumption cap comes from config, like the rest of the
			// sources: it used to be hardcoded to 100 kWh/day and a house with a
			// heat pump and a car blows past that without anything unusual.
			consumption = math.Min(consumptionCap, math.Max(medidores, derived))
		case hasConsumption:
			// The meters are a measurement; a balance with holes is not, and
			// taking the larger of the two would let the hole win (#368).
			consumption = math.Min(consumptionCap, medidores)
		case hasBalance:
			// No meters but a derivable balance (grid and battery known): the
			// consumption is derived instead of thrown away (the #298 bug).
			consumption = math.Min(consumptionCap, math.Max(0, derived))
		}

		invertersKwh := map[string]float64{}
		for i, inv := range t.Inverters {
			invertersKwh[inv.Key] = Round2(perInv[colForIndex(i)])
		}
		invJSON := db.InvertersJSON(invertersKwh)

		row := db.DailyRow{
			Date:                 date,
			ProductionKwh:        nilUnless(hasProduction, Round2(production)),
			ConsumptionKwh:       nilUnless(hasConsumptionSource, Round2(consumption)),
			GridImportKwh:        nilUnless(hasGridImport, Round2(f["gridImport"])),
			GridExportKwh:        nilUnless(hasGridExport, Round2(f["gridExport"])),
			BatteryChargedKwh:    nilUnless(hasBatCharge, Round2(f["batCharge"])),
			BatteryDischargedKwh: nilUnless(hasBatDischarge, Round2(f["batDischarge"])),
			SolisKwh:             nilUnless(hasSolis, Round2(perInv["solis"])),
			FoxKwh:               nilUnless(hasFox, Round2(f["fox"])),
			InvertersKwh:         invJSON,
		}
		out = append(out, row)
	}

	return out, nil
}

// MaybeBackfill lanza el backfill solo si daily está vacío.
func (s *Solar) MaybeBackfill(haReader HAReader) (ran bool, rows int, err error) {
	empty, err := s.DB.DailyEmpty()
	if err != nil {
		return false, 0, err
	}
	if !empty {
		return false, 0, nil
	}
	n, err := s.BackfillHistory(haReader)
	if err != nil {
		return false, 0, err
	}
	return true, n, nil
}

// daySeriesSettle es el margen tras la medianoche para dar por cerrada la curva
// de un día: HA publica los últimos buckets con retraso.
const daySeriesSettle = time.Hour

// daySeriesClosed dice si la curva guardada se escribió con el día ya cerrado.
// Las que se guardan al mirar el día en curso acaban en la última visita.
func daySeriesClosed(row *db.DaySeriesRow, day time.Time) bool {
	return row.UpdatedAt >= day.AddDate(0, 0, 1).Add(daySeriesSettle).UnixMilli()
}

// BackfillDaySeries rellena day_series para los días con datos disponibles y
// completa las curvas que se guardaron con el día a medias.
// backup es opcional (stats de un HAOS antiguo).
func (s *Solar) BackfillDaySeries(haReader HAReader, backup ha.Stats) (ran bool, rows int) {
	firstDaily, err := s.DB.MinDailyDate()
	if err != nil || firstDaily == "" {
		return false, 0
	}

	now := time.Now()
	haosFloor := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).AddDate(0, 0, -15)

	cursor, err := time.ParseInLocation("2006-01-02", firstDaily, time.Local)
	if err != nil {
		return false, 0
	}
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).AddDate(0, 0, 1)

	for _, key := range eachDayKey(cursor, end) {
		keyDate, err := time.ParseInLocation("2006-01-02", key, time.Local)
		if err != nil {
			continue
		}

		fromBackup := len(sliceStatsByDay(backup, key)) > 0
		if !fromBackup && keyDate.Before(haosFloor) {
			continue
		}
		stored, err := s.DB.GetDaySeriesRow(key)
		if err != nil || (stored != nil && daySeriesClosed(stored, keyDate)) {
			continue
		}

		var points []DayPoint
		estimated := false
		source := "haos"

		if fromBackup {
			res := s.BuildDaySeries(sliceStatsByDay(backup, key), key, nil)
			points = res.Points
			estimated = res.Estimated
			source = "backup"
		}
		if len(points) == 0 {
			res, err := s.getDaySeriesUncached(haReader, key)
			if err != nil {
				continue
			}
			points = res.Points
			estimated = res.Estimated
			source = "haos"
		}
		if len(points) == 0 {
			continue
		}

		raw, err := json.Marshal(points)
		if err != nil {
			continue
		}
		// HA borra el detalle de 5 minutos a los pocos días: si devuelve menos de
		// lo que ya hay, se conserva lo guardado y no se vuelve a pedir.
		if stored != nil {
			var old []DayPoint
			if json.Unmarshal([]byte(stored.PointsJSON), &old) == nil && len(old) > len(points) {
				raw, estimated, source = []byte(stored.PointsJSON), stored.Estimated == 1, stored.Source
			}
		}
		if err := s.DB.UpsertDaySeries(key, string(raw), estimated, source, time.Now().UnixMilli()); err != nil {
			continue
		}
		ran = true
		rows++
	}
	return ran, rows
}

// counterResetsDaily dice si las filas diarias son de un contador que vuelve a
// cero cada noche. La suma de HA ya descuenta los reinicios, y un acumulado de
// por vida siempre vale más de lo que sube en un día: si acaba el día en esa
// subida o por debajo, es que empezó en cero. Manda la mayoría de los días con
// energía, para que un glitch suelto no decida.
func counterResetsDaily(rows []ha.StatsRow) bool {
	total, hits := 0, 0
	for i := 1; i < len(rows); i++ {
		prev, cur := rows[i-1], rows[i]
		if prev.Sum == nil || cur.Sum == nil || cur.State == nil {
			continue
		}
		delta := *cur.Sum - *prev.Sum
		if delta < 0.1 {
			continue
		}
		total++
		if *cur.State <= delta+math.Max(0.05, 0.02*delta) {
			hits++
		}
	}
	return hits*2 > total
}

// rowDayKey extrae la fecha (local) del start de una fila de statistics.
func rowDayKey(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return dateKey(t)
}

// isInvField informa si una clave de fuente corresponde a un inversor (producción).
func isInvField(field string) bool {
	return len(field) >= 3 && field[:3] == "inv"
}

func fptr(v float64) *float64 { return &v }

// nilUnless returns the value when the metric had a source and nil when it did
// not. It distinguishes "the source read zero" (0) from "there was no source"
// (NULL, #340).
func nilUnless(ok bool, v float64) *float64 {
	if !ok {
		return nil
	}
	return fptr(v)
}

// balanceTerms are the daily counters that enter the derived consumption,
// besides the inverters.
var balanceTerms = []string{"gridImport", "gridExport", "batCharge", "batDischarge"}

// balanceComplete says whether a day's energy balance can stand for its
// consumption: production that day, at least one balance counter configured,
// and every configured balance counter present that day.
//
// A term that is not configured is a real 0 (no battery, nothing charged) and
// keeps #298 working. A term that is configured and has no statistic that day
// is not a 0, it is an unknown: reading it as 0 turned "battery charge 0, grid
// unknown" into "consumption = production" and stored it as measured (#368).
//
// Inverters only need production to exist, not every one of them: production
// is the sum of the inverters present everywhere in the app, and an inverter
// installed later was a real 0 before it existed, not a hole.
func balanceComplete(srcs install.DeepSources, mapping map[string]string, f map[string]float64) bool {
	configured := 0
	for _, k := range balanceTerms {
		if _, ok := srcs[k]; !ok {
			continue
		}
		configured++
		if _, ok := f[k]; !ok {
			return false
		}
	}
	if configured == 0 {
		return false
	}
	for k := range srcs {
		if !isInvField(k) {
			continue
		}
		col := mapping[k]
		if col == "" {
			col = k
		}
		if _, ok := f[col]; ok {
			return true
		}
	}
	return false
}
