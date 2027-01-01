package solar

import (
	"encoding/json"
	"math"
	"path/filepath"
	"testing"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/ha"
	"helios-server/internal/install"
)

func testDB(t *testing.T) *db.DB {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "helios.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func statsRow(minute int, mean float64) ha.StatsRow {
	// Bucket en hora local para que bucketMinute devuelva el minuto esperado.
	base := time.Date(2026, 10, 22, minute/60, minute%60, 0, 0, time.Local)
	m := mean
	return ha.StatsRow{Start: ha.FlexTime{Time: base}, Mean: &m}
}

func mkStats(m map[string][]ha.StatsRow) ha.Stats { return ha.Stats(m) }

func statsSumRow(minute int, sum float64) ha.StatsRow {
	// Igual que statsRow pero con la suma acumulada de un contador de energía.
	base := time.Date(2026, 10, 22, minute/60, minute%60, 0, 0, time.Local)
	v := sum
	return ha.StatsRow{Start: ha.FlexTime{Time: base}, Sum: &v}
}

// Caso real del 28-Oct-2026: las pinzas suman 407 W mientras el balance da
// 3115 W. La serie sale de los contadores de energía, con el mismo criterio que
// los días ya consolidados.
func TestBuildDaySeriesConsumptionAndGridFromCounters(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)

	// Un bucket de 5 minutos: 0.259 kWh de consumo (3.108 kW) y 0.06 kWh
	// importados de red (0.72 kW). Exportación plana.
	stats := mkStats(map[string][]ha.StatsRow{
		"sensor.solis_potencia_actual":       {statsRow(720, 2.0)},
		"sensor.almacen_pinza_power_b":       {statsRow(720, 900)},
		"sensor.medidor_respaldo_power":      {statsRow(720, 394)},
		"sensor.vivienda_medidor_power":      {statsRow(720, 0)},
		"sensor.almacen_pinza_power_a":       {statsRow(720, 12.8)},
		"sensor.solis_bateria_potencia":      {statsRow(720, 0.385)},
		"sensor.solis_bateria_soc":           {statsRow(720, 55)},
		"sensor.consumo_total_diario":        {statsSumRow(715, 100), statsSumRow(720, 100.259)},
		"sensor.energia_red_importada_solis": {statsSumRow(715, 50), statsSumRow(720, 50.06)},
		"sensor.energia_red_exportada_solis": {statsSumRow(715, 10), statsSumRow(720, 10)},
	})

	res := s.BuildDaySeries(stats, "2026-10-22", nil)
	if len(res.Points) != 1 {
		t.Fatalf("points = %d", len(res.Points))
	}
	p := res.Points[0]
	if p.Consumption < 3.1 || p.Consumption > 3.11 {
		t.Fatalf("consumption = %v (esperado ~3.108 del balance, no 0.407 de las pinzas)", p.Consumption)
	}
	if p.Grid == nil {
		t.Fatal("grid debería calcularse desde los contadores")
	}
	if *p.Grid < 0.71 || *p.Grid > 0.73 {
		t.Fatalf("grid = %v (esperado ~0.72 importado)", *p.Grid)
	}
	// La integral del día recupera los kWh de los contadores, que son los que
	// cuadran con Home Assistant.
	if got := p.Consumption * bucketHours; got < 0.258 || got > 0.26 {
		t.Fatalf("consumo integrado = %v kWh (esperado 0.259 del contador)", got)
	}
	if got := *p.Grid * bucketHours; got < 0.059 || got > 0.061 {
		t.Fatalf("red integrada = %v kWh (esperado 0.06 importados)", got)
	}
}

// Un contador que retrocede (reset a medianoche) no puede dar consumo negativo:
// ese bucket vuelve a la suma de pinzas.
func TestBuildDaySeriesCounterResetFallsBack(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)

	stats := mkStats(map[string][]ha.StatsRow{
		"sensor.solis_potencia_actual":       {statsRow(720, 2.0)},
		"sensor.almacen_pinza_power_b":       {statsRow(720, 900)},
		"sensor.medidor_respaldo_power":      {statsRow(720, 394)},
		"sensor.vivienda_medidor_power":      {statsRow(720, 0)},
		"sensor.almacen_pinza_power_a":       {statsRow(720, 12.8)},
		"sensor.solis_bateria_potencia":      {statsRow(720, 0.385)},
		"sensor.solis_bateria_soc":           {statsRow(720, 55)},
		"sensor.consumo_total_diario":        {statsSumRow(715, 100), statsSumRow(720, 40)},
		"sensor.energia_red_importada_solis": {statsSumRow(715, 50), statsSumRow(720, 50)},
		"sensor.energia_red_exportada_solis": {statsSumRow(715, 10), statsSumRow(720, 10)},
	})

	res := s.BuildDaySeries(stats, "2026-10-22", nil)
	if len(res.Points) != 1 {
		t.Fatalf("points = %d", len(res.Points))
	}
	if got := res.Points[0].Consumption; got != 0.407 {
		t.Fatalf("consumption = %v (esperado 0.407, respaldo de pinzas)", got)
	}
}

func TestBuildDaySeriesBasic(t *testing.T) {
	d := testDB(t)
	store := install.NewStore()
	s := New(store, d)

	stats := mkStats(map[string][]ha.StatsRow{
		"sensor.solis_potencia_actual":  {statsRow(720, 2.0)},
		"sensor.almacen_pinza_power_b":  {statsRow(720, 1000)}, // W
		"sensor.medidor_respaldo_power": {statsRow(720, 200)},
		"sensor.vivienda_medidor_power": {statsRow(720, 300)},
		"sensor.almacen_pinza_power_a":  {statsRow(720, 100)},
		"sensor.solis_bateria_potencia": {statsRow(720, 0)},
		"sensor.solis_bateria_soc":      {statsRow(720, 60)},
	})

	res := s.BuildDaySeries(stats, "2026-10-22", nil)

	if len(res.Points) != 1 {
		t.Fatalf("points = %d", len(res.Points))
	}
	p := res.Points[0]
	if p.T != 720 || p.Label != "12:00" {
		t.Fatalf("t/label = %d/%q", p.T, p.Label)
	}
	if p.Solis != 2.0 {
		t.Fatalf("solis = %v", p.Solis)
	}
	if p.Fox != 1.0 {
		t.Fatalf("fox = %v (1000W -> 1kW)", p.Fox)
	}
	if p.Production != 3.0 {
		t.Fatalf("production = %v", p.Production)
	}
	if p.Consumption != 0.6 {
		t.Fatalf("consumption = %v (600W -> 0.6kW)", p.Consumption)
	}
	if p.Grid == nil {
		t.Fatal("grid debería calcularse (todos los sensores presentes)")
	}
	// grid = consumo - producción + batería = 0.6 - 3.0 + 0
	if *p.Grid != -2.4 {
		t.Fatalf("grid = %v (esperado -2.4 export)", *p.Grid)
	}
	if res.Estimated {
		t.Fatal("no debería marcarse estimated")
	}
}

func TestBuildDaySeriesMissingConsumptionGivesNullGrid(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)

	// Sin filas de los medidores de consumo → grid no fiable → null.
	stats := mkStats(map[string][]ha.StatsRow{
		"sensor.solis_potencia_actual":  {statsRow(720, 2.0)},
		"sensor.almacen_pinza_power_b":  {statsRow(720, 1000)},
		"sensor.solis_bateria_potencia": {statsRow(720, 0)},
		"sensor.solis_bateria_soc":      {statsRow(720, 60)},
	})

	res := s.BuildDaySeries(stats, "2026-10-22", nil)
	if len(res.Points) != 1 {
		t.Fatalf("points = %d", len(res.Points))
	}
	if res.Points[0].Grid != nil {
		t.Fatalf("grid debería ser null, es %v", *res.Points[0].Grid)
	}
}

func TestBuildDaySeriesBackupScaling(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)

	// El Fox (inv1) no reporta su pinza en el bucket, pero sí su respaldo en la
	// nube (0.5 kW). El día tiene 3 kWh reales de Fox → debe reescalar el tramo.
	stats := mkStats(map[string][]ha.StatsRow{
		"sensor.solis_potencia_actual":  {statsRow(720, 2.0)},
		"sensor.foxess_solar_power":     {statsRow(720, 0.5)},
		"sensor.medidor_respaldo_power": {statsRow(720, 200)},
		"sensor.vivienda_medidor_power": {statsRow(720, 300)},
		"sensor.almacen_pinza_power_a":  {statsRow(720, 100)},
		"sensor.solis_bateria_potencia": {statsRow(720, 0)},
		"sensor.solis_bateria_soc":      {statsRow(720, 60)},
	})

	if err := d.UpsertDaily(db.DailyRow{
		Date: "2026-10-22", FoxKwh: floatPtr(3.0), SolisKwh: floatPtr(2.0),
	}); err != nil {
		t.Fatalf("daily: %v", err)
	}

	res := s.BuildDaySeries(stats, "2026-10-22", nil)

	if !res.Estimated {
		t.Fatal("debería marcarse estimated (usó respaldo)")
	}
	if len(res.Points) != 1 {
		t.Fatalf("points = %d", len(res.Points))
	}
	p := res.Points[0]
	// target 3.0 kWh en un único bucket de 5 min => 3.0/(5/60) = 36 kW
	if p.Fox <= 0.5 {
		t.Fatalf("fox no se reescaló: %v", p.Fox)
	}
	// El tramo con respaldo debe integrar el total diario de Fox.
	if got := p.Fox * bucketHours; got < 2.9 || got > 3.1 {
		t.Fatalf("integración fox = %v kWh (esperado ~3.0)", got)
	}
}

func TestBuildDaySeriesConsumptionGapFilledFromPrevDay(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)

	// Día anterior con curva de consumo conocida.
	prev := []DayPoint{{T: 720, Consumption: 1.5, Production: 0, BatteryPower: 0}}
	prevJSON := mustJSON(t, prev)
	if err := d.UpsertDaySeries("2026-10-21", prevJSON, false, "live", time.Now().UnixMilli()); err != nil {
		t.Fatalf("dayseries: %v", err)
	}

	// Hoy los medidores de consumo no reportan, pero los inversores sí.
	stats := mkStats(map[string][]ha.StatsRow{
		"sensor.solis_potencia_actual":  {statsRow(720, 2.0)},
		"sensor.almacen_pinza_power_b":  {statsRow(720, 0)},
		"sensor.solis_bateria_potencia": {statsRow(720, 0)},
		"sensor.solis_bateria_soc":      {statsRow(720, 60)},
	})

	res := s.BuildDaySeries(stats, "2026-10-22", nil)

	if !res.Estimated {
		t.Fatal("debería marcarse estimated (hueco de consumo)")
	}
	if len(res.Points) != 1 {
		t.Fatalf("points = %d", len(res.Points))
	}
	if res.Points[0].Consumption != 1.5 {
		t.Fatalf("consumption = %v (esperado patrón 1.5 del día anterior)", res.Points[0].Consumption)
	}
}

func TestBuildDaySeriesSolisHeuristic(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)

	// inv0 (Solis) sin statistics; inv1 (Fox) con 1.2 kW durante 13 buckets
	// (13 * 5/60 * 1.2 = 1.3 kWh, por encima del umbral sum1 > 1).
	var foxRows, cons1, cons2, cons3, batRows, socRows []ha.StatsRow
	for i := 0; i < 13; i++ {
		min := 720 + i*5
		foxRows = append(foxRows, statsRow(min, 1200))
		cons1 = append(cons1, statsRow(min, 200))
		cons2 = append(cons2, statsRow(min, 300))
		cons3 = append(cons3, statsRow(min, 100))
		batRows = append(batRows, statsRow(min, 0))
		socRows = append(socRows, statsRow(min, 60))
	}
	stats := mkStats(map[string][]ha.StatsRow{
		"sensor.almacen_pinza_power_b":  foxRows,
		"sensor.medidor_respaldo_power": cons1,
		"sensor.vivienda_medidor_power": cons2,
		"sensor.almacen_pinza_power_a":  cons3,
		"sensor.solis_bateria_potencia": batRows,
		"sensor.solis_bateria_soc":      socRows,
	})

	if err := d.UpsertDaily(db.DailyRow{
		Date: "2026-10-22", SolisKwh: floatPtr(10.0), FoxKwh: floatPtr(3.0),
	}); err != nil {
		t.Fatalf("daily: %v", err)
	}

	res := s.BuildDaySeries(stats, "2026-10-22", nil)

	if !res.Estimated {
		t.Fatal("debería marcarse estimated (heurística Solis)")
	}
	if len(res.Points) != 13 {
		t.Fatalf("points = %d", len(res.Points))
	}
	p := res.Points[0]
	if p.Solis <= 0 {
		t.Fatalf("solis debería estimarse desde fox, es %v", p.Solis)
	}
	// ratio = 10 kWh / (13 * 5/60 * 1.2 = 1.3 kWh) ≈ 7.69 -> solis ≈ 9.23 kW
	if p.Solis < 5 {
		t.Fatalf("solis estimado demasiado bajo: %v", p.Solis)
	}
	// El total integrado de Solis debe acercarse a los 10 kWh de daily.
	sum := 0.0
	for _, pt := range res.Points {
		sum += pt.Solis * bucketHours
	}
	if sum < 9.0 || sum > 11.0 {
		t.Fatalf("integración solis = %v kWh (esperado ~10)", sum)
	}
}

func TestBuildDaySeriesBatterySign(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)

	// SOC sube entre dos buckets -> batería cargando (positivo).
	stats := mkStats(map[string][]ha.StatsRow{
		"sensor.solis_potencia_actual":  {statsRow(720, 1.0), statsRow(725, 1.0)},
		"sensor.almacen_pinza_power_b":  {statsRow(720, 0), statsRow(725, 0)},
		"sensor.medidor_respaldo_power": {statsRow(720, 200), statsRow(725, 200)},
		"sensor.vivienda_medidor_power": {statsRow(720, 300), statsRow(725, 300)},
		"sensor.almacen_pinza_power_a":  {statsRow(720, 100), statsRow(725, 100)},
		"sensor.solis_bateria_potencia": {statsRow(720, 0.5), statsRow(725, 0.5)},
		"sensor.solis_bateria_soc":      {statsRow(720, 60), statsRow(725, 62)},
	})

	res := s.BuildDaySeries(stats, "2026-10-22", nil)
	if len(res.Points) != 2 {
		t.Fatalf("points = %d", len(res.Points))
	}
	// Primer bucket: sin prevSoc -> 0
	if res.Points[0].BatteryPower != 0 {
		t.Fatalf("batería primer bucket = %v (esperado 0)", res.Points[0].BatteryPower)
	}
	// Segundo bucket: SOC subió -> +0.5
	if res.Points[1].BatteryPower != 0.5 {
		t.Fatalf("batería segundo bucket = %v (esperado +0.5 cargando)", res.Points[1].BatteryPower)
	}
}

func TestBucketMinuteParsesLocal(t *testing.T) {
	base := time.Date(2026, 10, 22, 14, 35, 0, 0, time.Local)
	min, ok := bucketMinute(base)
	if !ok {
		t.Fatal("no parseó")
	}
	if min != 14*60+35 {
		t.Fatalf("minuto = %d (esperado 875)", min)
	}
	if _, ok := bucketMinute(time.Time{}); ok {
		t.Fatal("zero time no debería ser válido")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	return string(b)
}

// Dos baterías en el mismo bucket: la potencia se suma (cada una con su signo
// según su propio delta de SOC) y el SOC sale ponderado por capacidad (#197).
func TestBatteryBucketTwoBatteries(t *testing.T) {
	bats := []install.BatteryConfig{
		{Enabled: true, PowerID: "sensor.bat1_potencia", SocID: "sensor.bat1_soc", CapacityKwh: 5},
		{Enabled: true, PowerID: "sensor.bat2_potencia", SocID: "sensor.bat2_soc", CapacityKwh: 15},
	}
	b := map[string]float64{
		"sensor.bat1_potencia": 1,
		"sensor.bat2_potencia": 2,
		"sensor.bat1_soc":      80,
		"sensor.bat2_soc":      40,
	}
	soc1, soc2 := 78.0, 38.0 // ambas suben 2 puntos -> cargando
	prevSocs := []*float64{&soc1, &soc2}

	power, soc := batteryBucket(bats, b, prevSocs, nil, nil)

	if power != 3 {
		t.Fatalf("power = %v (esperado 1+2=3 cargando)", power)
	}
	// (80*5 + 40*15) / 20 = 50
	if soc != 50 {
		t.Fatalf("soc = %v (esperado 50 ponderado por capacidad)", soc)
	}
	// prevSocs actualizados para el siguiente bucket
	if prevSocs[0] == nil || *prevSocs[0] != 80 || prevSocs[1] == nil || *prevSocs[1] != 40 {
		t.Fatalf("prevSocs = %v/%v", *prevSocs[0], *prevSocs[1])
	}
}

// Con una sola batería el bucket debe dar exactamente lo mismo que hoy.
func TestBatteryBucketSingleBatteryUnchanged(t *testing.T) {
	bats := []install.BatteryConfig{
		{Enabled: true, PowerID: "sensor.solis_bateria_potencia", SocID: "sensor.solis_bateria_soc", CapacityKwh: 5.12},
	}
	b := map[string]float64{
		"sensor.solis_bateria_potencia": 0.5,
		"sensor.solis_bateria_soc":      75,
	}
	prev := 72.0 // soc sube de 72 a 75 -> cargando
	prevSocs := []*float64{&prev}
	power, soc := batteryBucket(bats, b, prevSocs, nil, nil)

	if power != 0.5 || soc != 75 {
		t.Fatalf("power/soc = %v/%v (esperado 0.5/75)", power, soc)
	}
	if prevSocs[0] == nil || *prevSocs[0] != 75 {
		t.Fatalf("prevSocs[0] = %v (esperado 75 actualizado)", *prevSocs[0])
	}
}

// Una batería deshabilitada no aporta potencia ni SOC ni bloquea la derivación
// de red por sus IDs vacíos.
func TestBatteryBucketSkipsDisabled(t *testing.T) {
	bats := []install.BatteryConfig{
		{Enabled: false, PowerID: "sensor.off_potencia", SocID: "sensor.off_soc", CapacityKwh: 5},
		{Enabled: true, PowerID: "sensor.bat_potencia", SocID: "sensor.bat_soc", CapacityKwh: 10},
	}
	b := map[string]float64{
		"sensor.bat_potencia": 1,
		"sensor.bat_soc":      60,
	}
	prev := 65.0
	power, soc := batteryBucket(bats, b, []*float64{nil, &prev}, nil, nil)

	if power != -1 {
		t.Fatalf("power = %v (esperado -1 descargando)", power)
	}
	if soc != 60 {
		t.Fatalf("soc = %v (esperado 60 de la única enabled)", soc)
	}
}

// TestCoarseCounterNoPhantomSpike reproduce el caso de Montesol (#275): un
// contador de consumo con pasos de 0,1 kWh que solo salta cada media hora. El
// escalón entero en un bucket de 5 minutos pintaba un pico de 1,2 kW rodeado de
// ceros, con la casa consumiendo 0,2 kW de verdad.
func TestCoarseCounterNoPhantomSpike(t *testing.T) {
	d := testDB(t)
	s := New(install.NewStore(), d)

	rows := map[string][]ha.StatsRow{}
	cons := []ha.StatsRow{statsSumRow(1035, 10)}
	for min := 1040; min <= 1065; min += 5 {
		// La casa consume 200 W reales durante todo el tramo.
		rows["sensor.medidor_respaldo_power"] = append(rows["sensor.medidor_respaldo_power"], statsRow(min, 200))
		rows["sensor.solis_bateria_soc"] = append(rows["sensor.solis_bateria_soc"], statsRow(min, 60))
		v := 10.0
		if min == 1065 {
			v = 10.1 // el contador tictea una sola vez, al final.
		}
		cons = append(cons, statsSumRow(min, v))
	}
	rows["sensor.consumo_total_diario"] = cons

	res := s.BuildDaySeries(mkStats(rows), "2026-10-22", nil)
	if len(res.Points) != 6 {
		t.Fatalf("points = %d", len(res.Points))
	}

	total := 0.0
	for _, p := range res.Points {
		if p.Consumption > 0.5 {
			t.Fatalf("pico fantasma en %s: %v kW (la casa consumía 0,2 kW)", p.Label, p.Consumption)
		}
		total += p.Consumption / 12 // kW de un bucket de 5 min -> kWh
	}
	// La energía del tramo no se inventa ni se pierde: el escalón del contador
	// sigue valiendo 0,1 kWh, repartido entre los seis buckets que lo
	// acumularon, que es justo la potencia real medida (0,1 / 6 * 12 = 0,2 kW).
	if math.Abs(total-0.1) > 1e-6 {
		t.Fatalf("energía del tramo = %v kWh, esperado 0.1", total)
	}
	for _, p := range res.Points {
		if math.Abs(p.Consumption-0.2) > 1e-6 {
			t.Fatalf("consumo en %s = %v kW, esperado 0.2 en todo el tramo", p.Label, p.Consumption)
		}
	}
}

// TestSpreadCounterDeltasFineCounterIsIdentity: un contador fino, que avanza en
// cada bucket, no tiene racha que repartir y debe dar el delta de siempre.
func TestSpreadCounterDeltasFineCounterIsIdentity(t *testing.T) {
	rows := map[int]float64{700: 10, 705: 10.031, 710: 10.082, 715: 10.12}
	got := spreadCounterDeltas(rows)
	if _, ok := got[700]; ok {
		t.Fatal("el primer bucket no tiene lectura anterior: no debería tener delta")
	}
	for min, want := range map[int]float64{705: 0.031, 710: 0.051, 715: 0.038} {
		if v, ok := got[min]; !ok || math.Abs(v-want) > 1e-9 {
			t.Fatalf("delta[%d] = %v (ok=%v), esperado %v", min, v, ok, want)
		}
	}
}

// TestSpreadCounterDeltasResetBreaksTheRun: un contador que retrocede no afirma
// nada en ese bucket ni arrastra la racha anterior.
func TestSpreadCounterDeltasResetBreaksTheRun(t *testing.T) {
	rows := map[int]float64{700: 9, 705: 9, 710: 0, 715: 0.1}
	got := spreadCounterDeltas(rows)
	if _, ok := got[710]; ok {
		t.Fatal("el bucket del reset no debería tener delta")
	}
	if v, ok := got[715]; !ok || math.Abs(v-0.1) > 1e-9 {
		t.Fatalf("delta[715] = %v (ok=%v), esperado 0.1 sin arrastrar la racha previa", v, ok)
	}
	if v := got[705]; v != 0 {
		t.Fatalf("el bucket plano anterior al reset = %v, esperado 0", v)
	}
}

// TestSpreadCounterDeltasLongFlatRunIsNotSpread: una racha plana larga es un
// flujo que de verdad estuvo parado (la red no exporta de noche). Repartir el
// primer incremento hacia atrás inventaría energía donde no la hubo.
func TestSpreadCounterDeltasLongFlatRunIsNotSpread(t *testing.T) {
	rows := map[int]float64{}
	for m := 0; m <= 5*(maxSpreadBuckets+3); m += 5 {
		rows[m] = 4
	}
	last := 5 * (maxSpreadBuckets + 3)
	rows[last] = 4.1

	got := spreadCounterDeltas(rows)
	if v, ok := got[last]; !ok || math.Abs(v-0.1) > 1e-9 {
		t.Fatalf("delta[%d] = %v (ok=%v), esperado 0.1 sin repartir", last, v, ok)
	}
	for m := 5; m < last; m += 5 {
		if v := got[m]; v != 0 {
			t.Fatalf("el bucket plano %d recibió %v kWh de una racha que no se debe repartir", m, v)
		}
	}
}
