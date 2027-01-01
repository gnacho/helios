package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"helios-server/internal/alerts"
	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/extensions"
	"helios-server/internal/install"
	"helios-server/internal/solar"
)

// ajustesTestUI builds a UI with install + extensions stores (no HA).
func ajustesTestUI(t *testing.T) (*UI, *chi.Mux) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "aj.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	a := &auth.Auth{DB: d, SessionTTL: time.Hour, SessionSecret: "test-secret"}
	if _, err := a.RegisterUser("nacho", "password1", "es", "admin"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := a.RegisterUser("pepe", "password2", "es", "user"); err != nil {
		t.Fatalf("register: %v", err)
	}

	store := install.NewStore()
	store.Set(install.ResolveInstall(d))
	extStore := extensions.NewStore()
	extStore.Set(extensions.ResolveConfig(d))

	u := New(a, d, nil, nil, store, extStore, nil, nil, solar.PriceConfig{}, nil)

	r := chi.NewRouter()
	u.Mount(r)
	r.NotFound(u.NotFound)
	return u, r
}

func doLoginAs(t *testing.T, r *chi.Mux, username, password string) *http.Cookie {
	t.Helper()
	rec := doLogin(t, r, username, password)
	return sessionCookie(t, rec)
}

func ajustesGet(t *testing.T, r *chi.Mux, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return ajustesGetPath(t, r, cookie, "/settings")
}

func ajustesGetPath(t *testing.T, r *chi.Mux, cookie *http.Cookie, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func ajustesPostForm(t *testing.T, r *chi.Mux, cookie *http.Cookie, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestParsePanelsStr(t *testing.T) {
	p, w := parsePanelsStr("10 × 440 W")
	if p != 10 || w != 440 {
		t.Fatalf("parsePanelsStr = %d, %d (esperado 10, 440)", p, w)
	}
	p, w = parsePanelsStr("6 × 450W")
	if p != 6 || w != 450 {
		t.Fatalf("parsePanelsStr sin espacio = %d, %d", p, w)
	}
	p, w = parsePanelsStr("")
	if p != 0 || w != 0 {
		t.Fatalf("vacío = %d, %d", p, w)
	}
}

func TestUpdateStepIndex(t *testing.T) {
	if updateStepIndex("fetch") != 0 || updateStepIndex("download") != 1 ||
		updateStepIndex("verify") != 2 || updateStepIndex("install") != 3 ||
		updateStepIndex("restart") != 4 {
		t.Fatal("índices de pasos incorrectos")
	}
	if updateStepIndex("done") != -1 || updateStepIndex("unknown") != -1 {
		t.Fatal("pasos fuera de la lista deben dar -1")
	}
}

func TestEntityRows(t *testing.T) {
	topo := install.Normalize(install.TopologyInput{
		Inverters: []install.InverterInput{{Key: "solis", Name: "Solis", PowerID: "sensor.pv", EnergyID: "sensor.pv_e"}},
		Battery:   &install.BatteryConfig{Enabled: true, PowerID: "sensor.bat_p", SocID: "sensor.bat_soc", StateID: "sensor.bat_st"},
		Grid:      &install.GridConfig{Mode: "attrs", AttrsID: strPtr("sensor.scraper")},
		Consumption: &install.ConsumptionConfig{
			PowerIDs:  []string{"sensor.house_p"},
			EnergyIDs: []string{"sensor.house_e"},
		},
		Energy: &install.EnergyConfig{},
		Sun:    "sun.sun",
	}, install.GenericTopology)
	rows := entityRows(topo)
	var got []string
	for _, r := range rows {
		got = append(got, r.Desc)
	}
	// El perfil genérico añade weather/weather_temp.
	want := []string{"desc_inverter", "desc_inverter_energy", "desc_consumption", "desc_battery_power", "desc_solis_bateria_soc", "desc_battery_state", "desc_grid_attrs", "desc_sun", "desc_weather", "desc_weather_temp"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("entityRows = %v (esperado %v)", got, want)
	}
}

func strPtr(s string) *string { return &s }

func TestAuditWhenText(t *testing.T) {
	// 2026-10-23 18:04 local.
	ts := time.Date(2026, time.October, 23, 18, 4, 0, 0, time.Local).UnixMilli()
	if got := auditWhenText("es", ts); got != "23 oct 18:04" {
		t.Fatalf("es = %q", got)
	}
	if got := auditWhenText("en", ts); got != "23 Oct 18:04" {
		t.Fatalf("en = %q", got)
	}
}

func TestAjustesPageAdminSeesAdminSections(t *testing.T) {
	_, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")
	rec := ajustesGet(t, r, cookie)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"/settings/topology",                // editor de topología
		"/settings/extensions",              // extensiones
		`action="/settings/users"`,          // admin usuarios (form de creación)
		"/api/update/status",                // check de updates
		"/api/update/progress",              // polling de progreso
		"inv.0.name",                        // campo del inverter 0
		"bat.0.powerId",                     // baterías (cards bat.N.* desde #197)
		T("es", "admin.users.create"),       // crear usuario
		T("es", "update.dialog.downNotice"), // checkbox del diálogo de update
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q en la página admin", want)
		}
	}
}

func TestAjustesPageUserHidesAdminSections(t *testing.T) {
	_, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "pepe", "password2")
	rec := ajustesGet(t, r, cookie)
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, forbidden := range []string{"/settings/topology", "/settings/extensions", "/settings/users", "/api/update/status", "/settings/summary-time"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("un no-admin no debe ver %q", forbidden)
		}
	}
	if !strings.Contains(body, "/settings/profile") {
		t.Fatal("el perfil debe estar para todos")
	}
}

func TestAjustesTopologySaveRoundTrip(t *testing.T) {
	u, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")

	form := url.Values{
		"inv.count":           {"1"},
		"inv.0.key":           {"solis"},
		"inv.0.name":          {"Solis Editado"},
		"inv.0.model":         {"S5-EH1P5K-L"},
		"inv.0.panels":        {"10 × 440 W"},
		"inv.0.kwp":           {"4.4"},
		"inv.0.powerId":       {"sensor.solis_potencia_actual"},
		"inv.0.powerUnit":     {"kW"},
		"inv.0.energyCap":     {"35"},
		"inv.0.energyId":      {"sensor.solis_energia_hoy"},
		"inv.0.energyAcc":     {"sum"},
		"inv.0.hasBattery":    {"1"},
		"inv.0.batteryKwh":    {"5"},
		"battery.enabled":     {"1"},
		"battery.powerId":     {"sensor.solis_bateria_potencia"},
		"battery.capacityKwh": {"5.12"},
		"grid.mode":           {"attrs"},
		"grid.attrsId":        {"sensor.solis_scraper"},
		"cons.powerIds":       {"sensor.medidor_respaldo_power, sensor.vivienda_medidor_power"},
		"energy.gridImportId": {"sensor.energia_red_importada_solis"},
		"env.sun":             {"sun.sun"},
		"env.weather":         {"weather.forecast_casa"},
	}
	rec := ajustesPostForm(t, r, cookie, "/settings/topology", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d (esperado 303 PRG)", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "saved=topology") {
		t.Fatalf("Location = %q (esperado saved=topology)", loc)
	}

	topo := u.Install.Get()
	if topo.Inverters[0].Name != "Solis Editado" {
		t.Fatalf("nombre = %q", topo.Inverters[0].Name)
	}
	if !topo.Inverters[0].HasBattery || topo.Inverters[0].BatteryKwh != 5 {
		t.Fatalf("batería del inverter = %+v", topo.Inverters[0])
	}
	if !topo.Battery.Enabled || topo.Battery.CapacityKwh != 5.12 {
		t.Fatalf("batería = %+v", topo.Battery)
	}
	if len(topo.Consumption.PowerIDs) != 2 {
		t.Fatalf("powerIds = %v", topo.Consumption.PowerIDs)
	}
	// El fox del perfil base (posición 2) no se pierde: el form solo envía 1.
	if len(topo.Inverters) != 1 {
		t.Fatalf("inverters = %d (el form manda el listado completo)", len(topo.Inverters))
	}
	// La página renderiza el flag de guardado tras el PRG (el navegador
	// seguiría el redirect con la query).
	rec = ajustesGetPath(t, r, cookie, "/settings?saved=topology")
	if !strings.Contains(rec.Body.String(), T("es", "ajustes.topology.savedRestart")) {
		t.Fatal("falta el banner de guardado")
	}
}

func TestAjustesTopologyForbiddenForUser(t *testing.T) {
	_, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "pepe", "password2")
	form := url.Values{"inv.count": {"1"}, "inv.0.name": {"hack"}}
	rec := ajustesPostForm(t, r, cookie, "/settings/topology", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "err=forbidden") {
		t.Fatalf("Location = %q", loc)
	}
}

// TestAjustesTopologyRejectsInvalidKey: el form web debe aplicar la misma
// validación de claves que PUT /api/config (charset y longitud) antes de
// normalizar, y no debe tocar el KV con una clave inválida (#203).
func TestAjustesTopologyRejectsInvalidKey(t *testing.T) {
	u, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")

	before, _ := u.DB.KVGet("install_config")

	cases := []string{
		"x[(console.info(1),'x')]", // caracteres peligrosos
		"Solis",                    // mayúsculas fuera de charset
		"un-clave-mucho-demasiado-larga-para-el-limite",
	}
	for _, key := range cases {
		form := url.Values{
			"inv.count":     {"1"},
			"inv.0.key":     {key},
			"inv.0.name":    {"Inyección"},
			"inv.0.powerId": {"sensor.mal"},
		}
		rec := ajustesPostForm(t, r, cookie, "/settings/topology", form)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("key %q: status = %d", key, rec.Code)
		}
		loc := rec.Header().Get("Location")
		if !strings.Contains(loc, "err=topologyKey") {
			t.Fatalf("key %q: Location = %q (esperado err=topologyKey)", key, loc)
		}
		after, _ := u.DB.KVGet("install_config")
		if after != before {
			t.Fatalf("key %q: el KV cambió con una clave inválida", key)
		}
	}

	rec := ajustesGetPath(t, r, cookie, "/settings?err=topologyKey")
	if !strings.Contains(rec.Body.String(), T("es", "ajustes.topology.invalidKey")) {
		t.Fatal("falta el mensaje de clave inválida en la página")
	}
}

func TestAjustesProfileSave(t *testing.T) {
	u, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")
	form := url.Values{
		"display_name": {"Nacho B."},
		"email":        {"nacho@example.com"},
		"language":     {"en"},
	}
	rec := ajustesPostForm(t, r, cookie, "/settings/profile", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	// El idioma del perfil cambia el render de la página.
	rec = ajustesGet(t, r, cookie)
	if !strings.Contains(rec.Body.String(), `lang="en"`) {
		t.Fatal("la página debería renderizar en en tras guardar el perfil")
	}
	users, _ := u.DB.ListUsers()
	var nacho *db.UserView
	for i := range users {
		if users[i].Username == "nacho" {
			nacho = &users[i]
		}
	}
	if nacho == nil || nacho.DisplayName == nil || *nacho.DisplayName != "Nacho B." {
		t.Fatalf("display_name no guardado: %+v", nacho)
	}
}

func TestAjustesPasswordMismatchRejected(t *testing.T) {
	_, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")
	form := url.Values{"current": {"password1"}, "password": {"newpass1"}, "confirm": {"newpass2"}}
	rec := ajustesPostForm(t, r, cookie, "/settings/password", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "err=password") {
		t.Fatalf("Location = %q", loc)
	}
}

func TestAjustesUserCreateAndDelete(t *testing.T) {
	_, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")

	form := url.Values{"username": {"marta"}, "password": {"secret1"}, "language": {"es"}, "role": {"user"}}
	rec := ajustesPostForm(t, r, cookie, "/settings/users", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create status = %d", rec.Code)
	}

	// La nueva usuaria aparece en la página y NO puede borrar a nadie.
	adminCookie := cookie
	listRec := ajustesGet(t, r, adminCookie)
	if !strings.Contains(listRec.Body.String(), "marta") {
		t.Fatal("marta no aparece en la lista")
	}

	martaCookie := doLoginAs(t, r, "marta", "secret1")
	delForm := url.Values{"confirm": {"1"}}
	rec = ajustesPostForm(t, r, martaCookie, "/settings/users/whatever/delete", delForm)
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "err=forbidden") {
		t.Fatalf("delete sin admin debe dar forbidden, Location = %q", loc)
	}
}

// TestAdminCannotChangeOwnRoleOrDeleteSelf: el guard comparaba username con id
// del objetivo y nunca casaba, así que el POST manual (role=user) o un DELETE
// sobre tu propio id se aplicaban.
func TestAdminCannotChangeOwnRoleOrDeleteSelf(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "users.db"))
	if err != nil {
		t.Fatalf("db: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	_, router := buildChargerUI(t, d, extensions.NewStore(), extensions.New(extensions.NewStore(), d, nil))

	me, err := d.GetUserByUsername("nacho")
	if err != nil || me == nil {
		t.Fatalf("usuario: %v", err)
	}
	cookie := sessionCookie(t, doLogin(t, router, "nacho", "password1"))

	// Cambio de rol sobre uno mismo: se ignora.
	req := httptest.NewRequest("POST", "/settings/users/"+me.ID, strings.NewReader("role=user"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if after, _ := d.GetUserByID(me.ID); after == nil || after.Role != "admin" {
		t.Fatalf("se cambió el rol a uno mismo: %+v", after)
	}

	// Borrado sobre uno mismo: rechazado.
	req = httptest.NewRequest("POST", "/settings/users/"+me.ID+"/delete", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if after, _ := d.GetUserByID(me.ID); after == nil {
		t.Fatal("se borró a sí mismo")
	}
}

// El editor envía bat.N.* con bat.count: dos baterías se guardan como lista y
// la primera sigue siendo Topology.Battery (#197).
func TestAjustesTopologyMultipleBatteries(t *testing.T) {
	u, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")

	form := url.Values{
		"inv.count":         {"1"},
		"inv.0.key":         {"solis"},
		"inv.0.powerId":     {"sensor.solis_potencia_actual"},
		"inv.0.powerUnit":   {"kW"},
		"inv.0.energyId":    {"sensor.solis_energia_hoy"},
		"inv.0.energyAcc":   {"sum"},
		"bat.count":         {"2"},
		"bat.0.enabled":     {"1"},
		"bat.0.powerId":     {"sensor.solis_bateria_potencia"},
		"bat.0.socId":       {"sensor.solis_bateria_soc"},
		"bat.0.capacityKwh": {"5.12"},
		"bat.1.enabled":     {"1"},
		"bat.1.powerId":     {"sensor.bat_extra_potencia"},
		"bat.1.socId":       {"sensor.bat_extra_soc"},
		"bat.1.capacityKwh": {"10"},
		"grid.mode":         {"attrs"},
		"grid.attrsId":      {"sensor.solis_scraper"},
		"env.sun":           {"sun.sun"},
	}
	rec := ajustesPostForm(t, r, cookie, "/settings/topology", form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d (esperado 303 PRG)", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "saved=topology") {
		t.Fatalf("Location = %q (esperado saved=topology)", loc)
	}

	topo := u.Install.Get()
	if len(topo.Batteries) != 2 {
		t.Fatalf("batteries = %d (esperado 2)", len(topo.Batteries))
	}
	if !topo.Batteries[1].Enabled || topo.Batteries[1].PowerID != "sensor.bat_extra_potencia" || topo.Batteries[1].CapacityKwh != 10 {
		t.Fatalf("segunda batería = %+v", topo.Batteries[1])
	}
	if topo.Battery.PowerID != topo.Batteries[0].PowerID || topo.Battery.CapacityKwh != 5.12 {
		t.Fatalf("battery = %+v (debe ser la primera)", topo.Battery)
	}
}

func TestAjustesResumenHora(t *testing.T) {
	u, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")

	// La página muestra el campo con el valor por defecto.
	body := ajustesGet(t, r, cookie).Body.String()
	if !strings.Contains(body, `action="/settings/summary-time"`) || !strings.Contains(body, `value="00:05"`) {
		t.Fatal("falta el campo de hora del resumen diario")
	}

	// Guardar una hora válida.
	rec := ajustesPostForm(t, r, cookie, "/settings/summary-time", url.Values{"hora": {"7:15"}})
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "saved=resumenhora") {
		t.Fatalf("redirect = %q (esperado saved=resumenhora)", loc)
	}
	hora, _ := u.DB.KVGet(alerts.KVResumenHora)
	if hora != "07:15" {
		t.Fatalf("kv = %q (esperado 07:15)", hora)
	}

	// Una hora inválida no toca el valor guardado.
	rec = ajustesPostForm(t, r, cookie, "/settings/summary-time", url.Values{"hora": {"25:00"}})
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "err=resumenhora") {
		t.Fatalf("redirect = %q (esperado err=resumenhora)", loc)
	}
	if hora, _ := u.DB.KVGet(alerts.KVResumenHora); hora != "07:15" {
		t.Fatalf("kv tras inválida = %q", hora)
	}

	// Y la página ya pinta la hora guardada.
	if body := ajustesGet(t, r, cookie).Body.String(); !strings.Contains(body, `value="07:15"`) {
		t.Fatal("la página no pinta la hora guardada")
	}
}

// Las pestañas del perfil (Contraseña y Notificaciones) dependen de
// peer-checked/<nombre>:block en el panel, así que el checkbox tiene que llevar
// la clase peer/<nombre>. Sin ella el panel no se muestra nunca.
func TestAjustesPerfilTabsSonAlcanzables(t *testing.T) {
	_, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")
	body := ajustesGet(t, r, cookie).Body.String()

	for _, par := range [][2]string{
		{"sr-only peer/pwd", "peer-checked/pwd:block"},
		{"sr-only peer/notif", "peer-checked/notif:block"},
	} {
		if !strings.Contains(body, par[0]) {
			t.Fatalf("el checkbox no lleva la clase %q: el panel no se abre", par[0])
		}
		if !strings.Contains(body, par[1]) {
			t.Fatalf("falta el panel %q", par[1])
		}
	}
}

// Cerrar sesión pide confirmación: el botón visible no envía nada, solo
// despliega la fila con Sí/No.
func TestAjustesLogoutPideConfirmacion(t *testing.T) {
	_, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")
	body := ajustesGet(t, r, cookie).Body.String()

	for _, want := range []string{
		`data-signals="{logoutAsk:false}"`,
		`data-on:click="$logoutAsk = true"`,
		`data-show="$logoutAsk"`,
		`action="/logout"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("falta %q: el cierre de sesión no está tras confirmación", want)
		}
	}
	if strings.Contains(body, `onsubmit`) {
		t.Fatal("no debe usarse el confirm nativo")
	}
}

// La unidad de los sensores de red se guarda y se vuelve a pintar (#237).
func TestAjustesTopologyGridUnitRoundTrip(t *testing.T) {
	u, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "nacho", "password1")

	form := url.Values{
		"inv.count":           {"1"},
		"inv.0.key":           {"solis"},
		"inv.0.name":          {"Solis"},
		"inv.0.powerId":       {"sensor.solis_potencia_actual"},
		"inv.0.powerUnit":     {"kW"},
		"inv.0.energyCap":     {"35"},
		"inv.0.energyId":      {"sensor.solis_energia_hoy"},
		"inv.0.energyAcc":     {"sum"},
		"battery.enabled":     {"1"},
		"battery.powerId":     {"sensor.solis_bateria_potencia"},
		"battery.capacityKwh": {"5.12"},
		"grid.mode":           {"sensor"},
		"grid.sensorId":       {"sensor.inversor_solis_a8c4a3_red_potencia"},
		"grid.powerUnit":      {"W"},
		"cons.powerIds":       {"sensor.medidor_respaldo_power"},
		"env.sun":             {"sun.sun"},
	}
	rec := ajustesPostForm(t, r, cookie, "/settings/topology", form)
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "saved=topology") {
		t.Fatalf("Location = %q (esperado saved=topology)", loc)
	}
	if got := u.Install.Get().Grid.PowerUnit; got != "W" {
		t.Fatalf("unidad guardada = %q (esperado W)", got)
	}

	body := ajustesGet(t, r, cookie).Body.String()
	if !strings.Contains(body, `value="W" selected`) {
		t.Fatal("la página no marca W en la unidad de red")
	}

	// Sin el campo (editor React antiguo) se conserva lo guardado.
	form.Del("grid.powerUnit")
	ajustesPostForm(t, r, cookie, "/settings/topology", form)
	if got := u.Install.Get().Grid.PowerUnit; got != "W" {
		t.Fatalf("unidad tras guardar sin el campo = %q (esperado W)", got)
	}

	// Un valor inventado cae a automático en vez de guardarse.
	form.Set("grid.powerUnit", "caballos")
	ajustesPostForm(t, r, cookie, "/settings/topology", form)
	if got := u.Install.Get().Grid.PowerUnit; got != "" {
		t.Fatalf("unidad basura = %q (esperado vacío)", got)
	}
}

// TestEntityRowsListsTheBatteryDetailEntities covers the other half of #341:
// once cycles, health and temperature can be configured and are read on every
// live tick, a list that calls itself "entidades que se leen" has to show them,
// or the settings page lies by omission in the same way the cards used to lie
// by invention.
//
// It also pins a defect found next to it: a second battery emits the role
// battery_power_1, the exact switch in descKeyFor sent it to the default and
// the extra pack's power entity was described as house consumption.
func TestEntityRowsListsTheBatteryDetailEntities(t *testing.T) {
	topo := install.Normalize(install.TopologyInput{
		Inverters: []install.InverterInput{{Key: "solis", Name: "Solis", PowerID: "sensor.pv"}},
		Batteries: []install.BatteryConfig{
			{
				Enabled: true, PowerID: "sensor.bat_p", SocID: "sensor.bat_soc",
				CyclesID: "sensor.bat_cycles", HealthID: "sensor.bat_soh",
				TemperatureID: "sensor.bat_temp",
			},
			{Enabled: true, PowerID: "sensor.bat2_p", SocID: "sensor.bat2_soc"},
		},
		Grid:        &install.GridConfig{Mode: "attrs", AttrsID: strPtr("sensor.scraper")},
		Consumption: &install.ConsumptionConfig{PowerIDs: []string{"sensor.house_p"}},
		Energy:      &install.EnergyConfig{},
		Sun:         "sun.sun",
	}, install.GenericTopology)

	byEntity := map[string]string{}
	for _, r := range entityRows(topo) {
		byEntity[r.Entity] = r.Desc
	}

	for entity, want := range map[string]string{
		"sensor.bat_cycles": "desc_battery_cycles",
		"sensor.bat_soh":    "desc_battery_health",
		"sensor.bat_temp":   "desc_battery_temperature",
	} {
		got, ok := byEntity[entity]
		if !ok {
			t.Fatalf("%s no aparece en la lista de entidades que se leen", entity)
		}
		if got != want {
			t.Fatalf("%s descrito como %q, esperado %q", entity, got, want)
		}
	}

	// La segunda batería lleva sufijo en el rol y no por eso es consumo.
	if got := byEntity["sensor.bat2_p"]; got != "desc_battery_power" {
		t.Fatalf("la potencia de la segunda batería se describe como %q, esperado desc_battery_power", got)
	}
	if got := byEntity["sensor.bat2_soc"]; got != "desc_solis_bateria_soc" {
		t.Fatalf("el soc de la segunda batería se describe como %q", got)
	}

	// Y las tres descripciones existen en los tres idiomas. Medido sobre el
	// fichero, no con T: al faltar una clave en un idioma T cae al siguiente y
	// devuelve texto, así que preguntar por la traducción no puede detectar un
	// hueco (comprobado borrando la clave china: T seguía respondiendo).
	for _, lang := range []string{"es", "en", "zh-CN"} {
		raw, err := os.ReadFile(filepath.Join("locales", lang, "translation.json"))
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		var tree map[string]any
		if err := json.Unmarshal(raw, &tree); err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		ajustes, _ := tree["ajustes"].(map[string]any)
		conn, _ := ajustes["connection"].(map[string]any)
		for _, key := range []string{"desc_battery_cycles", "desc_battery_health", "desc_battery_temperature"} {
			s, ok := conn[key].(string)
			if !ok || strings.TrimSpace(s) == "" {
				t.Fatalf("%s: falta ajustes.connection.%s", lang, key)
			}
		}
	}
}

// The auto-update switch writes the file the weekly timer reads, and only an
// admin may flip it.
func TestAjustesAutoUpdateSwitch(t *testing.T) {
	u, r := ajustesTestUI(t)
	u.DataDir = t.TempDir()
	off := filepath.Join(u.DataDir, ".auto-update-off")

	admin := doLoginAs(t, r, "nacho", "password1")
	if body := ajustesGet(t, r, admin).Body.String(); !strings.Contains(body, `action="/settings/auto-update"`) || !strings.Contains(body, `name="enabled" value="0"`) {
		t.Fatal("el interruptor debe salir activado por defecto")
	}
	ajustesPostForm(t, r, admin, "/settings/auto-update", url.Values{"enabled": {"0"}})
	if _, err := os.Stat(off); err != nil {
		t.Fatalf("desactivar debe crear %s: %v", off, err)
	}
	if body := ajustesGet(t, r, admin).Body.String(); !strings.Contains(body, `name="enabled" value="1"`) {
		t.Fatal("tras desactivarlo el interruptor debe ofrecer activarlo")
	}
	ajustesPostForm(t, r, admin, "/settings/auto-update", url.Values{"enabled": {"1"}})
	if _, err := os.Stat(off); !os.IsNotExist(err) {
		t.Fatal("activar debe borrar el fichero")
	}

	user := doLoginAs(t, r, "pepe", "password2")
	ajustesPostForm(t, r, user, "/settings/auto-update", url.Values{"enabled": {"0"}})
	if _, err := os.Stat(off); err == nil {
		t.Fatal("un usuario sin rol admin no puede desactivarlo")
	}
}

// Mixed arrays: "14 × 450 W + 10 × 550 W" is 24 panels (#403).
func TestParsePanelGroupsMixed(t *testing.T) {
	g := parsePanelGroups("14 × 450 W + 10 × 550 W")
	if len(g) != 2 || g[0] != (panelGroup{14, 450}) || g[1] != (panelGroup{10, 550}) {
		t.Fatalf("groups = %+v", g)
	}
	if p, w := parsePanelsStr("14 x 450W + 10x550 W"); p != 24 || w != 0 {
		t.Fatalf("parsePanelsStr mixto = %d, %d (esperado 24, 0)", p, w)
	}
	if got := panelsText("es", g); got != "24 placas · 14 × 450 W + 10 × 550 W" {
		t.Fatalf("panelsText = %q", got)
	}
	if got := panelsText("es", parsePanelGroups("10 × 440 W")); got != "10 placas × 440 W" {
		t.Fatalf("panelsText simple = %q", got)
	}
}

// Settings cards take the inverter's chart colour and the total its own green,
// never the undefined var(--brand) that rendered black (#402).
func TestInstallCardsColours(t *testing.T) {
	cards := buildInstallCards("es", install.Topology{Inverters: []install.Inverter{{Key: "deye", Kwp: 11.8}, {Key: "solis"}}})
	if cards[0].Color != "var(--c-inv0)" || cards[1].Color != "var(--c-solis)" || cards[2].Color != "var(--c-total)" {
		t.Fatalf("colores = %q %q %q", cards[0].Color, cards[1].Color, cards[2].Color)
	}
	css, err := os.ReadFile(filepath.Join("assets", "css", "app.css"))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"--c-total:", "--ct-total:"} {
		if !strings.Contains(string(css), v) {
			t.Fatalf("app.css no define %s", v)
		}
	}
	for _, f := range []string{"ajustes.templ", "hub.templ", "ajustes.go"} {
		b, _ := os.ReadFile(f)
		if strings.Contains(string(b), "var(--brand)") {
			t.Fatalf("%s usa var(--brand), que no existe", f)
		}
	}
}

// The daily summary time is global: only an admin may change it.
func TestAjustesResumenHoraForbiddenForUser(t *testing.T) {
	u, r := ajustesTestUI(t)
	cookie := doLoginAs(t, r, "pepe", "password2")
	rec := ajustesPostForm(t, r, cookie, "/settings/summary-time", url.Values{"hora": {"03:33"}})
	if loc := rec.Header().Get("Location"); !strings.Contains(loc, "err=forbidden") {
		t.Fatalf("Location = %q", loc)
	}
	if hora, _ := u.DB.KVGet(alerts.KVResumenHora); hora != "" {
		t.Fatalf("kv = %q, want it untouched", hora)
	}
}

// Setting the password of another user signs that user out everywhere. An
// admin who sets their own keeps the session in use and closes the others.
func TestAjustesUserPasswordClosesSessions(t *testing.T) {
	u, r := ajustesTestUI(t)
	admin := doLoginAs(t, r, "nacho", "password1")
	adminOther := doLoginAs(t, r, "nacho", "password1")
	user := doLoginAs(t, r, "pepe", "password2")

	signedIn := func(c *http.Cookie) bool {
		req := httptest.NewRequest(http.MethodGet, "/settings", nil)
		req.AddCookie(c)
		return u.Auth.SessionIDFromCookie(req) != nil
	}
	setPassword := func(username string) {
		t.Helper()
		usr, err := u.DB.GetUserByUsername(username)
		if err != nil || usr == nil {
			t.Fatalf("user %s: %v", username, err)
		}
		rec := ajustesPostForm(t, r, admin, "/settings/users/"+usr.ID, url.Values{"password": {"newpassword"}})
		if loc := rec.Header().Get("Location"); !strings.Contains(loc, "saved=users") {
			t.Fatalf("Location = %q", loc)
		}
	}

	setPassword("pepe")
	if signedIn(user) {
		t.Fatal("the user's old session is still valid")
	}
	if !signedIn(admin) || !signedIn(adminOther) {
		t.Fatal("changing another user's password closed the admin's sessions")
	}
	setPassword("nacho")
	if !signedIn(admin) {
		t.Fatal("the admin lost the session in use")
	}
	if signedIn(adminOther) {
		t.Fatal("the admin's other session is still valid")
	}
}
