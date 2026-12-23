package web

import (
	"math"
	"testing"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/solar"
)

// Tests replicate the TS behavior of app/src/lib/historyStats.ts for the same
// inputs (anchored to a fixed date so the results are stable).

func hsToday() time.Time { return time.Date(2026, time.July, 15, 10, 30, 0, 0, time.Local) }

func solarPrice() solar.PriceConfig {
	return solar.PriceConfig{PriceImport: 0.25, PriceExport: 0.10, Co2PerKwh: 0.3}
}

func hsRow(date string, prod, cons, imp, exp float64) db.DailyRow {
	p, c, i, e := prod, cons, imp, exp
	return db.DailyRow{
		Date:          date,
		ProductionKwh: &p, ConsumptionKwh: &c,
		GridImportKwh: &i, GridExportKwh: &e,
	}
}

func TestPeriodWindow(t *testing.T) {
	anchor := time.Date(2026, 7, 14, 23, 59, 0, 0, time.Local)

	start, end := periodWindow(PeriodSemana, anchor)
	if !start.Equal(time.Date(2026, 7, 8, 0, 0, 0, 0, time.Local)) || !end.Equal(time.Date(2026, 7, 14, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("semana: %v..%v", start, end)
	}

	start, end = periodWindow(PeriodMes, anchor)
	if start.Day() != 1 || start.Month() != time.July || end.Day() != 31 {
		t.Fatalf("mes: %v..%v", start, end)
	}

	// Febrero bisiesto y años de 365: el día 0 del mes siguiente.
	start, end = periodWindow(PeriodMes, time.Date(2028, 2, 10, 0, 0, 0, 0, time.Local))
	if start.Day() != 1 || end.Day() != 29 || end.Month() != time.February {
		t.Fatalf("febrero 2028: %v..%v", start, end)
	}

	start, end = periodWindow(PeriodAno, anchor)
	if start.Month() != time.January || start.Day() != 1 || end.Month() != time.December || end.Day() != 31 {
		t.Fatalf("año: %v..%v", start, end)
	}
}

func TestInitialAnchorAndShift(t *testing.T) {
	today := hsToday()
	if a := initialAnchor(PeriodDia, today); !a.Equal(time.Date(2026, 7, 14, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("dia anchor = %v (ayer)", a)
	}
	if a := initialAnchor(PeriodSemana, today); !a.Equal(time.Date(2026, 7, 14, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("semana anchor = %v (ayer)", a)
	}
	if a := initialAnchor(PeriodMes, today); !a.Equal(time.Date(2026, 7, 1, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("mes anchor = %v", a)
	}
	if a := initialAnchor(PeriodAno, today); !a.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("año anchor = %v", a)
	}

	// shift ±1 mes cruza el cambio de año.
	if s := shiftAnchor(PeriodMes, time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local), -1); !s.Equal(time.Date(2025, 12, 1, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("shift mes -1 = %v", s)
	}
	// La semana se desplaza de 7 en 7 días.
	if s := shiftAnchor(PeriodSemana, time.Date(2026, 7, 14, 0, 0, 0, 0, time.Local), 1); !s.Equal(time.Date(2026, 7, 21, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("shift semana +1 = %v", s)
	}
}

func TestCanGoNextAndIsCurrent(t *testing.T) {
	today := hsToday()
	a := initialAnchor(PeriodSemana, today)
	if !isCurrentPeriod(PeriodSemana, a, today) || canGoNext(PeriodSemana, a, today) {
		t.Fatal("el periodo por defecto es actual y no puede avanzar")
	}
	// Una semana hacia atrás SÍ puede volver a la actual.
	prev := shiftAnchor(PeriodSemana, a, -1)
	if isCurrentPeriod(PeriodSemana, prev, today) {
		t.Fatal("la semana anterior no es la actual")
	}
	if !canGoNext(PeriodSemana, prev, today) {
		t.Fatal("desde la semana anterior se puede avanzar")
	}
	// Un mes cuyo periodo siguiente aún no empezó no puede avanzar.
	if canGoNext(PeriodMes, time.Date(2026, 7, 1, 0, 0, 0, 0, time.Local), today) {
		t.Fatal("agosto 2026 no puede avanzar desde julio 2026")
	}
	// Año anterior: sí.
	if !canGoNext(PeriodAno, time.Date(2025, 1, 1, 0, 0, 0, 0, time.Local), today) {
		t.Fatal("desde 2025 se puede avanzar a 2026")
	}
}

func TestNavLabel(t *testing.T) {
	es := "es"
	if got := periodNavLabel(PeriodDia, time.Date(2026, 7, 15, 0, 0, 0, 0, time.Local), es); got != "15 jul" {
		t.Fatalf("navLabel dia = %q", got)
	}
	if got := periodNavLabel(PeriodSemana, time.Date(2026, 7, 14, 0, 0, 0, 0, time.Local), es); got != "8 - 14 jul" {
		t.Fatalf("navLabel semana = %q", got)
	}
	// Semana que cruza mes: `29 jun - 5 jul`.
	if got := periodNavLabel(PeriodSemana, time.Date(2026, 7, 5, 0, 0, 0, 0, time.Local), es); got != "29 jun - 5 jul" {
		t.Fatalf("navLabel semana cross-month = %q", got)
	}
	if got := periodNavLabel(PeriodMes, time.Date(2026, 7, 1, 0, 0, 0, 0, time.Local), es); got != "julio 2026" {
		t.Fatalf("navLabel mes = %q", got)
	}
	if got := periodNavLabel(PeriodAno, time.Date(2026, 7, 1, 0, 0, 0, 0, time.Local), es); got != "2026" {
		t.Fatalf("navLabel año = %q", got)
	}
	// Inglés y chino.
	if got := periodNavLabel(PeriodDia, time.Date(2026, 7, 15, 0, 0, 0, 0, time.Local), "en"); got != "Jul 15" {
		t.Fatalf("navLabel dia en = %q", got)
	}
	if got := periodNavLabel(PeriodMes, time.Date(2026, 7, 1, 0, 0, 0, 0, time.Local), "en"); got != "July 2026" {
		t.Fatalf("navLabel mes en = %q", got)
	}
	if got := periodNavLabel(PeriodMes, time.Date(2026, 7, 1, 0, 0, 0, 0, time.Local), "zh-CN"); got != "2026年7月" {
		t.Fatalf("navLabel mes zh = %q", got)
	}
}

func TestPeriodSubtitle(t *testing.T) {
	if got := periodSubtitle(PeriodSemana, time.Date(2026, 7, 14, 0, 0, 0, 0, time.Local), "es"); got != "Semana del 8 al 14 de julio" {
		t.Fatalf("subtitle semana = %q", got)
	}
	if got := periodSubtitle(PeriodMes, time.Date(2026, 7, 1, 0, 0, 0, 0, time.Local), "es"); got != "Mes de julio 2026" {
		t.Fatalf("subtitle mes = %q", got)
	}
	if got := periodSubtitle(PeriodAno, time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local), "es"); got != "Año 2026" {
		t.Fatalf("subtitle año = %q", got)
	}
	if got := periodSubtitle(PeriodDia, time.Date(2026, 7, 15, 0, 0, 0, 0, time.Local), "es"); got != "miércoles, 15 de julio" {
		t.Fatalf("subtitle dia = %q", got)
	}
}

func TestRowsInWindowAndTotals(t *testing.T) {
	rows := []db.DailyRow{
		hsRow("2026-07-07", 10, 8, 2, 4),  // fuera (semana del 8 al 14)
		hsRow("2026-07-08", 20, 15, 3, 8), // autoconsumo (20-8)/20 = 60 %
		hsRow("2026-07-09", 30, 25, 5, 9), // autoconsumo (30-9)/30 = 70 %
		hsRow("2026-07-15", 40, 30, 4, 0), // fuera
	}
	days := rowsInWindow(PeriodSemana, time.Date(2026, 7, 14, 0, 0, 0, 0, time.Local), rows)
	if len(days) != 2 {
		t.Fatalf("rowsInWindow = %d filas (esperado 2)", len(days))
	}

	tot := totalsFor(days, solarPrice())
	if tot.ProductionKwh != 50 || tot.ConsumptionKwh != 40 || tot.GridImportKwh != 8 || tot.GridExportKwh != 17 {
		t.Fatalf("totals = %+v", tot)
	}
	// Media ponderada: (20*60 + 30*70)/50 = 66.
	if math.Abs(tot.AutoconsumoPct-66) > 0.001 {
		t.Fatalf("autoconsumo = %v (esperado 66)", tot.AutoconsumoPct)
	}
	// Ahorro: (40-8)*0.25 + 17*0.10 = 9,7.
	if math.Abs(tot.AhorroEur-9.7) > 0.001 {
		t.Fatalf("ahorro = %v (esperado 9.7)", tot.AhorroEur)
	}
	// CO2: 50 * 0.3 = 15.
	if math.Abs(tot.Co2Kg-15) > 0.001 {
		t.Fatalf("co2 = %v (esperado 15)", tot.Co2Kg)
	}
	if tot.DayCount != 2 {
		t.Fatalf("dayCount = %d", tot.DayCount)
	}

	// Sin producción: autoconsumo 0 (no NaN).
	empty := totalsFor(nil, solarPrice())
	if empty.AutoconsumoPct != 0 || math.IsNaN(empty.AutoconsumoPct) {
		t.Fatalf("autoconsumo sin datos = %v", empty.AutoconsumoPct)
	}
}

func TestDeltaPct(t *testing.T) {
	if v := deltaPct(110, 100); v == nil || math.Abs(*v-10) > 0.001 {
		t.Fatalf("deltaPct(110,100) = %v", v)
	}
	if v := deltaPct(90, 100); v == nil || math.Abs(*v+10) > 0.001 {
		t.Fatalf("deltaPct(90,100) = %v", v)
	}
	if v := deltaPct(10, 0); v != nil {
		t.Fatalf("deltaPct(10,0) = %v (esperado nil)", v)
	}
	if v := deltaPct(10, -5); v != nil {
		t.Fatalf("deltaPct(10,-5) = %v (esperado nil)", v)
	}
}

func TestPluralTP(t *testing.T) {
	// es: 1 árbol / 2 árboles.
	if got := TP("es", "historico.trees", 1, map[string]string{"count": "1"}); got != "≈ 1 árbol plantado" {
		t.Fatalf("trees 1 = %q", got)
	}
	if got := TP("es", "historico.trees", 3, map[string]string{"count": "3"}); got != "≈ 3 árboles plantados" {
		t.Fatalf("trees 3 = %q", got)
	}
	// zh-CN: sin distinción de plural.
	if got := TP("zh-CN", "historico.trees", 1, nil); got == "historico.trees_one" {
		t.Fatalf("zh no debería usar _one: %q", got)
	}
	// streakDays.
	if got := TP("es", "historico.records.streakDays", 1, map[string]string{"count": "1"}); got != "1 día" {
		t.Fatalf("streakDays 1 = %q", got)
	}
}

// TestDerivedTotalsNeedTheirOwnInputs pins #351: #340 taught the consumption
// card to say "no lo sé" and the cards next to it answered anyway. Autoconsumo
// does not read consumption at all, it reads export, so a missing export meter
// came out as "exported nothing" and therefore "self-consumed everything": not
// a neutral value, the single most flattering number the metric can take.
func TestDerivedTotalsNeedTheirOwnInputs(t *testing.T) {
	// Un año como el de casa antes de tener medidores: producción medida,
	// consumo y red sin fuente.
	noSources := []db.DailyRow{
		{Date: "2024-06-01", ProductionKwh: f64Ptr(5)},
		{Date: "2024-06-02", ProductionKwh: f64Ptr(7)},
	}
	tot := totalsFor(noSources, solarPrice())
	if tot.ProductionKwh != 12 || !tot.HasProduction() {
		t.Fatalf("la producción sí está medida: %+v", tot)
	}
	if tot.HasConsumption() || tot.HasGridImport() || tot.HasGridExport() {
		t.Fatalf("no hay fuentes de consumo ni de red: %+v", tot)
	}
	if tot.HasAutoconsumo() {
		t.Fatalf("sin contador de vertido el autoconsumo no está medido (daba %v %%)", tot.AutoconsumoPct)
	}
	if tot.HasAhorro() {
		t.Fatalf("sin consumo ni importación el ahorro no está medido (daba %v €)", tot.AhorroEur)
	}

	// Y con las fuentes puestas vuelve a haber cifra: no hemos cambiado una
	// mentira por un guion permanente.
	withSources := []db.DailyRow{
		{Date: "2024-06-01", ProductionKwh: f64Ptr(10), ConsumptionKwh: f64Ptr(8),
			GridImportKwh: f64Ptr(2), GridExportKwh: f64Ptr(4)},
	}
	ok := totalsFor(withSources, solarPrice())
	if !ok.HasAutoconsumo() || !ok.HasAhorro() {
		t.Fatalf("con fuentes tiene que haber cifra: %+v", ok)
	}
	if math.Abs(ok.AutoconsumoPct-60) > 0.001 {
		t.Fatalf("autoconsumo = %v (esperado 60)", ok.AutoconsumoPct)
	}

	// El caso mixto es el que justifica el denominador nuevo: un día sin
	// vertido no puede arrastrar el periodo hacia el 100 %.
	mixed := []db.DailyRow{
		{Date: "2024-06-01", ProductionKwh: f64Ptr(10), GridExportKwh: f64Ptr(4)}, // 60 %
		{Date: "2024-06-02", ProductionKwh: f64Ptr(90)},                           // sin fuente
	}
	mt := totalsFor(mixed, solarPrice())
	if math.Abs(mt.AutoconsumoPct-60) > 0.001 {
		t.Fatalf("autoconsumo mixto = %v (esperado 60: los 90 kWh sin fuente no cuentan)", mt.AutoconsumoPct)
	}
	// Ese 60 % describe el día que sí tiene vertido, no el periodo: los otros
	// 90 kWh producidos no han entrado en el cálculo. Un día de dos es
	// exactamente el caso de 2024 (1 de 352) a otra escala, así que la media
	// ponderada se calcula pero no se publica como cifra del periodo (#360).
	if mt.HasAutoconsumo() {
		t.Fatalf("la media cubre %d de los %d días con producción: no es la del periodo",
			mt.DaysAutoconsumo, mt.DaysProduction)
	}
}

// A period total used to answer "is there at least one day with a reading?"
// and then print the sum as the figure for the period. On the production
// database that meant a 2024 built from 1 day out of 352 and a 2025 from 135
// out of 365, both labelled as the year (#360). The sums stay, because 768 kWh
// over 135 days is a true number badly labelled, and the count travels with
// them so the card can say what it covers.
func TestPartialPeriodsReportWhatTheyCover(t *testing.T) {
	// 4 days on record, consumption read on 1 of them: the shape of 2024.
	days := []db.DailyRow{
		{Date: "2024-06-01", ProductionKwh: f64Ptr(10)},
		{Date: "2024-06-02", ProductionKwh: f64Ptr(10)},
		{Date: "2024-06-03", ProductionKwh: f64Ptr(10)},
		{Date: "2024-06-04", ProductionKwh: f64Ptr(10), ConsumptionKwh: f64Ptr(8),
			GridImportKwh: f64Ptr(2), GridExportKwh: f64Ptr(4)},
	}
	tot := totalsFor(days, solarPrice())

	if tot.DayCount != 4 || tot.DaysProduction != 4 || tot.DaysConsumption != 1 {
		t.Fatalf("cobertura = %d días, producción %d, consumo %d",
			tot.DayCount, tot.DaysProduction, tot.DaysConsumption)
	}
	// The sum is not hidden and not rewritten.
	if tot.ConsumptionKwh != 8 {
		t.Fatalf("consumo = %v (esperado 8: la suma de lo que sí se leyó)", tot.ConsumptionKwh)
	}
	if !tot.HasConsumption() {
		t.Fatal("un día leído es un día leído: la cifra existe")
	}
	// But it does not cover the period, and that is what the card needs to say.
	if tot.Covers(tot.DaysConsumption) {
		t.Fatal("1 de 4 días no es el periodo")
	}
	if !tot.Covers(tot.DaysProduction) {
		t.Fatal("4 de 4 días sí es el periodo: la producción no lleva salvedad")
	}

	kpis := buildHistKpis("es", PeriodMes, tot, PeriodTotals{}, false, solarPrice(), newPalette())
	if kpis[1].NoData {
		t.Fatal("el consumo tiene una cifra cierta: no se tapa con un guion")
	}
	if kpis[1].Coverage != "1 de 4 días con lectura" {
		t.Fatalf("salvedad del consumo = %q", kpis[1].Coverage)
	}
	if kpis[0].Coverage != "" {
		t.Fatalf("la producción cubre el periodo entero y no necesita salvedad: %q", kpis[0].Coverage)
	}
}

// The derived cards are not partial, they are about the wrong set of days.
// "Autoconsumo 100 %" for a 2024 with one usable day is an average whose
// denominator is missing, and a missing denominator reads as a perfect result,
// which is the worst direction for an error to lean (#360).
func TestDerivedCardsGoBlankWhenTheirInputsCoverLess(t *testing.T) {
	days := []db.DailyRow{
		{Date: "2024-06-01", ProductionKwh: f64Ptr(10), GridExportKwh: f64Ptr(0)}, // 100 %
		{Date: "2024-06-02", ProductionKwh: f64Ptr(90)},                           // sin vertido
	}
	tot := totalsFor(days, solarPrice())
	if math.Abs(tot.AutoconsumoPct-100) > 0.001 {
		t.Fatalf("la media del subconjunto sigue siendo 100: %v", tot.AutoconsumoPct)
	}
	if tot.HasAutoconsumo() {
		t.Fatal("cubre 1 de los 2 días con producción: no es la media del periodo")
	}

	kpis := buildHistKpis("es", PeriodAno, tot, PeriodTotals{}, false, solarPrice(), newPalette())
	if !kpis[2].NoData {
		t.Fatal("el autoconsumo tiene que quedarse en guion")
	}
	if kpis[2].HasProgress {
		t.Fatal("una barra de progreso bajo un guion es una afirmación de su cuenta")
	}
	if kpis[2].Coverage != "1 de 2 días con lectura" {
		t.Fatalf("el guion tiene que explicarse: %q", kpis[2].Coverage)
	}

	// With every producing day covered the figure comes back: we have not
	// swapped a lie for a permanent dash.
	full := totalsFor([]db.DailyRow{
		{Date: "2024-06-01", ProductionKwh: f64Ptr(10), GridExportKwh: f64Ptr(0)},
		{Date: "2024-06-02", ProductionKwh: f64Ptr(90), GridExportKwh: f64Ptr(45)},
	}, solarPrice())
	if !full.HasAutoconsumo() {
		t.Fatal("con los dos días cubiertos la media es la del periodo")
	}
}

// CO2 is production times a factor, so it knows exactly what production knows.
// It was the one derived card that never asked, and a period with no
// production printed "0 kg" and "0 árboles" as a measurement.
func TestCo2FollowsProduction(t *testing.T) {
	none := totalsFor([]db.DailyRow{
		{Date: "2024-06-01", ConsumptionKwh: f64Ptr(8)},
	}, solarPrice())
	kpis := buildHistKpis("es", PeriodMes, none, PeriodTotals{}, false, solarPrice(), newPalette())
	if !kpis[4].NoData {
		t.Fatalf("sin producción no hay CO₂ evitado que contar (daba %v kg)", none.Co2Kg)
	}
	if kpis[4].Sub != "" {
		t.Fatalf("ni árboles que plantar: %q", kpis[4].Sub)
	}
}

// The euros are what a day did not have to buy plus what it sold, so the three
// columns have to belong to the same day. Totalling the columns first and
// subtracting afterwards charged a day that only knew its consumption against
// an import of zero, which reads as a day that came free.
func TestSavingsOnlyCountDaysThatKnowAllThreeColumns(t *testing.T) {
	days := []db.DailyRow{
		// Día completo: 8 - 2 = 6 kWh evitados a 0,25 + 4 kWh vertidos a 0,10.
		{Date: "2024-06-01", ProductionKwh: f64Ptr(10), ConsumptionKwh: f64Ptr(8),
			GridImportKwh: f64Ptr(2), GridExportKwh: f64Ptr(4)},
		// Consumo sin importación: no se sabe cuánto se compró.
		{Date: "2024-06-02", ProductionKwh: f64Ptr(10), ConsumptionKwh: f64Ptr(20)},
	}
	tot := totalsFor(days, solarPrice())
	want := 6*0.25 + 4*0.10
	if math.Abs(tot.AhorroEur-want) > 0.001 {
		t.Fatalf("ahorro = %v (esperado %v: el día sin importación no cuenta)", tot.AhorroEur, want)
	}
	if tot.DaysAhorro != 1 {
		t.Fatalf("días con los tres datos = %d", tot.DaysAhorro)
	}
}

// A delta compares two periods, so it needs both of them whole. A year read on
// 135 days against one read on 1 produces a percentage about nothing, and it
// is the most quotable thing on the card.
func TestNoDeltaBetweenPeriodsThatDoNotCompare(t *testing.T) {
	partial := totalsFor([]db.DailyRow{
		{Date: "2025-06-01", ProductionKwh: f64Ptr(10), ConsumptionKwh: f64Ptr(8)},
		{Date: "2025-06-02", ProductionKwh: f64Ptr(10)},
	}, solarPrice())
	whole := totalsFor([]db.DailyRow{
		{Date: "2024-06-01", ProductionKwh: f64Ptr(4), ConsumptionKwh: f64Ptr(4)},
		{Date: "2024-06-02", ProductionKwh: f64Ptr(4), ConsumptionKwh: f64Ptr(4)},
	}, solarPrice())

	kpis := buildHistKpis("es", PeriodAno, partial, whole, true, solarPrice(), newPalette())
	if kpis[1].HasDelta {
		t.Fatalf("el consumo cubre 1 de 2 días: no hay con qué comparar (%q)", kpis[1].DeltaText)
	}
	if !kpis[0].HasDelta {
		t.Fatal("la producción sí está entera en ambos periodos: ahí la comparación vale")
	}

	// And with both sides whole the chip comes back.
	back := buildHistKpis("es", PeriodAno, whole, partial, true, solarPrice(), newPalette())
	if back[1].HasDelta {
		t.Fatal("el periodo anterior sigue siendo parcial: tampoco por ese lado")
	}
	full := totalsFor([]db.DailyRow{
		{Date: "2025-06-01", ProductionKwh: f64Ptr(10), ConsumptionKwh: f64Ptr(8)},
		{Date: "2025-06-02", ProductionKwh: f64Ptr(10), ConsumptionKwh: f64Ptr(8)},
	}, solarPrice())
	ok := buildHistKpis("es", PeriodAno, full, whole, true, solarPrice(), newPalette())
	if !ok[1].HasDelta {
		t.Fatal("dos periodos completos sí se comparan")
	}
}

// The day page builds its totals from DayKpis, which are plain float64 with no
// way to say "unknown", so when #347 and #352 taught the cards to ask whether
// the data existed this path had no answer and every card it could have shown
// went to a dash: measured against a local instance, 2026-12-20 printed
// "Producción —", "Consumo —", "Autoconsumo —" and "Ahorro —" while the same
// page reported "total 6,9 kWh" and a 2,11 kW peak two cards below. Caught
// before any of it reached a release.
func TestTheDayPageKeepsItsFigures(t *testing.T) {
	row := hsRow("2026-07-14", 6.92, 20.42, 14.5, 0.2)
	src := histSource{
		Hist:   []db.DailyRow{row},
		Prices: solarPrice(),
		Kpis: func(date string) (solar.DayKpis, bool) {
			if date != "2026-07-14" {
				return solar.DayKpis{}, false
			}
			k := solar.DayKpis{AutoconsumoPct: 97}
			k.ProductionKwh, k.ConsumptionKwh = 6.92, 20.42
			k.GridImportKwh, k.GridExportKwh = 14.5, 0.2
			return k, true
		},
	}
	hq := histQuery{Period: PeriodDia, Anchor: time.Date(2026, time.July, 14, 12, 0, 0, 0, time.Local)}
	v := buildHistorico("es", pageProps{Lang: "es"}, newPalette(), hq, src)

	if v.Empty {
		t.Fatal("el día tiene fila: no está vacío")
	}
	for i, label := range []string{"producción", "consumo", "autoconsumo", "ahorro", "CO₂"} {
		if v.Kpis[i].NoData {
			t.Errorf("el día tiene las cuatro columnas medidas y %s sale en guion", label)
		}
		// One day is one day: nothing to qualify.
		if v.Kpis[i].Coverage != "" {
			t.Errorf("%s: un solo día no lleva salvedad de cobertura (%q)", label, v.Kpis[i].Coverage)
		}
	}

	// And a day that really is missing a column still says so.
	gap := hsRow("2026-07-14", 6.92, 0, 0, 0)
	gap.ConsumptionKwh, gap.GridImportKwh = nil, nil
	src.Hist = []db.DailyRow{gap}
	v = buildHistorico("es", pageProps{Lang: "es"}, newPalette(), hq, src)
	if v.Kpis[0].NoData {
		t.Error("la producción de ese día sí está medida")
	}
	if !v.Kpis[1].NoData || !v.Kpis[3].NoData {
		t.Error("sin consumo ni importación, el consumo y el ahorro son un guion")
	}
}

// The first cut of the rule counted days, and the production database showed
// what that costs: a 2026 missing the export reading of the 1st of March lost
// the self-consumption of the whole year over 12,32 kWh out of 8139. The
// average weighs itself by production, so the gap is weighed the same way.
// These three cases are the three real years, scaled down.
func TestASmallGapDoesNotSilenceTheAverage(t *testing.T) {
	// 2026: one producing day out of the period has no export reading, and it
	// holds 0,15 % of the production.
	like2026 := []db.DailyRow{
		{Date: "2026-03-01", ProductionKwh: f64Ptr(12.32)},
		{Date: "2026-03-02", ProductionKwh: f64Ptr(8127), GridExportKwh: f64Ptr(3000)},
	}
	tot := totalsFor(like2026, solarPrice())
	if !tot.HasAutoconsumo() {
		t.Fatalf("el hueco es el %.2f %% de la producción: la media sigue siendo la del periodo",
			100*(tot.ProductionKwh-tot.AutoconsumoProdKwh)/tot.ProductionKwh)
	}
	if tot.Covers(tot.DaysAutoconsumo) {
		t.Fatal("aun así no cubre todos los días, y la tarjeta tiene que decirlo")
	}
	kpis := buildHistKpis("es", PeriodAno, tot, PeriodTotals{}, false, solarPrice(), newPalette())
	if kpis[2].NoData || kpis[2].Coverage != "1 de 2 días con lectura" {
		t.Fatalf("cifra con salvedad: NoData=%v salvedad=%q", kpis[2].NoData, kpis[2].Coverage)
	}

	// 2025: half the production is outside the average.
	like2025 := []db.DailyRow{
		{Date: "2025-06-01", ProductionKwh: f64Ptr(1800)},
		{Date: "2025-06-02", ProductionKwh: f64Ptr(1800), GridExportKwh: f64Ptr(900)},
	}
	if totalsFor(like2025, solarPrice()).HasAutoconsumo() {
		t.Fatal("con la mitad de la producción fuera, la media no es la del periodo")
	}

	// 2024: the one usable day is a rounding error of the year.
	like2024 := []db.DailyRow{
		{Date: "2024-06-01", ProductionKwh: f64Ptr(1), GridExportKwh: f64Ptr(0)},
		{Date: "2024-06-02", ProductionKwh: f64Ptr(827)},
	}
	if totalsFor(like2024, solarPrice()).HasAutoconsumo() {
		t.Fatal("un día de 352 no es un año, por mucho que su media sea del 100 %")
	}
}
