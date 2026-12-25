package install

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestLegacyProfileShape(t *testing.T) {
	s := NewStore()
	e := s.Entities()

	if e.PvSolis != "sensor.solis_potencia_actual" {
		t.Fatalf("pvSolis = %q", e.PvSolis)
	}
	if e.PvFox != "sensor.almacen_pinza_power_b" {
		t.Fatalf("pvFox = %q", e.PvFox)
	}
	if e.BatterySoc != "sensor.solis_bateria_soc" {
		t.Fatalf("batterySoc = %q", e.BatterySoc)
	}
	if e.Scraper == nil || *e.Scraper != "sensor.solis_scraper" {
		t.Fatalf("scraper = %v", e.Scraper)
	}
	if e.EGridImport != "sensor.energia_red_importada_solis" {
		t.Fatalf("eGridImport = %q", e.EGridImport)
	}
}

func TestLiveEntitiesDedupAndContent(t *testing.T) {
	s := NewStore()
	ids := s.LiveEntities()

	set := map[string]bool{}
	for _, id := range ids {
		if set[id] {
			t.Fatalf("ID duplicado: %s", id)
		}
		set[id] = true
	}

	must := []string{
		"sensor.solis_potencia_actual",
		"sensor.almacen_pinza_power_b",
		"sensor.solis_bateria_soc",
		"sensor.solis_scraper",
		"sensor.consumo_total_diario",
		"sun.sun",
	}
	for _, id := range must {
		if !set[id] {
			t.Fatalf("falta %s en liveEntities", id)
		}
	}
}

func TestDeepSourcesMapping(t *testing.T) {
	s := NewStore()
	srcs, mapping := s.DeepSourceDailyKeys()

	if _, ok := srcs["inv0"]; !ok {
		t.Fatal("falta inv0")
	}
	if mapping["inv0"] != "solis" {
		t.Fatalf("inv0 -> %q", mapping["inv0"])
	}
	if mapping["inv1"] != "fox" {
		t.Fatalf("inv1 -> %q", mapping["inv1"])
	}
	// Sin tope configurado se usa el defecto (#289: el 25 cableado truncaba
	// días de verano reales).
	if srcs["gridExport"].Cap != DefaultCapGridExport {
		t.Fatalf("gridExport cap = %v", srcs["gridExport"].Cap)
	}
	if !srcs["consumption"].RequireAll {
		t.Fatal("consumption debe requireAll")
	}
}

func TestNormalizeOverridesAndFills(t *testing.T) {
	cfg := TopologyInput{
		Inverters: []InverterInput{
			{
				Key: "nuevo", Name: "Mi inversor",
				PowerID: "sensor.x_power", PowerUnit: UnitKW,
				EnergyID: "sensor.x_energy", EnergyAcc: AccSum,
			},
		},
		Sun: "sun.sun",
	}

	out := Normalize(cfg, GenericTopology)

	if len(out.Inverters) != 1 {
		t.Fatalf("inverters = %d", len(out.Inverters))
	}
	inv := out.Inverters[0]
	if inv.Key != "nuevo" || inv.Name != "Mi inversor" {
		t.Fatalf("key/name = %q/%q", inv.Key, inv.Name)
	}
	if inv.PowerID != "sensor.x_power" {
		t.Fatalf("powerId = %q", inv.PowerID)
	}
	// heredado del base genérico
	if inv.EnergyCap != 100 {
		t.Fatalf("energyCap = %v (debería heredar 100)", inv.EnergyCap)
	}
	// deepIds derivado del energyId
	if len(inv.DeepIDs) != 1 || inv.DeepIDs[0] != "sensor.x_energy" {
		t.Fatalf("deepIds = %v", inv.DeepIDs)
	}
	if out.Battery.Enabled {
		t.Fatal("battery debería seguir heredada (disabled)")
	}
}

func TestNormalizeKeepsBaseWhenEmpty(t *testing.T) {
	out := Normalize(TopologyInput{}, LegacyTopology)
	if len(out.Inverters) != 2 {
		t.Fatalf("inverters = %d (esperado 2 del legacy)", len(out.Inverters))
	}
	if out.Sun != "sun.sun" {
		t.Fatalf("sun = %q", out.Sun)
	}
	if !out.Battery.Enabled {
		t.Fatal("battery legacy debería estar enabled")
	}
}

func TestNormalizeSanitizesUnsafeInverterKey(t *testing.T) {
	payload := "x[(console.info(1),'x')]"
	out := Normalize(TopologyInput{Inverters: []InverterInput{{Key: payload}}}, GenericTopology)
	if len(out.Inverters) != 1 {
		t.Fatalf("inverters = %d", len(out.Inverters))
	}
	if got := out.Inverters[0].Key; got != "inv1" {
		t.Fatalf("key = %q, want inv1", got)
	}
}

// Una config guardada con la batería única (blob antiguo sin "batteries") debe
// cargar sin intervención: Normalize la convierte en lista de una (#197).
func TestNormalizeLegacySingleBatteryBecomesList(t *testing.T) {
	out := Normalize(TopologyInput{}, LegacyTopology)
	if len(out.Batteries) != 1 {
		t.Fatalf("batteries = %d (esperado 1 desde el perfil legacy)", len(out.Batteries))
	}
	if !reflect.DeepEqual(out.Batteries[0], out.Battery) {
		t.Fatalf("batteries[0] != battery: %+v vs %+v", out.Batteries[0], out.Battery)
	}
	if !out.Batteries[0].Enabled || out.Batteries[0].SocID != "sensor.solis_bateria_soc" {
		t.Fatalf("batería legacy mal migrada: %+v", out.Batteries[0])
	}

	cfg := TopologyInput{Battery: &BatteryConfig{
		Enabled: true, PowerID: "sensor.bat_potencia", SocID: "sensor.bat_soc", CapacityKwh: 10,
	}}
	out = Normalize(cfg, GenericTopology)
	if len(out.Batteries) != 1 || out.Batteries[0].PowerID != "sensor.bat_potencia" {
		t.Fatalf("battery única del input no llegó a la lista: %+v", out.Batteries)
	}
	if !reflect.DeepEqual(out.Batteries[0], out.Battery) {
		t.Fatal("battery debe seguir siendo la primera de la lista")
	}
}

// Normalize poda las baterías extra vacías pero conserva las deshabilitadas con
// datos (una batería apagada a propósito no puede desaparecer del editor).
func TestNormalizeBatteriesListPrunesEmptyExtras(t *testing.T) {
	filled := BatteryConfig{
		Enabled: true, PowerID: "sensor.bat_potencia", SocID: "sensor.bat_soc", CapacityKwh: 5,
	}
	empty := BatteryConfig{}
	disabledWithValues := BatteryConfig{
		Enabled: false, PowerID: "sensor.bat2_potencia", SocID: "sensor.bat2_soc", CapacityKwh: 10,
	}
	out := Normalize(TopologyInput{Batteries: []BatteryConfig{filled, empty, disabledWithValues}}, GenericTopology)

	if len(out.Batteries) != 2 {
		t.Fatalf("batteries = %d (la vacía debe podarse, la disabled con datos no)", len(out.Batteries))
	}
	if out.Batteries[0].PowerID != "sensor.bat_potencia" {
		t.Fatalf("primera batería = %+v", out.Batteries[0])
	}
	if out.Batteries[1].PowerID != "sensor.bat2_potencia" || out.Batteries[1].Enabled {
		t.Fatalf("segunda batería = %+v", out.Batteries[1])
	}
	if !reflect.DeepEqual(out.Battery, out.Batteries[0]) {
		t.Fatal("battery debe ser la primera de la lista")
	}
}

// BatteryList unifica el consumo: blob antiguo (solo Battery) y config nueva
// (Batteries) devuelven la lista efectiva por la misma vía.
func TestBatteryListFallsBackToSingle(t *testing.T) {
	old := Topology{Battery: LegacyTopology.Battery}
	list := old.BatteryList()
	if len(list) != 1 || list[0].SocID != "sensor.solis_bateria_soc" {
		t.Fatalf("batteryList = %+v", list)
	}

	fresh := Normalize(TopologyInput{Batteries: []BatteryConfig{
		{Enabled: true, PowerID: "a"}, {Enabled: true, PowerID: "b"},
	}}, GenericTopology)
	list = fresh.BatteryList()
	if len(list) != 2 || list[1].PowerID != "b" {
		t.Fatalf("batteryList = %+v", list)
	}
}

func TestStoreIsolatesMutations(t *testing.T) {
	s := NewStore()
	before := s.Entities().PvSolis
	s.Set(GenericTopology)
	after := s.Entities().PvSolis
	if before == after {
		t.Fatal("Set no cambió la topología")
	}
	if after != "sensor.inverter_power" {
		t.Fatalf("pvSolis genérico = %q", after)
	}
}

func TestValidateTopologyGridUnit(t *testing.T) {
	for _, unit := range []PowerUnit{"", UnitKW, UnitW} {
		if err := ValidateTopologyInput(TopologyInput{Grid: &GridConfig{PowerUnit: unit}}); err != nil {
			t.Fatalf("unidad %q rechazada: %v", unit, err)
		}
	}
	if err := ValidateTopologyInput(TopologyInput{Grid: &GridConfig{PowerUnit: "vatios"}}); err == nil {
		t.Fatal("una unidad inventada debe rechazarse")
	}
}

func TestValidateTopologyBatteryUnit(t *testing.T) {
	for _, unit := range []PowerUnit{"", UnitKW, UnitW} {
		if err := ValidateTopologyInput(TopologyInput{Battery: &BatteryConfig{PowerUnit: unit}}); err != nil {
			t.Fatalf("unidad de batería %q rechazada: %v", unit, err)
		}
		if err := ValidateTopologyInput(TopologyInput{Batteries: []BatteryConfig{{PowerUnit: unit}}}); err != nil {
			t.Fatalf("unidad de batería en lista %q rechazada: %v", unit, err)
		}
	}
	if err := ValidateTopologyInput(TopologyInput{Battery: &BatteryConfig{PowerUnit: "vatios"}}); err == nil {
		t.Fatal("una unidad de batería inventada debe rechazarse")
	}
	if err := ValidateTopologyInput(TopologyInput{Batteries: []BatteryConfig{{PowerUnit: "vatios"}}}); err == nil {
		t.Fatal("una unidad de batería inventada en lista debe rechazarse")
	}
}

// Los tres IDs opcionales nuevos (#341) sobreviven al Normalize por la misma vía
// que el resto de campos de BatteryConfig.
func TestBatteryConfigNewEntityIDsRoundTrip(t *testing.T) {
	cfg := TopologyInput{Battery: &BatteryConfig{
		Enabled:       true,
		PowerID:       "sensor.bat_potencia",
		SocID:         "sensor.bat_soc",
		CyclesID:      "sensor.bat_cycles",
		HealthID:      "sensor.bat_soh",
		TemperatureID: "sensor.bat_temp",
	}}
	out := Normalize(cfg, GenericTopology)
	if out.Battery.CyclesID != "sensor.bat_cycles" || out.Battery.HealthID != "sensor.bat_soh" || out.Battery.TemperatureID != "sensor.bat_temp" {
		t.Fatalf("IDs nuevos no llegaron: %+v", out.Battery)
	}
	if out.Battery.PowerID != "sensor.bat_potencia" {
		t.Fatalf("powerId se perdió: %+v", out.Battery)
	}
}

// Una config guardada sin los campos nuevos debe seguir cargando sin error y
// dejar esos tres IDs vacíos (#341, retrocompatibilidad).
func TestBatteryConfigLoadsWithoutNewFields(t *testing.T) {
	raw := `{"enabled":true,"powerId":"sensor.bat_potencia","socId":"sensor.bat_soc","capacityKwh":5}`
	var b BatteryConfig
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if b.PowerID != "sensor.bat_potencia" || b.SocID != "sensor.bat_soc" {
		t.Fatalf("campos legacy: %+v", b)
	}
	if b.CyclesID != "" || b.HealthID != "" || b.TemperatureID != "" || b.VoltageID != "" {
		t.Fatalf("los campos nuevos deben quedar vacíos en configs antiguas: %+v", b)
	}
}

// Los IDs de ciclos/salud/temperatura deben suscribirse en HAOS para que el
// estado esté en la caché y pueda leerse (#341).
func TestLiveEntitiesSubscribesBatteryDetailIDs(t *testing.T) {
	s := NewStore()
	topo := s.Get()
	topo.Batteries = []BatteryConfig{{
		Enabled: true, PowerID: "sensor.bat_potencia", StateID: "sensor.bat_state", SocID: "sensor.bat_soc",
		CyclesID: "sensor.bat_cycles", HealthID: "sensor.bat_soh", TemperatureID: "sensor.bat_temp",
		VoltageID: "sensor.bat_volt",
	}}
	topo.Battery = topo.Batteries[0]
	s.Set(topo)

	set := map[string]bool{}
	for _, id := range s.LiveEntities() {
		set[id] = true
	}
	for _, want := range []string{"sensor.bat_cycles", "sensor.bat_soh", "sensor.bat_temp", "sensor.bat_volt"} {
		if !set[want] {
			t.Fatalf("falta %s en liveEntities", want)
		}
	}
}

// A saved inverter that is not the reference one must not inherit its panels,
// kWp, daily cap or energy corrections (#403). The same key still does.
func TestNormalizeDoesNotLeakTheReferenceInverter(t *testing.T) {
	out := Normalize(TopologyInput{Inverters: []InverterInput{
		{Key: "deye", Name: "Deye", PowerID: "sensor.deye_pv_power", PowerUnit: "W"},
		{Key: "second", PowerID: "sensor.second_power"},
	}}, LegacyTopology)
	d := out.Inverters[0]
	if d.Kwp != 0 || d.Panels != "" || d.Model != "" || d.TempC != 0 || d.BatteryKwh != 0 {
		t.Fatalf("deye heredó datos de la instalación de referencia: %+v", d)
	}
	if d.EnergyCap != 100 {
		t.Fatalf("energyCap = %v, want 100 (no el 35 del Solis)", d.EnergyCap)
	}
	s := out.Inverters[1]
	if len(s.GlitchOffsets) != 0 || s.Name != "Inverter 2" {
		t.Fatalf("el segundo inversor heredó el Fox: name=%q offsets=%v", s.Name, s.GlitchOffsets)
	}
	if s.PowerUnit != UnitW {
		t.Fatalf("la unidad sí se hereda: %q", s.PowerUnit)
	}
	if out.StatusAttrsID != nil || out.WeatherTemp != "" {
		t.Fatalf("heredó sensores de la instalación de referencia: status=%v temp=%q", out.StatusAttrsID, out.WeatherTemp)
	}
	same := Normalize(TopologyInput{Inverters: []InverterInput{{Key: "solis", PowerID: "sensor.solis_potencia_actual"}}}, LegacyTopology)
	if same.StatusAttrsID == nil || same.WeatherTemp == "" {
		t.Fatal("con la misma clave conserva los sensores de la base")
	}
	if same.Inverters[0].Kwp != 4.4 || same.Inverters[0].Panels == "" {
		t.Fatalf("con la misma clave debe heredar: %+v", same.Inverters[0])
	}
}
