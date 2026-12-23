package solar

import (
	"testing"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/ha"
	"helios-server/internal/install"
)

// productionOnlyStats builds n consecutive days of inverter production ending
// the day before today, with no consumption, grid or battery source at all.
// That is the shape of the real installation in #354: the panels were metered
// from the start and the rest of the sensors arrived much later, so the days in
// between have production and nothing else, and before #340 that nothing was
// written as zero.
func productionOnlyStats(n int) (ha.Stats, []string) {
	rows := make([]ha.StatsRow, 0, n+1)
	dates := make([]string, 0, n)
	acc := 0.0
	// One extra day at the front: the first day of an accumulator has no
	// baseline and the reconstruction discards it (#316).
	for i := n; i >= 0; i-- {
		d := time.Now().AddDate(0, 0, -i-1)
		day := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.Local)
		v := acc
		rows = append(rows, dayRow(day.Format(time.RFC3339), &v, nil))
		if i < n {
			dates = append(dates, day.Format("2006-01-02"))
		}
		acc += 10
	}
	return ha.Stats{"sensor.energia_solis_diaria_um": rows}, dates
}

// storeAsBeforeTheFix writes the rows the old writer would have written: the
// production it measured, and a zero for every source that did not exist.
func storeAsBeforeTheFix(t *testing.T, d *db.DB, dates []string) {
	t.Helper()
	zero := 0.0
	for _, date := range dates {
		prod := 10.0
		if err := d.UpsertDaily(db.DailyRow{
			Date:                 date,
			ProductionKwh:        &prod,
			ConsumptionKwh:       &zero,
			GridImportKwh:        &zero,
			GridExportKwh:        &zero,
			BatteryChargedKwh:    &zero,
			BatteryDischargedKwh: &zero,
			SolisKwh:             &prod,
		}); err != nil {
			t.Fatalf("sembrando %s: %v", date, err)
		}
	}
}

func TestRepairHistoryZerosNullsOnlyTheWrittenOnes(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)
	f := newCounting()
	stats, dates := productionOnlyStats(40)
	f.stats = stats
	storeAsBeforeTheFix(t, d, dates)

	rep, err := s.RepairHistoryZeros(f)
	if err != nil {
		t.Fatalf("reparación: %v", err)
	}
	if rep.Aborted {
		t.Fatalf("no debería abortar con el histórico reproducido: %s", rep.Reason)
	}
	if rep.Rows != len(dates) {
		t.Fatalf("corregidos %d días de %d: %s", rep.Rows, len(dates), rep)
	}

	row, err := d.DailyRowByDate(dates[len(dates)/2])
	if err != nil || row == nil {
		t.Fatalf("fila del medio: %v", err)
	}
	// Lo que no tenía fuente pasa a NULL.
	for name, v := range map[string]*float64{
		"consumption_kwh":        row.ConsumptionKwh,
		"grid_import_kwh":        row.GridImportKwh,
		"grid_export_kwh":        row.GridExportKwh,
		"battery_charged_kwh":    row.BatteryChargedKwh,
		"battery_discharged_kwh": row.BatteryDischargedKwh,
	} {
		if v != nil {
			t.Errorf("%s = %v, debería ser NULL: nunca hubo contador", name, *v)
		}
	}
	// Y lo que sí se midió sigue ahí: una reparación que se lleve por delante
	// la producción es peor que el bug.
	if row.ProductionKwh == nil || *row.ProductionKwh != 10 {
		t.Fatalf("production_kwh = %v, la medida tiene que quedarse", row.ProductionKwh)
	}
}

func TestRepairHistoryZerosKeepsAMeasuredZero(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)
	f := newCounting()
	stats, dates := productionOnlyStats(40)

	// Un contador de vertido que SÍ existe y que marca cero: el día estuvo
	// nublado y de verdad no se vertió nada. En disco es un cero idéntico al
	// que escribía el código viejo, y la diferencia solo se ve recalculando.
	exportRows := make([]ha.StatsRow, 0, len(dates)+1)
	for i := len(dates); i >= 0; i-- {
		day := time.Now().AddDate(0, 0, -i-1)
		day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.Local)
		v := 0.0 // acumulado plano: delta cero todos los días
		exportRows = append(exportRows, dayRow(day.Format(time.RFC3339), &v, nil))
	}
	stats["sensor.energia_red_exportada_solis"] = exportRows
	f.stats = stats
	storeAsBeforeTheFix(t, d, dates)

	rep, err := s.RepairHistoryZeros(f)
	if err != nil {
		t.Fatalf("reparación: %v", err)
	}
	if rep.Aborted {
		t.Fatalf("no debería abortar: %s", rep.Reason)
	}
	row, err := d.DailyRowByDate(dates[len(dates)/2])
	if err != nil || row == nil {
		t.Fatalf("fila: %v", err)
	}
	if row.GridExportKwh == nil {
		t.Fatal("grid_export_kwh pasó a NULL: ese cero lo midió un contador que existe")
	}
	if *row.GridExportKwh != 0 {
		t.Fatalf("grid_export_kwh = %v, era un cero medido", *row.GridExportKwh)
	}
	if rep.Columns["grid_export_kwh"] != 0 {
		t.Errorf("la reparación tocó grid_export_kwh en %d días", rep.Columns["grid_export_kwh"])
	}
	// El consumo de ese día, en cambio, SÍ se vacía. Este test decía lo
	// contrario ("con vertido medido el consumo es derivable") y esa era
	// exactamente la trampa de #368: la importación y la batería están
	// configuradas y no tienen estadística, así que el balance tiene huecos, y
	// leerlos como 0 daba "consumo = producción" y convertía el cero viejo en
	// una discrepancia intocable. Con el balance incompleto no hay fuente, y el
	// cero escrito por falta de ella es lo que la reparación existe para quitar.
	if row.ConsumptionKwh != nil {
		t.Errorf("consumption_kwh = %v: con importación y batería sin datos el balance no da consumo", *row.ConsumptionKwh)
	}
	if rep.Columns["consumption_kwh"] == 0 {
		t.Error("la reparación tenía que vaciar el consumo de los días con balance incompleto")
	}
}

func TestRepairHistoryZerosNeverLosesAMeasurement(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)
	f := newCounting()
	stats, dates := productionOnlyStats(40)
	f.stats = stats
	storeAsBeforeTheFix(t, d, dates)

	// Un día con consumo medido de verdad en disco y sin fuente en la
	// reconstrucción: las estadísticas de ese sensor ya no están en HA. Perder
	// la medida sería peor que conservar la duda.
	victim := dates[3]
	row, _ := d.DailyRowByDate(victim)
	v := 12.5
	row.ConsumptionKwh = &v
	if err := d.UpsertDaily(*row); err != nil {
		t.Fatalf("sembrando la medida: %v", err)
	}

	if _, err := s.RepairHistoryZeros(f); err != nil {
		t.Fatalf("reparación: %v", err)
	}
	after, _ := d.DailyRowByDate(victim)
	if after.ConsumptionKwh == nil || *after.ConsumptionKwh != 12.5 {
		t.Fatalf("consumption_kwh = %v, era una medida de 12,5 kWh", after.ConsumptionKwh)
	}
}

func TestRepairHistoryZerosAbortsWhenTheHistoryIsNotReproduced(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)
	f := newCounting()
	stats, dates := productionOnlyStats(40)
	storeAsBeforeTheFix(t, d, dates)

	// Las estadísticas ya no cubren el histórico: la reconstrucción devuelve
	// otra producción. Si en ese estado se hiciera caso a sus silencios, se
	// vaciarían columnas que sí están medidas.
	rows := stats["sensor.energia_solis_diaria_um"]
	for i := range rows {
		v := 0.0
		rows[i].Sum = &v
	}
	f.stats = stats

	rep, err := s.RepairHistoryZeros(f)
	if err != nil {
		t.Fatalf("reparación: %v", err)
	}
	if !rep.Aborted {
		t.Fatalf("tenía que abortar: %s", rep)
	}
	row, _ := d.DailyRowByDate(dates[len(dates)/2])
	if row.ConsumptionKwh == nil {
		t.Fatal("abortó y aun así escribió: no debe tocar nada")
	}
}

// The shape measured on the real installation: Home Assistant's statistics
// start when each sensor was created, so they reach part of the history and not
// the rest. The repair has to fix the days it can prove and keep its hands off
// the others, instead of refusing the whole job because the global agreement is
// below a floor.
func TestRepairHistoryZerosOnlyTouchesTheDaysItCanProve(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)
	f := newCounting()
	stats, dates := productionOnlyStats(40)
	f.stats = stats
	storeAsBeforeTheFix(t, d, dates)

	// The oldest ten days carry a production the statistics no longer
	// reproduce, which is what a purged retention looks like from here.
	beyond := dates[:10]
	within := dates[10:]
	for _, date := range beyond {
		other := 99.0
		zero := 0.0
		if err := d.UpsertDaily(db.DailyRow{
			Date: date, ProductionKwh: &other, ConsumptionKwh: &zero,
			GridImportKwh: &zero, SolisKwh: &other,
		}); err != nil {
			t.Fatalf("sembrando %s: %v", date, err)
		}
	}

	rep, err := s.RepairHistoryZeros(f)
	if err != nil {
		t.Fatalf("reparación: %v", err)
	}
	if rep.Aborted {
		t.Fatalf("no tenía que abortar, hay %d días demostrados: %s", rep.Agreed, rep)
	}
	if rep.Unverified != len(beyond) {
		t.Fatalf("días sin verificar = %d, esperados %d: %s", rep.Unverified, len(beyond), rep)
	}
	for _, date := range beyond {
		row, err := d.DailyRowByDate(date)
		if err != nil || row == nil {
			t.Fatalf("leyendo %s: %v", date, err)
		}
		if row.ConsumptionKwh == nil {
			t.Fatalf("%s: vació una columna que no podía demostrar", date)
		}
		if row.ProductionKwh == nil || *row.ProductionKwh != 99.0 {
			t.Fatalf("%s: tocó una medida que no coincidía en vez de dejarla", date)
		}
	}
	for _, date := range within {
		row, err := d.DailyRowByDate(date)
		if err != nil || row == nil {
			t.Fatalf("leyendo %s: %v", date, err)
		}
		if row.ConsumptionKwh != nil {
			t.Fatalf("%s: las estadísticas llegan a este día y el cero sigue ahí", date)
		}
		if row.ProductionKwh == nil {
			t.Fatalf("%s: perdió la producción medida", date)
		}
	}
}

func TestRepairHistoryZerosNeedsEnoughToCompare(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)
	f := newCounting()
	// Tres días reproducidos de tres son un 100 % que no significa nada.
	stats, dates := productionOnlyStats(3)
	f.stats = stats
	storeAsBeforeTheFix(t, d, dates)

	rep, err := s.RepairHistoryZeros(f)
	if err != nil {
		t.Fatalf("reparación: %v", err)
	}
	if !rep.Aborted {
		t.Fatalf("con %d días no hay con qué contrastar: %s", rep.Checked, rep)
	}
	row, _ := d.DailyRowByDate(dates[1])
	if row.ConsumptionKwh == nil {
		t.Fatal("abortó y aun así escribió")
	}
}

func TestMaybeRepairHistoryZerosRunsOnce(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)
	f := newCounting()
	stats, dates := productionOnlyStats(40)
	f.stats = stats
	storeAsBeforeTheFix(t, d, dates)

	ran, rep, err := s.MaybeRepairHistoryZeros(f, "1.11.0")
	if err != nil {
		t.Fatalf("primera pasada: %v", err)
	}
	if !ran || rep.Rows == 0 {
		t.Fatalf("la primera pasada tenía que corregir: ran=%v %s", ran, rep)
	}

	// Vuelve a sembrar ceros: si la marca no funcionase, la segunda pasada los
	// corregiría otra vez y el arranque pagaría la consulta a HA cada vez.
	storeAsBeforeTheFix(t, d, dates)
	ran2, rep2, err := s.MaybeRepairHistoryZeros(f, "1.11.0")
	if err != nil {
		t.Fatalf("segunda pasada: %v", err)
	}
	if ran2 || rep2.Rows != 0 {
		t.Fatalf("la segunda pasada tenía que ser un no-op: ran=%v %s", ran2, rep2)
	}
	row, _ := d.DailyRowByDate(dates[len(dates)/2])
	if row.ConsumptionKwh == nil {
		t.Fatal("la segunda pasada escribió")
	}
}

// An installation that ran the first pass (#358) kept the zeros of the days
// whose balance was incomplete, because the recomputation of the time derived a
// consumption for them (#368). The mark of that first pass must not stop the
// corrected one from running.
func TestTheRepairRunsAgainWhereTheFirstPassAlreadyRan(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)
	f := newCounting()
	stats, dates := productionOnlyStats(40)
	f.stats = stats
	storeAsBeforeTheFix(t, d, dates)
	if err := d.KVSet("history:zeros-repaired", "1.11.0"); err != nil {
		t.Fatalf("marca de la primera pasada: %v", err)
	}

	ran, rep, err := s.MaybeRepairHistoryZeros(f, "1.11.1")
	if err != nil {
		t.Fatalf("reparación: %v", err)
	}
	if !ran || rep.Columns["consumption_kwh"] == 0 {
		t.Fatalf("con la marca vieja tenía que volver a pasar y vaciar el consumo: ran=%v %s", ran, rep)
	}
}

func TestNullDailyColumnsRefusesAnythingElse(t *testing.T) {
	d := testDB(t)
	prod := 5.0
	if err := d.UpsertDaily(db.DailyRow{Date: "2026-03-01", ProductionKwh: &prod}); err != nil {
		t.Fatalf("semilla: %v", err)
	}
	if err := d.NullDailyColumns("2026-03-01", []string{"date"}); err == nil {
		t.Fatal("aceptó una columna fuera de la lista blanca")
	}
	if err := d.NullDailyColumns("2026-03-01", []string{"production_kwh; DROP TABLE daily"}); err == nil {
		t.Fatal("aceptó una columna con SQL dentro")
	}
	row, err := d.DailyRowByDate("2026-03-01")
	if err != nil || row == nil || row.ProductionKwh == nil {
		t.Fatalf("la fila tenía que quedar intacta: %v %v", err, row)
	}
}
