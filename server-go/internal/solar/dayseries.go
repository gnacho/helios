package solar

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/ha"
	"helios-server/internal/install"
)

type DayPoint struct {
	T            int                `json:"t"`
	Label        string             `json:"label"`
	Solis        float64            `json:"solis"`
	Fox          float64            `json:"fox"`
	Inverters    map[string]float64 `json:"inverters"`
	Production   float64            `json:"production"`
	Consumption  float64            `json:"consumption"`
	BatteryPower float64            `json:"batteryPower"`
	Soc          float64            `json:"soc"`
	Grid         *float64           `json:"grid"`
}

type DaySeries struct {
	Points    []DayPoint `json:"points"`
	Estimated bool       `json:"estimated"`
}

const (
	bucketHours   = 5.0 / 60.0
	bucketMinutes = 5
	// kwPerBucket convierte el kWh de un bucket de 5 minutos a kW.
	kwPerBucket = 60.0 / bucketMinutes
	// maxSpreadBuckets acota cuántos buckets planos puede explicar un solo
	// incremento del contador: una hora. Ver spreadCounterDeltas.
	maxSpreadBuckets = 12
)

// BuildDaySeries replica buildDaySeries() de solar.ts.
// stats: {sensorId: [{start, mean, sum}]} con buckets de 5 minutos. El consumo y
// la red salen de la suma acumulada de los contadores de energía (mismo criterio
// que los días consolidados) y las pinzas quedan como respaldo y detalle.
func (s *Solar) BuildDaySeries(stats ha.Stats, dateStr string, liveTargets map[string]float64) DaySeries {
	return s.buildDaySeries(stats, dateStr, liveTargets, nil)
}

// buildDaySeries es BuildDaySeries con autoW: sensores de potencia cuya unidad
// configurada está vacía y que Home Assistant publica en vatios (#425).
func (s *Solar) buildDaySeries(stats ha.Stats, dateStr string, liveTargets map[string]float64, autoW map[string]bool) DaySeries {
	t := s.Store.Get()

	// isW dice si el sensor viene en vatios: manda la unidad configurada y, si
	// está vacía, la que resolvió Home Assistant para esta lectura.
	isW := func(id string, unit install.PowerUnit) bool {
		switch unit {
		case install.UnitW:
			return true
		case install.UnitKW:
			return false
		}
		return autoW[id]
	}

	// Índice minuto-del-día -> valores por sensor.
	buckets := map[int]map[string]float64{}
	ids := make([]string, 0)
	for _, inv := range t.Inverters {
		if inv.PowerID != "" {
			ids = append(ids, inv.PowerID)
		}
		if inv.BackupPowerID != "" {
			ids = append(ids, inv.BackupPowerID)
		}
	}
	ids = append(ids, t.Consumption.PowerIDs...)
	bats := t.BatteryList()
	for _, b := range bats {
		if !b.Enabled {
			continue
		}
		if b.PowerID != "" {
			ids = append(ids, b.PowerID)
		}
		if b.SocID != "" {
			ids = append(ids, b.SocID)
		}
	}

	for _, id := range ids {
		for _, row := range stats[id] {
			if row.Mean == nil {
				continue
			}
			min, ok := bucketMinute(row.Start.Time)
			if !ok {
				continue
			}
			if buckets[min] == nil {
				buckets[min] = map[string]float64{}
			}
			buckets[min][id] = *row.Mean
		}
	}

	minutes := make([]int, 0, len(buckets))
	for m := range buckets {
		minutes = append(minutes, m)
	}
	sort.Ints(minutes)

	// Contadores del balance: el consumo y la red salen de su suma acumulada,
	// con el mismo criterio que la consolidación diaria. Las pinzas quedan como
	// detalle por circuito y solo se usan si el contador no da un bucket válido.
	e := s.Store.EnergyEntities()
	// Las lecturas van por minuto absoluto: el día que se atrasa la hora hay dos
	// 02:00, y por minuto local la segunda se restaría de la 01:55 y metería una
	// hora entera de energía en un solo bucket.
	sums := map[string]map[int]float64{}
	localMin := map[int]int{}
	for _, id := range []string{e.Consumption, e.GridImport, e.GridExport} {
		if id == "" {
			continue
		}
		for _, row := range stats[id] {
			if row.Sum == nil {
				continue
			}
			m, ok := bucketMinute(row.Start.Time)
			if !ok {
				continue
			}
			if sums[id] == nil {
				sums[id] = map[int]float64{}
			}
			abs := int(row.Start.Time.Unix() / 60)
			localMin[abs] = m
			sums[id][abs] = *row.Sum
		}
	}

	deltas := make(map[string]map[int]float64, len(sums))
	for id, rows := range sums {
		byAbs := spreadCounterDeltas(rows)
		// La hora repetida se queda con su segunda pasada, como las potencias.
		last := make(map[int]int, len(byAbs))
		deltas[id] = make(map[int]float64, len(byAbs))
		for abs, d := range byAbs {
			m := localMin[abs]
			if prev, ok := last[m]; ok && prev > abs {
				continue
			}
			last[m] = abs
			deltas[id][m] = d
		}
	}

	// counterDelta devuelve el kWh que le toca al bucket. Un bucket sin lectura
	// anterior, o detrás de un reset del contador, no tiene delta: ok=false.
	counterDelta := func(id string, min int) (float64, bool) {
		d, ok := deltas[id][min]
		return d, ok
	}

	consMeterIDs := t.Consumption.PowerIDs

	points := make([]DayPoint, 0, len(minutes))
	measuredGrid := make([]bool, 0, len(minutes))
	prevSocs := make([]*float64, len(bats))
	batSigns := make([]float64, len(bats))
	for i, bat := range bats {
		batSigns[i] = batterySign(bat, minutes, buckets, isW(bat.PowerID, bat.PowerUnit))
	}
	backupIdx := map[string][]int{}
	consGapIdx := make([]int, 0)

	for pointIdx, min := range minutes {
		b := buckets[min]
		production := 0.0
		perInv := make(map[string]float64, len(t.Inverters))

		for _, inv := range t.Inverters {
			kw := 0.0
			if raw, ok := b[inv.PowerID]; ok && inv.PowerID != "" {
				kw = raw
				if isW(inv.PowerID, inv.PowerUnit) {
					kw = raw / 1000
				}
			} else if inv.BackupPowerID != "" {
				if backRaw, ok := b[inv.BackupPowerID]; ok {
					kw = backRaw
					unit := inv.BackupPowerUnit
					if unit == "" {
						unit = install.UnitKW
					}
					if unit == install.UnitW {
						kw = backRaw / 1000
					}
					backupIdx[inv.Key] = append(backupIdx[inv.Key], pointIdx)
				}
			}
			if kw < 0.02 {
				kw = 0
			}
			perInv[inv.Key] = kw
			production += kw
		}

		// Consumo del bucket: contador del balance si lo hay, si no la suma de
		// las pinzas.
		consumption := 0.0
		consFromCounters := false
		if d, ok := counterDelta(e.Consumption, min); ok {
			consumption = d * kwPerBucket
			consFromCounters = true
		} else {
			for _, id := range consMeterIDs {
				if v, ok := b[id]; ok {
					if isW(id, t.Consumption.PowerUnit) {
						consumption += v / 1000
					} else {
						consumption += v
					}
				}
			}
		}

		// Red del bucket: contadores de importación y exportación.
		gridFromCounters := false
		grid := 0.0
		switch {
		case e.GridImport != "" && e.GridExport != "":
			imp, okImp := counterDelta(e.GridImport, min)
			exp, okExp := counterDelta(e.GridExport, min)
			if okImp && okExp {
				grid, gridFromCounters = (imp-exp)*kwPerBucket, true
			}
		case e.GridImport != "":
			if imp, ok := counterDelta(e.GridImport, min); ok {
				grid, gridFromCounters = imp*kwPerBucket, true
			}
		case e.GridExport != "":
			if exp, ok := counterDelta(e.GridExport, min); ok {
				grid, gridFromCounters = -exp*kwPerBucket, true
			}
		}

		// Hueco de consumo: el bucket existe pero ningún medidor tiene fila.
		consGap := false
		if !consFromCounters && len(consMeterIDs) > 0 {
			consGap = true
			for _, id := range consMeterIDs {
				if _, ok := b[id]; ok {
					consGap = false
					break
				}
			}
		}
		if consGap {
			consGapIdx = append(consGapIdx, pointIdx)
		}

		batteryPower, soc := batteryBucket(bats, b, prevSocs, batSigns, autoW)

		var gridPtr *float64
		measured := gridFromCounters
		if measured {
			v := Round3(grid)
			gridPtr = &v
		} else {
			derivedGrid := consumption - production + batteryPower
			if math.Abs(derivedGrid) < 0.03 {
				derivedGrid = 0
			}
			consMissing := false
			if !consFromCounters {
				for _, id := range consMeterIDs {
					if _, ok := b[id]; !ok {
						consMissing = true
						break
					}
				}
			}
			batMissing := false
			for _, bat := range bats {
				if bat.Enabled && bat.PowerID != "" {
					if _, ok := b[bat.PowerID]; !ok {
						batMissing = true
						break
					}
				}
			}
			if !consMissing && !batMissing {
				v := Round3(derivedGrid)
				gridPtr = &v
			}
		}

		inv0, inv1 := 0.0, 0.0
		if len(t.Inverters) > 0 {
			inv0 = perInv[t.Inverters[0].Key]
		}
		if len(t.Inverters) > 1 {
			inv1 = perInv[t.Inverters[1].Key]
		}

		roundedInv := make(map[string]float64, len(perInv))
		for k, v := range perInv {
			roundedInv[k] = Round3(v)
		}

		points = append(points, DayPoint{
			T:            min,
			Label:        fmt.Sprintf("%02d:%02d", min/60, min%60),
			Solis:        Round3(inv0),
			Fox:          Round3(inv1),
			Inverters:    roundedInv,
			Production:   Round3(production),
			Consumption:  Round3(consumption),
			BatteryPower: Round3(batteryPower),
			Soc:          Round1(soc),
			Grid:         gridPtr,
		})
		measuredGrid = append(measuredGrid, measured)
	}

	// setGrid recalcula el grid derivado de un punto (consumo - producción +
	// batería) salvo que venga medido por los contadores del balance.
	setGrid := func(i int) {
		if i < len(measuredGrid) && measuredGrid[i] {
			return
		}
		p := &points[i]
		grid := p.Consumption - p.Production + p.BatteryPower
		if math.Abs(grid) < 0.03 {
			grid = 0
		}
		v := Round3(grid)
		p.Grid = &v
	}

	dayKey := dateStr
	if dayKey == "" {
		dayKey = TodayStr()
	}

	estimated := false

	// ---- Pasada 1: escalado del tramo rellenado por respaldo ----
	if len(backupIdx) > 0 && len(points) > 0 {
		estimated = true
		var row *db.DailyRow
		if s.DB != nil {
			row, _ = s.DB.DailyRowByDate(dayKey)
		}

		for invIdx, inv := range t.Inverters {
			idxs := backupIdx[inv.Key]
			if len(idxs) == 0 {
				continue
			}
			target := 0.0
			if v, ok := liveTargets[inv.Key]; ok && v > 0 {
				target = v
			}
			if target <= 0 && row != nil {
				if row.InvertersKwh != nil && *row.InvertersKwh != "" {
					var ik map[string]float64
					if err := json.Unmarshal([]byte(*row.InvertersKwh), &ik); err == nil {
						target = ik[inv.Key]
					}
				}
				if target <= 0 {
					switch invIdx {
					case 0:
						if row.SolisKwh != nil {
							target = *row.SolisKwh
						}
					case 1:
						if row.FoxKwh != nil {
							target = *row.FoxKwh
						}
					}
				}
			}
			if target <= 0 {
				continue
			}

			idxSet := make(map[int]struct{}, len(idxs))
			for _, i := range idxs {
				idxSet[i] = struct{}{}
			}

			sumReal, sumBackup := 0.0, 0.0
			for i, p := range points {
				kw := p.Inverters[inv.Key]
				if _, ok := idxSet[i]; ok {
					sumBackup += kw
				} else {
					sumReal += kw
				}
			}
			sumReal *= bucketHours
			sumBackup *= bucketHours
			if sumBackup <= 0 {
				continue
			}
			gap := target - (sumReal + sumBackup)
			if gap < 0.05 {
				continue
			}
			factor := (target - sumReal) / sumBackup

			compat := ""
			if invIdx == 0 {
				compat = "solis"
			} else if invIdx == 1 {
				compat = "fox"
			}

			for _, i := range idxs {
				p := &points[i]
				v := p.Inverters[inv.Key] * factor
				p.Inverters[inv.Key] = Round3(v)
				if compat == "solis" {
					p.Solis = p.Inverters[inv.Key]
				} else if compat == "fox" {
					p.Fox = p.Inverters[inv.Key]
				}
				prod := 0.0
				for _, x := range t.Inverters {
					prod += p.Inverters[x.Key]
				}
				p.Production = Round3(prod)
				setGrid(i)
			}
		}
	}

	// ---- Pasada 2: relleno del hueco de consumo con la forma de ayer ----
	if s.DB != nil && len(consGapIdx) > 0 && len(points) > 0 {
		consTarget := 0.0
		if rowC, _ := s.DB.DailyRowByDate(dayKey); rowC != nil && rowC.ConsumptionKwh != nil {
			if *rowC.ConsumptionKwh > 0 {
				consTarget = *rowC.ConsumptionKwh
			}
		}

		day, err := time.ParseInLocation("2006-01-02", dayKey, time.Local)
		if err == nil {
			prevKey := day.AddDate(0, 0, -1).Format("2006-01-02")
			if prevRow, _ := s.DB.GetDaySeriesRow(prevKey); prevRow != nil {
				var prevPts []DayPoint
				if err := json.Unmarshal([]byte(prevRow.PointsJSON), &prevPts); err == nil {
					prevByT := make(map[int]float64, len(prevPts))
					for _, p := range prevPts {
						prevByT[p.T] = p.Consumption
					}
					gapSet := make(map[int]struct{}, len(consGapIdx))
					for _, i := range consGapIdx {
						gapSet[i] = struct{}{}
					}

					var factor *float64
					if consTarget > 0 {
						realSum, patSum := 0.0, 0.0
						for i, p := range points {
							if _, ok := gapSet[i]; ok {
								patSum += prevByT[p.T]
							} else {
								realSum += p.Consumption
							}
						}
						realSum *= bucketHours
						patSum *= bucketHours
						deficit := consTarget - realSum
						if patSum > 0.01 && deficit > 0.05 {
							f := deficit / patSum
							factor = &f
						}
					}
					f := 1.0
					if factor != nil && *factor > 0 {
						f = *factor
					}

					for _, i := range consGapIdx {
						p := &points[i]
						pat, ok := prevByT[p.T]
						if !ok {
							continue
						}
						p.Consumption = Round3(pat * f)
						setGrid(i)
					}
					estimated = true
				}
			}
		}
	}

	// ---- Pasada 3: heurística Solis sin statistics → escalar desde Fox ----
	if s.DB != nil && len(points) > 0 && len(t.Inverters) >= 2 {
		inv0Key := t.Inverters[0].Key
		inv1Key := t.Inverters[1].Key

		sumInv := func(key string) float64 {
			total := 0.0
			for _, p := range points {
				total += p.Inverters[key] * bucketHours
			}
			return total
		}

		sum0 := sumInv(inv0Key)
		sum1 := sumInv(inv1Key)

		if sum0 < 0.5 && sum1 > 1 {
			if row, _ := s.DB.DailyRowByDate(dayKey); row != nil {
				solis := 0.0
				if row.SolisKwh != nil {
					solis = *row.SolisKwh
				}
				if solis > 1 && sum1 > 1 {
					ratio := solis / sum1
					for i := range points {
						p := &points[i]
						p.Inverters[inv0Key] = Round3(p.Inverters[inv1Key] * ratio)
						p.Solis = p.Inverters[inv0Key]
						p.Production = Round3(p.Inverters[inv0Key] + p.Inverters[inv1Key])
						setGrid(i)
					}
					estimated = true
				}
			}
		}
	}

	return DaySeries{Points: points, Estimated: estimated}
}

// bucketMinute convierte el inicio del bucket a minuto del día en hora LOCAL
// (equivalente a Date.getHours()/getMinutes() en el original).
func bucketMinute(t time.Time) (int, bool) {
	if t.IsZero() {
		return 0, false
	}
	local := t.Local()
	return local.Hour()*60 + local.Minute(), true
}

// batteryMinKw es la potencia por debajo de la cual la batería está en reposo.
const batteryMinKw = 0.01

// batterySign dice cómo leer el sensor de potencia de una batería a partir de
// las lecturas del día: 0 si solo da la magnitud, 1 si es positivo al cargar y
// -1 si es positivo al descargar. Un sensor que baja de cero lleva signo, y el
// sentido sale de comparar esas lecturas con lo que hace el SOC.
func batterySign(bat install.BatteryConfig, minutes []int, buckets map[int]map[string]float64, watts bool) float64 {
	signed := false
	corr := 0.0
	var prevSoc *float64
	for _, m := range minutes {
		v, okP := buckets[m][bat.PowerID]
		if watts {
			v /= 1000
		}
		if okP && v < -batteryMinKw {
			signed = true
		}
		soc, okS := buckets[m][bat.SocID]
		if !okS || soc <= 0 {
			continue
		}
		if okP && prevSoc != nil {
			corr += v * (soc - *prevSoc)
		}
		prevSoc = &soc
	}
	switch {
	case !signed:
		return 0
	case corr < 0:
		return -1
	default:
		return 1
	}
}

// batteryBucket calcula la potencia agregada del bucket (positiva = carga) y el
// SOC agregado de todas las baterías habilitadas. Si el sensor lleva signo
// (signs[i], ver batterySign) se respeta; si no, cada batería lo deriva de su
// propio delta de SOC frente a prevSocs[i], que se actualiza in place.
// El SOC agregado sale ponderado por capacidad; si ninguna declara capacidad,
// media aritmética.
func batteryBucket(bats []install.BatteryConfig, b map[string]float64, prevSocs []*float64, signs []float64, autoW map[string]bool) (batteryPower, soc float64) {
	socNum, socWeight, socSum, socCount := 0.0, 0.0, 0.0, 0
	for i, bat := range bats {
		if !bat.Enabled {
			continue
		}
		var batMag, socPrev float64
		if v, ok := b[bat.PowerID]; ok {
			batMag = v
			if bat.PowerUnit == install.UnitW || autoW[bat.PowerID] {
				batMag = v / 1000
			}
		}
		if v, ok := b[bat.SocID]; ok {
			socPrev = v
		}
		if i < len(signs) && signs[i] != 0 {
			if math.Abs(batMag) > batteryMinKw {
				batteryPower += signs[i] * batMag
			}
		} else if i < len(prevSocs) && prevSocs[i] != nil && batMag > batteryMinKw {
			socDelta := socPrev - *prevSocs[i]
			if socDelta > 0.02 {
				batteryPower += batMag
			} else if socDelta < -0.02 {
				batteryPower -= batMag
			}
		}
		if i < len(prevSocs) && socPrev > 0 {
			v := socPrev
			prevSocs[i] = &v
		}
		if socPrev > 0 {
			socSum += socPrev
			socCount++
			socNum += socPrev * bat.CapacityKwh
			socWeight += bat.CapacityKwh
		}
	}
	if socCount > 0 {
		if socWeight > 0 {
			soc = socNum / socWeight
		} else {
			soc = socSum / float64(socCount)
		}
	}
	return batteryPower, soc
}

// spreadCounterDeltas convierte las lecturas acumuladas de un contador en el
// kWh que le corresponde a cada bucket.
//
// Un contador con resolución gruesa (pasos de 0,1 kWh) solo avanza cada varios
// buckets. Atribuyendo el escalón entero al bucket donde salta, la serie de 5
// minutos pintaba un pico de 1,2 kW rodeado de ceros mientras la potencia real
// de la casa era de 0,2 kW (#275). Aquí el incremento se reparte entre el
// bucket del salto y la racha de buckets inmediatamente anteriores que no
// movieron el contador: la energía del día no cambia y la curva deja de
// inventar picos.
//
// Con un contador fino, que avanza en cada bucket, no hay racha que repartir y
// el resultado es exactamente el delta de siempre.
//
// El reparto se acota a maxSpreadBuckets: una racha plana más larga que eso ya
// no es un contador grueso contando despacio, es un flujo que de verdad estuvo
// parado (la red no exporta de noche), y repartir hacia atrás inventaría
// energía donde no la hubo. En ese caso el incremento se queda en su bucket,
// que es además lo que pasa físicamente cuando algo arranca tras horas parado.
//
// Un bucket sin lectura anterior, o el que sigue a un retroceso del contador
// (reset), no aparece en el mapa: no hay delta que se pueda afirmar, y quien
// pregunta debe caer a su otra fuente.
func spreadCounterDeltas(rows map[int]float64) map[int]float64 {
	if len(rows) == 0 {
		return nil
	}
	mins := make([]int, 0, len(rows))
	for m := range rows {
		mins = append(mins, m)
	}
	sort.Ints(mins)

	out := make(map[int]float64, len(rows))
	// pending son buckets válidos que no movieron el contador, a la espera del
	// salto que los explique.
	pending := make([]int, 0, 8)
	for _, m := range mins {
		prev, ok := rows[m-bucketMinutes]
		if !ok {
			pending = pending[:0]
			continue
		}
		d := rows[m] - prev
		if d < 0 {
			pending = pending[:0]
			continue
		}
		if d == 0 {
			out[m] = 0
			pending = append(pending, m)
			continue
		}
		if len(pending) > maxSpreadBuckets {
			out[m] = d
			pending = pending[:0]
			continue
		}
		share := d / float64(len(pending)+1)
		for _, p := range pending {
			out[p] = share
		}
		out[m] = share
		pending = pending[:0]
	}
	return out
}
