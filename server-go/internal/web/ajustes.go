package web

import (
	"encoding/json"
	"errors"
	langpkg "helios-server/internal/lang"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/go-chi/chi/v5"

	"github.com/starfederation/datastar-go/datastar"

	"helios-server/internal/alerts"
	"helios-server/internal/auth"
	"helios-server/internal/db"
	"helios-server/internal/extensions"
	"helios-server/internal/install"
	"helios-server/internal/push"
	"helios-server/internal/solar"
	"helios-server/internal/update"
	"helios-server/internal/version"
)

// processStart feeds the "Acerca de" uptime (same as the API's system info).
var processStart = time.Now()

// /settings page (port of Ajustes.tsx + TopologyEditor.tsx, phases 5).
//
// Data flows (same services in process as the JSON API - the API itself is
// untouched):
//   - Topology editor: standard HTML form POST to /settings/topology. The
//     wrapper validates with install.Normalize (the exact validation of PUT
//     /api/config), merges the "topology" key into the existing install_config
//     KV and redirects (PRG). Inline errors come back via ?err=topology.
//   - Extensions/BYD config: form POST to /settings/extensions, validated with
//     extensions.NormalizeConfig against the same GenericExtensions profile as
//     PUT /api/extensions.
//   - BYD actions: Datastar @post to the EXISTING /api/byd/action (same
//     whitelist) like the charger page actions.
//   - Update: check button + Datastar @get('/api/update/status'); the "update
//     now" flow posts to the EXISTING /api/update/apply and polls
//     /api/update/progress with data-on-interval (the raw SSE stream has a
//     foreign event format). No custom JS.
//   - Profile/password/users/audit: form POSTs to small wrappers calling the
//     same services in process (Auth.ChangeOwnPassword, Auth.RegisterUser,
//     DB.UpdateUser and the same user-table statements as the API handlers).
//   - Push: preferences toggle via wrapper (DB.SetPreference). The web-push
//     subscription itself needs a service worker + pushManager (browser API):
//     the current subscription state is rendered, the subscribe button is
//     deferred to the phase 6 PWA work.
//
// Deferred (needs client-side JS or is phase 6 scope, see report):
//   - Charger image upload (FileReader + canvas resize).
//   - Municipality autocomplete for the location field (fetch + dropdown) and
//     the localStorage-only settings (install name, location, prices,
//     accent/density/reduce-motion theme knobs): they have no server endpoint
//     in the React app either (localStorage only).
//   - PWA install prompt (beforeinstallprompt browser event).

// ── View types ──────────────────────────────────────────────────────────────

type invCardView struct {
	Name        string
	KwpText     string
	HasPanels   bool
	PanelsText  string
	HasBattery  bool
	BatteryText string
	Color       string
	IsTotal     bool
}

type entityRowView struct {
	Entity string
	Desc   string
}

type chargerFormView struct {
	Idx                  int
	Key                  string
	Name                 string
	PowerID              string
	PowerUnit            string
	EnergyTotalID        string
	EnergyDivisor        string
	EnergySessionID      string
	StateID              string
	TempID               string
	SwitchID             string
	SwitchOnOption       string
	SwitchOffOption      string
	AmpID                string
	ImageURL             string
	ChargingStates       string
	ConnectedStates      string
	ChargerInHouseMeters bool
	CanRemove            bool
	NamePlaceholder      string
}

type bydActionView struct {
	Action string
	Label  string
	// ClickExpr is the Datastar @post expression.
	ClickExpr string
	IsToggle  bool
}

type pushPrefView struct {
	Tipo    string
	Label   string
	Enabled bool
}

type langOption struct {
	Code string
	Name string
	Flag string
}

// profileLanguages mirrors the React selector (no "auto": the server resolves
// the language from the profile).
func profileLanguages() []langOption {
	return []langOption{
		{"es", "Español", "🇪🇸"},
		{"en", "English", "🇬🇧"},
		{"zh-CN", "简体中文", "🇨🇳"},
	}
}

type userRowView struct {
	ID       string
	Username string
	Role     string
	RoleText string
	Language string
	IsMe     bool
	IsAdmin  bool
}

type auditRowView struct {
	When   string
	Actor  string
	Action string
}

// tokenRowView is one API token as shown in Settings (issue #221). The secret
// is never part of it: only the prefix is displayed after creation.
type tokenRowView struct {
	ID      string
	Name    string
	Prefix  string
	Scopes  string
	Created string
	LastUse string
	Owner   string
	Revoked bool
}

type updateStepView struct {
	Key   string
	Label string
}

type ajustesView struct {
	HubOnly bool
	pageProps
	IsAdmin bool

	Saved string // PRG flag: topology|extensions|profile|password|users|push
	Err   string // PRG flag: section of the failed save

	// Installación (read-only cards from the resolved topology).
	InvCards []invCardView

	// Conexión.
	HAOk      bool
	Entities  []entityRowView
	Topo      install.Topology
	TopoCount int
	// DailyCounters: inversores (por índice) con un contador diario configurado
	// como acumulado creciente. El histórico ya lo corrige; aquí se avisa.
	DailyCounters map[int]bool

	// Extensiones + BYD.
	ExtEnabled     bool
	ChargerEnabled bool
	BydEnabled     bool
	Chargers       []chargerFormView
	ChargerSel     int // pestaña activa del panel del cargador
	BydActions     []bydActionView
	BydValues      map[string]string

	// Push.
	PushConfigured bool
	PushSubscribed bool
	PushPrefs      []pushPrefView
	// ResumenHora es la hora del informe diario (día natural completo). Es
	// global, así que solo la edita un admin.
	ResumenHora string

	// Perfil.
	DisplayName string
	Email       string
	ProfileLang string
	Languages   []langOption

	// Tokens de API (issue #221). NewToken solo se rellena en el render
	// inmediatamente posterior a la creación: se muestra una vez y no se guarda.
	Tokens   []tokenRowView
	NewToken string
	TokenErr string

	// Admin.
	Users []userRowView
	MeID  string
	Audit []auditRowView

	// Update (admin).
	UpdateRunning bool
	// AutoUpdate: the weekly timer may apply releases (Sunday 03:00).
	AutoUpdate  bool
	UpdateStep  string
	UpdatePct   int
	UpdateSteps []updateStepView

	// Instalación (nombre y ubicación del dispositivo; viven en KV).
	InstallName     string
	InstallLocation string
	SunNote         string

	// Precios (energía).
	PriceImport string
	PriceExport string
	Co2Factor   string

	// Acerca de.
	GoVersion   string
	UptimeText  string
	RepoVersion string
}

var ajustesSteps = []string{"fetch", "download", "verify", "install", "restart"}

// updateStepIndex maps a progress step to its position (-1 unknown, and
// "done" maps after the last one).
func updateStepIndex(step string) int {
	for i, s := range ajustesSteps {
		if s == step {
			return i
		}
	}
	return -1
}

// parsePanelsStr ports the React parsePanels("10 × 440 W"). Uses Fields so
// the multi-byte "×" separator is never split mid-rune.
func parsePanelsStr(s string) (panels, watts int) {
	groups := parsePanelGroups(s)
	for i, g := range groups {
		panels += g.Count
		if i == 0 {
			watts = g.Watts
		} else if g.Watts != watts {
			watts = 0
		}
	}
	return panels, watts
}

// panelGroup is one run of identical panels: "14 × 450 W".
type panelGroup struct{ Count, Watts int }

// parsePanelGroups reads the panels field, which may mix models joined with
// "+": "14 × 450 W + 10 × 550 W" (#403). A group without a count is skipped.
func parsePanelGroups(s string) []panelGroup {
	var out []panelGroup
	for _, part := range strings.Split(s, "+") {
		m := panelGroupRe.FindStringSubmatch(part)
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[1])
		w, _ := strconv.Atoi(m[2])
		if n > 0 {
			out = append(out, panelGroup{Count: n, Watts: w})
		}
	}
	return out
}

// panelGroupRe: "14 × 450 W", "6 x 450W", "10x550".
var panelGroupRe = regexp.MustCompile(`^\s*(\d+)\s*[xX×*]\s*(\d+)`)

// panelsText is the card line: one group reads "10 placas × 440 W", several
// read "24 placas · 14 × 450 W + 10 × 550 W".
func panelsText(lang string, groups []panelGroup) string {
	total := 0
	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		total += g.Count
		parts = append(parts, strconv.Itoa(g.Count)+" × "+strconv.Itoa(g.Watts)+" W")
	}
	if len(groups) == 1 {
		return T(lang, "ajustes.install.panels", map[string]string{"count": strconv.Itoa(total), "watts": strconv.Itoa(groups[0].Watts)})
	}
	return T(lang, "ajustes.install.panelsMixed", map[string]string{"count": strconv.Itoa(total), "groups": strings.Join(parts, " + ")})
}

// f2s formats a float for a form value without trailing zeros.
func f2s(v float64) string {
	if v == 0 {
		return ""
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	return s
}

// decimalPrice formats a price float for a form value with a comma decimal
// separator (the local page and the hub must render the same).
func decimalPrice(v float64) string {
	return strings.Replace(strconv.FormatFloat(v, 'f', -1, 64), ".", ",", 1)
}

// csvJoin/parseCsvForm port the React arrToCsv/csvToArr round-trip.
func csvJoin(a []string) string {
	return strings.Join(a, ", ")
}

func parseCsvForm(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// descKeyFor ports the ConnectionSection role -> i18n key mapping.
func descKeyFor(role, name string) string {
	// A second battery emits battery_power_1 and the exact switch below sent it
	// to the default, so the extra pack's power entity was described as house
	// consumption. The suffix only numbers the pack, it does not change what
	// the entity is.
	if i := strings.LastIndex(role, "_"); i > 0 && strings.HasPrefix(role, "battery_") {
		if _, err := strconv.Atoi(role[i+1:]); err == nil {
			role = role[:i]
		}
	}
	switch role {
	case "inverter":
		return "desc_inverter"
	case "inverter_energy":
		return "desc_inverter_energy"
	case "battery_power":
		return "desc_battery_power"
	case "battery_soc":
		return "desc_solis_bateria_soc"
	case "battery_state":
		return "desc_battery_state"
	case "battery_cycles":
		return "desc_battery_cycles"
	case "battery_health":
		return "desc_battery_health"
	case "battery_temperature":
		return "desc_battery_temperature"
	case "battery_voltage":
		return "desc_battery_voltage"
	case "grid_sensor":
		return "desc_grid_sensor"
	case "grid_attrs":
		return "desc_grid_attrs"
	case "grid_import":
		return "desc_grid_import"
	case "grid_export":
		return "desc_grid_export"
	case "inverter_status":
		return "desc_inverter_status"
	case "sun":
		return "desc_sun"
	case "weather":
		return "desc_weather"
	case "weather_temp":
		return "desc_weather_temp"
	}
	return "desc_consumption"
}

// dailyCounters returns the inverters read as an ever-growing counter whose
// history entity was seen to reset every day.
func dailyCounters(t install.Topology, resets func(string) bool) map[int]bool {
	out := map[int]bool{}
	for i, inv := range t.Inverters {
		if inv.EnergyAcc == install.AccSum {
			continue
		}
		ids := inv.DeepIDs
		if len(ids) == 0 {
			ids = []string{inv.EnergyID}
		}
		for _, id := range ids {
			if id != "" && resets(id) {
				out[i] = true
			}
		}
	}
	return out
}

// entityRows replicates the rows of GET /api/install (handleGetInstall).
func entityRows(t install.Topology) []entityRowView {
	var rows []entityRowView
	add := func(role, entity, name string) {
		rows = append(rows, entityRowView{Entity: entity, Desc: descKeyFor(role, name)})
	}
	for _, inv := range t.Inverters {
		add("inverter", inv.PowerID, inv.Name)
		if inv.EnergyID != "" {
			add("inverter_energy", inv.EnergyID, inv.Name)
		}
	}
	for _, id := range t.Consumption.PowerIDs {
		add("consumption", id, "")
	}
	// Primera batería con roles sin sufijo (compat), extras con _N.
	for i, b := range t.BatteryList() {
		if !b.Enabled {
			continue
		}
		suf := ""
		if i > 0 {
			suf = "_" + strconv.Itoa(i)
		}
		if b.PowerID != "" {
			add("battery_power"+suf, b.PowerID, "")
		}
		if b.SocID != "" {
			add("battery_soc"+suf, b.SocID, "")
		}
		if b.StateID != "" {
			add("battery_state"+suf, b.StateID, "")
		}
		// The detail readings of #341 are read like any other entity, so they
		// belong in the list that claims to show which entities are read.
		if b.CyclesID != "" {
			add("battery_cycles"+suf, b.CyclesID, "")
		}
		if b.HealthID != "" {
			add("battery_health"+suf, b.HealthID, "")
		}
		if b.TemperatureID != "" {
			add("battery_temperature"+suf, b.TemperatureID, "")
		}
		if b.VoltageID != "" {
			add("battery_voltage"+suf, b.VoltageID, "")
		}
	}
	if t.Grid.Mode == "attrs" {
		if t.Grid.AttrsID != nil {
			add("grid_attrs", *t.Grid.AttrsID, "")
		}
	} else {
		if t.Grid.SensorID != nil {
			add("grid_sensor", *t.Grid.SensorID, "")
		}
		if t.Grid.ImportID != nil {
			add("grid_import", *t.Grid.ImportID, "")
		}
		if t.Grid.ExportID != nil {
			add("grid_export", *t.Grid.ExportID, "")
		}
	}
	if t.StatusAttrsID != nil {
		add("inverter_status", *t.StatusAttrsID, "")
	}
	add("sun", t.Sun, "")
	if t.Weather != "" {
		add("weather", t.Weather, "")
	}
	if t.WeatherTemp != "" {
		add("weather_temp", t.WeatherTemp, "")
	}
	return rows
}

// buildInvCards ports InstallationSection's inverter cards.
func buildInstallCards(lang string, t install.Topology) []invCardView {
	cards := make([]invCardView, 0, len(t.Inverters)+1)
	var totalKwp float64
	totalPanels := 0
	pal := newPalette()
	for i, inv := range t.Inverters {
		groups := parsePanelGroups(inv.Panels)
		panels, _ := parsePanelsStr(inv.Panels)
		totalKwp += inv.Kwp
		totalPanels += panels
		c := invCardView{
			// Paridad con el React: name = model || name.
			Name:    inv.Model,
			KwpText: formatNumber(lang, inv.Kwp, 1),
			// The same colour the inverter has in the charts (#402).
			Color: InverterColor(inv.Key, pal, i),
		}
		if c.Name == "" {
			c.Name = inv.Name
		}
		if panels > 0 {
			c.HasPanels = true
			c.PanelsText = panelsText(lang, groups)
		}
		if inv.HasBattery {
			c.HasBattery = true
			// El perfil de instalación no trae marca de batería: "Batería · 5,0 kWh"
			// (antes salía "Batería Batería").
			c.BatteryText = T(lang, "ajustes.install.batterySize", map[string]string{
				"label": T(lang, "common.battery"),
				"kwh":   formatNumber(lang, inv.BatteryKwh, 1),
			})
		}
		cards = append(cards, c)
	}
	cards = append(cards, invCardView{
		Name:       T(lang, "ajustes.install.totalLabel"),
		KwpText:    formatNumber(lang, totalKwp, 1),
		Color:      "var(--c-total)",
		IsTotal:    true,
		HasPanels:  totalPanels > 0,
		PanelsText: strconv.Itoa(totalPanels) + " " + T(lang, "ajustes.install.panelsShort"),
	})
	return cards
}

// buildChargerForms maps the extension config to the per-charger form fields.
func buildChargerForms(cfg extensions.Config, lang string) []chargerFormView {
	out := make([]chargerFormView, 0, len(cfg.CarCharger.Chargers))
	for i := range cfg.CarCharger.Chargers {
		c := &cfg.CarCharger.Chargers[i]
		name := c.Name
		if name == "" {
			name = T(lang, "ajustes.extensions.chargerN", map[string]string{"n": strconv.Itoa(i + 1)})
		}
		out = append(out, chargerFormView{
			Idx:                  i,
			Key:                  c.Key,
			Name:                 name,
			PowerID:              c.PowerID,
			PowerUnit:            string(c.PowerUnit),
			EnergyTotalID:        c.EnergyTotalID,
			EnergyDivisor:        strconv.Itoa(c.EnergyDivisor),
			EnergySessionID:      c.EnergySessionID,
			StateID:              c.StateID,
			TempID:               c.TempID,
			SwitchID:             c.SwitchID,
			SwitchOnOption:       c.SwitchOnOption,
			SwitchOffOption:      c.SwitchOffOption,
			AmpID:                c.AmpID,
			ImageURL:             c.ImageURL,
			ChargingStates:       csvJoin(c.ChargingStates),
			ConnectedStates:      csvJoin(c.ConnectedStates),
			ChargerInHouseMeters: c.ChargerInHouseMeters,
			CanRemove:            len(cfg.CarCharger.Chargers) > 1,
			NamePlaceholder:      name,
		})
	}
	return out
}

// bydPressActions are the whitelisted press actions shown as buttons (only
// rendered when the corresponding entity is configured). BYD is the personal
// overlay module: its labels are Spanish literals (no i18n keys exist in the
// shared catalogs, which are synced from the React app).
func bydPressActions(lang string) []bydActionView {
	_ = lang
	return []bydActionView{
		{Action: "start_charging", Label: "Iniciar carga"},
		{Action: "stop_charging", Label: "Detener carga"},
		{Action: "force_poll", Label: "Forzar sondeo"},
		{Action: "flash_lights", Label: "Luces"},
		{Action: "find_car", Label: "Buscar coche"},
	}
}

// bydFieldLabels are the form labels of the BYD fields (Spanish literals,
// same reason as bydPressActions).
var bydFieldLabels = map[string]string{
	"name":           "Nombre",
	"socId":          "Entidad SOC",
	"rangeId":        "Entidad autonomía",
	"odometerId":     "Entidad cuentakilómetros",
	"batteryPowerId": "Entidad potencia batería",
	"chargingId":     "Entidad cargando",
	"pluggedId":      "Entidad enchufado",
	"onlineId":       "Entidad online",
	"lockedId":       "Entidad cerrado",
	"startChargeId":  "Entidad iniciar carga",
	"stopChargeId":   "Entidad detener carga",
	"forcePollId":    "Entidad forzar sondeo",
	"chargeToFullId": "Entidad cargar al máximo",
}

// auditWhenText formats the audit timestamp like the React fmtTs (day short
// month hour:minute).
func auditWhenText(lang string, ts int64) string {
	t := time.UnixMilli(ts)
	months := map[string][]string{
		"es":    {"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"},
		"en":    {"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
		"zh-CN": {"1月", "2月", "3月", "4月", "5月", "6月", "7月", "8月", "9月", "10月", "11月", "12月"},
	}
	m := months["es"]
	if v, ok := months[normalizeLang(lang)]; ok {
		m = v
	}
	day := strconv.Itoa(t.Day())
	if lang != "zh-CN" && t.Day() < 10 {
		day = "0" + day
	}
	hh, mm := t.Hour(), t.Minute()
	pad := func(v int) string {
		if v < 10 {
			return "0" + strconv.Itoa(v)
		}
		return strconv.Itoa(v)
	}
	return day + " " + m[int(t.Month())-1] + " " + pad(hh) + ":" + pad(mm)
}

// buildAjustes assembles the page view.
func (u *UI) buildAjustes(r *http.Request, userID string) ajustesView {
	lang := u.userLang(userID)
	p := u.baseProps(r, userID, "/settings", "")
	p.Title = T(lang, "nav.ajustes")

	me, _ := u.DB.GetUserByID(userID)
	isAdmin := me != nil && me.Role == "admin"

	v := ajustesView{
		pageProps: p,
		HubOnly:   u.HubMode,
		IsAdmin:   isAdmin,
		Languages: profileLanguages(),
	}

	if me != nil {
		v.MeID = me.ID
		v.DisplayName = me.Username
		if me.DisplayName != nil && *me.DisplayName != "" {
			v.DisplayName = *me.DisplayName
		}
		v.Email = ""
		if me.Email != nil {
			v.Email = *me.Email
		}
		v.ProfileLang = me.Language
		if v.ProfileLang == "" {
			v.ProfileLang = langpkg.Default
		}
	}

	// Resultado de un guardado (PRG).
	q := r.URL.Query()
	v.Saved = q.Get("saved")
	v.Err = q.Get("err")

	// Tokens de API: el actor ve los suyos, el admin los de todos.
	if u.Auth != nil && userID != "" {
		if rows, err := u.Auth.ListTokens(userID, isAdmin); err == nil {
			for _, t := range rows {
				row := tokenRowView{
					ID:      t.ID,
					Name:    t.Name,
					Prefix:  t.Prefix,
					Scopes:  t.Scopes,
					Created: auditWhenText(lang, t.CreatedAt),
					Revoked: t.RevokedAt != 0,
				}
				if t.LastUsedAt != 0 {
					row.LastUse = auditWhenText(lang, t.LastUsedAt)
				}
				if t.Username != nil {
					row.Owner = *t.Username
				}
				v.Tokens = append(v.Tokens, row)
			}
		}
	}

	// Instalación.
	if u.Install != nil {
		topo := u.Install.Get()
		v.Topo = topo
		v.TopoCount = len(topo.Inverters)
		v.InvCards = buildInstallCards(lang, topo)
		v.Entities = entityRows(topo)
	}

	// Salud de la conexión HA: el estado del websocket (como el badge React,
	// que usa connectionStatus del proveedor de datos).
	if u.HA != nil {
		v.HAOk = u.HA.IsConnected()
	}

	// Extensiones.
	if u.ExtStore != nil {
		cfg := u.ExtStore.Get()
		v.ExtEnabled = cfg.Enabled
		v.ChargerEnabled = cfg.CarCharger.Enabled
		v.Chargers = buildChargerForms(cfg, lang)
		v.BydEnabled = cfg.Byd.Enabled
		v.BydValues = bydValuesMap(cfg)
		if isAdmin && extensions.BydActive(cfg) {
			for _, a := range bydPressActions(lang) {
				a.ClickExpr = "$action = '" + a.Action + "'; @post('/api/byd/action')"
				v.BydActions = append(v.BydActions, a)
			}
		}
	}

	// Push.
	prefs, _ := u.DB.PreferencesForUser(userID)
	if subs, err := u.DB.SubscriptionsByUser(userID); err == nil {
		v.PushSubscribed = len(subs) > 0
	}
	if u.Push != nil && u.Push.IsConfigured() {
		v.PushConfigured = true
	}
	if raw, err := u.DB.KVGet(alerts.KVResumenHora); err == nil {
		if h, m, ok := alerts.ParseHoraMin(raw); ok {
			v.ResumenHora = alerts.FormatHoraMin(h, m)
		}
	}
	if v.ResumenHora == "" {
		v.ResumenHora = alerts.ResumenHoraDefecto
	}
	for _, tipo := range push.TiposAlerta {
		enabled := true
		if e, ok := prefs[tipo]; ok {
			enabled = e
		}
		v.PushPrefs = append(v.PushPrefs, pushPrefView{
			Tipo:    tipo,
			Label:   T(lang, "ajustes.notif.tipos."+tipo),
			Enabled: enabled,
		})
	}

	// Update (solo admin): adoptar un update en curso del fichero local de
	// progreso (barato); el check de versión va on-demand con Datastar.
	if isAdmin {
		v.AutoUpdate = update.AutoEnabled(u.DataDir)
		for _, s := range ajustesSteps {
			v.UpdateSteps = append(v.UpdateSteps, updateStepView{Key: s, Label: T(lang, "update.step."+s)})
		}
		if prog := update.ReadProgress(u.DataDir); prog != nil && prog.Step != "" && prog.Step != "done" && prog.Step != "idle" {
			v.UpdateRunning = true
			v.UpdateStep = prog.Step
			v.UpdatePct = prog.Pct
		}
	}

	// Admin: usuarios + auditoría.
	if isAdmin {
		if users, err := u.DB.ListUsers(); err == nil {
			for _, usr := range users {
				roleText := T(lang, "admin.users.roleUser")
				isAdminRow := usr.Role == "admin"
				if isAdminRow {
					roleText = T(lang, "admin.users.roleAdmin")
				}
				v.Users = append(v.Users, userRowView{
					ID:       usr.ID,
					Username: usr.Username,
					Role:     usr.Role,
					RoleText: roleText,
					Language: usr.Language,
					IsMe:     usr.ID == userID,
					IsAdmin:  isAdminRow,
				})
			}
		}
		if entries, err := u.DB.AuditRange(50, 0); err == nil {
			for _, e := range entries {
				v.Audit = append(v.Audit, auditRowView{
					When:   auditWhenText(lang, e.Ts),
					Actor:  e.Actor,
					Action: e.Action,
				})
			}
		}
	}

	// Acerca de: versión + runtime (mismo contenido que GET /api/system/info,
	// computado en proceso; el endpoint JSON no cambia).
	// Precios en formato decimal castellano (el parse acepta coma o punto).
	if u.DB != nil {
		v.InstallName, _ = u.DB.KVGet("installName")
		v.InstallLocation, _ = u.DB.KVGet("installLocation")
	}
	if u.Solar != nil {
		v.DailyCounters = dailyCounters(v.Topo, u.Solar.ResetsDaily)
	}
	if u.Solar != nil && u.HA != nil {
		sr, ss := u.installSunTimes()
		v.SunNote = T(v.Lang, "ajustes.install.sunTodayHa", map[string]string{
			"sunrise": fmtTime(sr),
			"sunset":  fmtTime(ss),
		})
		if v.InstallLocation != "" {
			v.SunNote = T(v.Lang, "ajustes.install.sunTodayAt", map[string]string{
				"location": v.InstallLocation,
				"sunrise":  fmtTime(sr),
				"sunset":   fmtTime(ss),
			})
		}
	}
	prices := u.Prices()
	v.PriceImport = decimalPrice(prices.PriceImport)
	v.PriceExport = decimalPrice(prices.PriceExport)
	v.Co2Factor = decimalPrice(prices.Co2PerKwh)
	v.RepoVersion = version.Version
	v.GoVersion = strings.Split(strings.TrimPrefix(runtime.Version(), "go"), "-")[0]
	up := int(time.Since(processStart).Seconds())
	v.UptimeText = strconv.Itoa(up/3600) + "h " + strconv.Itoa((up%3600)/60) + "m"

	return v
}

// ── Handlers ────────────────────────────────────────────────────────────────

func (u *UI) handleAjustes(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	v := u.buildAjustes(r, userID)
	// El token recién creado viaja en una cookie de un solo uso: así el POST
	// puede redirigir (recargar no duplica el token) y el secreto se pinta una
	// sola vez. Se borra aquí, antes de renderizar.
	if c, err := r.Cookie(tokenFlashCookie); err == nil && c.Value != "" {
		v.NewToken = c.Value
		http.SetCookie(w, &http.Cookie{
			Name: tokenFlashCookie, Value: "", Path: "/settings", MaxAge: -1,
			HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil,
		})
	}
	v.TokenErr = r.URL.Query().Get("tokerr")
	_ = AjustesPage(v).Render(r.Context(), w)
}

// tokenFlashCookie carries the plain token from the create POST to the render.
const tokenFlashCookie = "helios_new_token"

// handleAjustesTokenCreate is the Settings wrapper of POST /api/auth/tokens.
// Same validation service, so the two paths cannot drift.
func (u *UI) handleAjustesTokenCreate(w http.ResponseWriter, r *http.Request) {
	username, userID, _ := u.currentUserActor(r)
	if err := r.ParseForm(); err != nil {
		ajustesRedirectFlag(w, r, "tokerr", "form")
		return
	}
	scopes := []string{}
	if r.PostForm.Get("scope_read") != "" || r.PostForm.Get("scope_write") != "" {
		scopes = append(scopes, auth.ScopeRead)
	}
	if r.PostForm.Get("scope_write") != "" {
		scopes = append(scopes, auth.ScopeWrite)
	}
	days, _ := strconv.Atoi(strings.TrimSpace(r.PostForm.Get("expires_days")))

	plain, row, err := u.Auth.CreateToken(userID, r.PostForm.Get("name"), scopes, days)
	if err != nil {
		flag := "invalid"
		switch {
		case errors.Is(err, auth.ErrTokenName):
			flag = "name"
		case errors.Is(err, auth.ErrTokenScopes):
			flag = "scopes"
		case errors.Is(err, auth.ErrTokenLimit):
			flag = "limit"
		}
		ajustesRedirectFlag(w, r, "tokerr", flag)
		return
	}
	_ = u.DB.Audit(username, userID, "token.create", map[string]any{
		"id": row.ID, "name": row.Name, "prefix": row.Prefix, "scopes": row.Scopes,
	})

	http.SetCookie(w, &http.Cookie{
		Name: tokenFlashCookie, Value: plain, Path: "/settings", MaxAge: 60,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil,
	})
	http.Redirect(w, r, "/settings?saved=token#tokens", http.StatusSeeOther)
}

func (u *UI) handleAjustesTokenRevoke(w http.ResponseWriter, r *http.Request) {
	username, userID, isAdmin := u.currentUserActor(r)
	row, err := u.Auth.RevokeToken(userID, isAdmin, chi.URLParam(r, "id"))
	if err != nil {
		ajustesRedirectFlag(w, r, "tokerr", "missing")
		return
	}
	_ = u.DB.Audit(username, userID, "token.revoke", map[string]any{
		"id": row.ID, "name": row.Name, "prefix": row.Prefix,
	})
	ajustesRedirectFlag(w, r, "saved", "tokenRevoked")
}

// ajustesRedirectFlag is the PRG helper: back to /settings with saved/err
// flag (the page shows a banner and jumps to the section anchor).
func ajustesRedirectFlag(w http.ResponseWriter, r *http.Request, key, value string) {
	http.Redirect(w, r, "/settings?"+key+"="+value, http.StatusSeeOther)
}

func (u *UI) currentUserActor(r *http.Request) (username, userID string, isAdmin bool) {
	userID, _ = auth.UserIDFrom(r.Context())
	if usr, _ := u.DB.GetUserByID(userID); usr != nil {
		return usr.Username, userID, usr.Role == "admin"
	}
	return "", userID, false
}

// handleAjustesTopology is the TopologyEditor save (form POST wrapper of
// PUT /api/config with the same install.Normalize validation).
func (u *UI) handleAjustesTopology(w http.ResponseWriter, r *http.Request) {
	username, userID, isAdmin := u.currentUserActor(r)
	if !isAdmin {
		http.Redirect(w, r, "/settings?err=forbidden", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		ajustesRedirectFlag(w, r, "err", "topology")
		return
	}
	flag, ok := u.ApplyTopology(username, userID, r.PostForm)
	if ok {
		ajustesRedirectFlag(w, r, "saved", flag)
		return
	}
	ajustesRedirectFlag(w, r, "err", flag)
}

// ApplyTopology saves the topology section from the form fields. It is shared
// by the local PRG handler and POST /api/settings/topology (the JSON API maps
// the returned flag to {"ok":true,"flag":...} or {"ok":false,"error":...}).
// ok=false means the save failed and flag is the error key.
func (u *UI) ApplyTopology(username, userID string, f url.Values) (string, bool) {
	count, _ := strconv.Atoi(f.Get("inv.count"))
	if count < 1 || count > 10 {
		count = 1
	}
	input := install.TopologyInput{}
	for i := 0; i < count; i++ {
		p := "inv." + strconv.Itoa(i) + "."
		kwp, _ := strconv.ParseFloat(f.Get(p+"kwp"), 64)
		capPtr := new(float64)
		*capPtr, _ = strconv.ParseFloat(f.Get(p+"energyCap"), 64)
		input.Inverters = append(input.Inverters, install.InverterInput{
			Key:             f.Get(p + "key"),
			Name:            f.Get(p + "name"),
			Model:           f.Get(p + "model"),
			Kwp:             kwp,
			Panels:          f.Get(p + "panels"),
			HasBattery:      f.Get(p+"hasBattery") == "1",
			BatteryKwh:      atof(f.Get(p + "batteryKwh")),
			PowerID:         f.Get(p + "powerId"),
			PowerUnit:       install.PowerUnit(f.Get(p + "powerUnit")),
			BackupPowerID:   f.Get(p + "backupPowerId"),
			BackupPowerUnit: install.PowerUnit(f.Get(p + "backupPowerUnit")),
			EnergyID:        f.Get(p + "energyId"),
			EnergyAcc:       install.EnergyAcc(f.Get(p + "energyAcc")),
			EnergyCap:       capPtr,
			DeepIDs:         parseCsvForm(f.Get(p + "deepIds")),
		})
	}

	// Desde #197 el editor envía baterías como lista (bat.count + bat.N.*);
	// si no viene lista, se mantiene la vía legacy battery.* (batería única).
	if batCount, _ := strconv.Atoi(f.Get("bat.count")); batCount > 0 && batCount <= 10 {
		for i := 0; i < batCount; i++ {
			p := "bat." + strconv.Itoa(i) + "."
			input.Batteries = append(input.Batteries, install.BatteryConfig{
				Enabled:           f.Get(p+"enabled") == "1",
				PowerID:           f.Get(p + "powerId"),
				PowerUnit:         install.PowerUnit(f.Get(p + "powerUnit")),
				StateID:           f.Get(p + "stateId"),
				SocID:             f.Get(p + "socId"),
				CyclesID:          f.Get(p + "cyclesId"),
				HealthID:          f.Get(p + "healthId"),
				TemperatureID:     f.Get(p + "temperatureId"),
				VoltageID:         f.Get(p + "voltageId"),
				CapacityKwh:       atof(f.Get(p + "capacityKwh")),
				ChargingStates:    parseCsvForm(f.Get(p + "chargingStates")),
				DischargingStates: parseCsvForm(f.Get(p + "dischargingStates")),
			})
		}
	} else {
		input.Battery = &install.BatteryConfig{
			Enabled:           f.Get("battery.enabled") == "1",
			PowerID:           f.Get("battery.powerId"),
			PowerUnit:         install.PowerUnit(f.Get("battery.powerUnit")),
			StateID:           f.Get("battery.stateId"),
			SocID:             f.Get("battery.socId"),
			CyclesID:          f.Get("battery.cyclesId"),
			HealthID:          f.Get("battery.healthId"),
			TemperatureID:     f.Get("battery.temperatureId"),
			VoltageID:         f.Get("battery.voltageId"),
			CapacityKwh:       atof(f.Get("battery.capacityKwh")),
			ChargingStates:    parseCsvForm(f.Get("battery.chargingStates")),
			DischargingStates: parseCsvForm(f.Get("battery.dischargingStates")),
		}
	}
	spOrNil := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	input.Grid = &install.GridConfig{
		Mode:     f.Get("grid.mode"),
		AttrsID:  spOrNil(f.Get("grid.attrsId")),
		SensorID: spOrNil(f.Get("grid.sensorId")),
		ImportID: spOrNil(f.Get("grid.importId")),
		ExportID: spOrNil(f.Get("grid.exportId")),
		// Mismo criterio que cons.PowerUnit: si el formulario no trae el campo
		// (editor React antiguo) se conserva lo guardado.
		PowerUnit: u.Install.Get().Grid.PowerUnit,
	}
	if raw, ok := f["grid.powerUnit"]; ok && len(raw) > 0 {
		switch unit := install.PowerUnit(raw[0]); unit {
		case install.UnitKW, install.UnitW:
			input.Grid.PowerUnit = unit
		default:
			input.Grid.PowerUnit = ""
		}
	}
	statusAttrs := spOrNil(f.Get("statusAttrsId"))
	input.StatusAttrsID = statusAttrs
	input.Consumption = &install.ConsumptionConfig{
		PowerIDs:       parseCsvForm(f.Get("cons.powerIds")),
		EnergyIDs:      parseCsvForm(f.Get("cons.energyIds")),
		RespaldoID:     spOrNil(f.Get("cons.respaldoId")),
		NoRespaldadaID: spOrNil(f.Get("cons.noRespaldadaId")),
		// El form no edita PowerUnit: preserva el del perfil actual (el
		// editor React lo envía dentro de su draft completo).
		PowerUnit: u.Install.Get().Consumption.PowerUnit,
	}
	// Topes diarios: campo vacío o 0 significa "usa el defecto", así que un
	// error de parseo deja el 0 y no rompe el guardado del resto.
	capField := func(name string) float64 {
		v, _ := strconv.ParseFloat(f.Get(name), 64)
		if v < 0 {
			return 0
		}
		return v
	}
	input.Energy = &install.EnergyConfig{
		GridImportID:    f.Get("energy.gridImportId"),
		GridExportID:    f.Get("energy.gridExportId"),
		ConsumptionID:   f.Get("energy.consumptionId"),
		BatChargeID:     f.Get("energy.batChargeId"),
		BatDischargeID:  f.Get("energy.batDischargeId"),
		GridImportCap:   capField("energy.gridImportCap"),
		GridExportCap:   capField("energy.gridExportCap"),
		ConsumptionCap:  capField("energy.consumptionCap"),
		BatChargeCap:    capField("energy.batChargeCap"),
		BatDischargeCap: capField("energy.batDischargeCap"),
	}
	input.Sun = f.Get("env.sun")
	input.Weather = f.Get("env.weather")
	input.WeatherTemp = f.Get("env.weatherTemp")

	// Mismas reglas que PUT /api/config: validar antes de normalizar (#203).
	if err := install.ValidateTopologyInput(input); err != nil {
		return "topologyKey", false
	}

	normalized := install.Normalize(input, u.Install.Get())

	// Merge sobre el KV existente (la API machaca el body completo; el form
	// solo gestiona "topology", así que preserva cualquier otra clave).
	var cfg map[string]any
	if raw, err := u.DB.KVGet("install_config"); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &cfg)
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	cfg["topology"] = normalized
	out, err := json.Marshal(cfg)
	if err != nil || u.DB.KVSet("install_config", string(out)) != nil {
		return "topology", false
	}
	u.Install.Set(install.ResolveInstall(u.DB))
	u.DB.Audit(username, userID, "config.change", map[string]any{"keys": []string{"topology"}})
	return "topology", true
}

func atof(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

// handleAjustesExtensions is the extensions + BYD config form (wrapper of
// PUT /api/extensions with the same NormalizeConfig profile).
func (u *UI) handleAjustesExtensions(w http.ResponseWriter, r *http.Request) {
	username, userID, isAdmin := u.currentUserActor(r)
	if !isAdmin {
		ajustesRedirectFlag(w, r, "err", "forbidden")
		return
	}
	if err := r.ParseForm(); err != nil {
		ajustesRedirectFlag(w, r, "err", "extensions")
		return
	}
	flag, ok := u.ApplyExtensions(username, userID, r.PostForm)
	if ok {
		ajustesRedirectFlag(w, r, "saved", flag)
		return
	}
	ajustesRedirectFlag(w, r, "err", flag)
}

// ApplyExtensions saves the extensions + BYD config from the form fields
// (shared by the local PRG handler and POST /api/settings/extensions).
func (u *UI) ApplyExtensions(username, userID string, f url.Values) (string, bool) {
	// Add/remove chargers: botones dedicados que re-renderizan el form con el
	// estado nuevo (sin JS). El resto de submits guardan.
	if f.Get("action") == "add-charger" {
		u.extAddCharger(username, userID)
		return "extensions", true
	}
	if f.Get("action") == "remove-charger" {
		idx, _ := strconv.Atoi(f.Get("remove"))
		u.extRemoveCharger(idx, username, userID)
		return "extensions", true
	}

	count, _ := strconv.Atoi(f.Get("chg.count"))
	if count < 0 || count > 10 {
		count = 0
	}
	chargers := make([]map[string]any, 0, count)
	existing := u.ExtStore.Get().CarCharger.Chargers
	for i := 0; i < count; i++ {
		p := "chg." + strconv.Itoa(i) + "."
		div, _ := strconv.Atoi(f.Get(p + "energyDivisor"))
		if div < 1 {
			div = 1
		}
		// delayId/durationId no se editan en este formulario: se conservan del
		// cargador guardado (por key, o por posición si la key cambió). Sin
		// esto, guardar ajustes los borraba del kv (issue 173).
		delayID, durationID := "", ""
		if old := extensions.GetChargerByKey(u.ExtStore.Get(), f.Get(p+"key")); old != nil {
			delayID, durationID = old.DelayID, old.DurationID
		} else if i < len(existing) {
			delayID, durationID = existing[i].DelayID, existing[i].DurationID
		}
		chargers = append(chargers, map[string]any{
			"key":                  f.Get(p + "key"),
			"name":                 f.Get(p + "name"),
			"powerId":              f.Get(p + "powerId"),
			"powerUnit":            f.Get(p + "powerUnit"),
			"energyTotalId":        f.Get(p + "energyTotalId"),
			"energyDivisor":        div,
			"energySessionId":      f.Get(p + "energySessionId"),
			"stateId":              f.Get(p + "stateId"),
			"tempId":               f.Get(p + "tempId"),
			"switchId":             f.Get(p + "switchId"),
			"switchOnOption":       f.Get(p + "switchOnOption"),
			"switchOffOption":      f.Get(p + "switchOffOption"),
			"ampId":                f.Get(p + "ampId"),
			"delayId":              delayID,
			"durationId":           durationID,
			"imageUrl":             f.Get(p + "imageUrl"),
			"chargerInHouseMeters": f.Get(p+"inHouse") == "1",
			"chargingStates":       parseCsvForm(f.Get(p + "chargingStates")),
			"connectedStates":      parseCsvForm(f.Get(p + "connectedStates")),
		})
	}

	byd := map[string]any{"enabled": f.Get("byd.enabled") == "1"}
	for _, field := range bydConfigFields {
		byd[field] = f.Get("byd." + field)
	}

	raw := map[string]any{
		"enabled":    f.Get("ext.enabled") == "1",
		"carCharger": map[string]any{"enabled": f.Get("chg.enabled") == "1", "chargers": chargers},
		"byd":        byd,
	}
	cfg := extensions.NormalizeConfig(raw, extensions.GenericExtensions)
	out, err := json.Marshal(cfg)
	if err != nil || u.DB.KVSet("extensions_config", string(out)) != nil {
		return "extensions", false
	}
	u.ExtStore.Set(cfg)
	u.DB.Audit(username, userID, "extensions.change", map[string]any{"enabled": cfg.Enabled})
	return "extensions", true
}

// extAddCharger appends a default charger (React NEW_CHARGER parity).
func (u *UI) extAddCharger(username, userID string) {
	cfg := u.ExtStore.Get()
	key := "c" + strconv.Itoa(len(cfg.CarCharger.Chargers)+1)
	if len(cfg.CarCharger.Chargers) == 0 {
		key = "main"
	}
	cfg.CarCharger.Chargers = append(cfg.CarCharger.Chargers, extensions.Charger{
		Key:                  key,
		Name:                 "Cargador " + strconv.Itoa(len(cfg.CarCharger.Chargers)+1),
		PowerUnit:            extensions.UnitKW,
		EnergyDivisor:        1,
		ChargerInHouseMeters: true,
		ChargingStates:       []string{"charging"},
		ConnectedStates:      []string{"charger_insert", "charging"},
	})
	u.extSave(username, userID, cfg)
}

// extRemoveCharger deletes the charger at idx (keeps at least one).
func (u *UI) extRemoveCharger(idx int, username, userID string) {
	cfg := u.ExtStore.Get()
	if len(cfg.CarCharger.Chargers) <= 1 || idx < 0 || idx >= len(cfg.CarCharger.Chargers) {
		return
	}
	cfg.CarCharger.Chargers = append(cfg.CarCharger.Chargers[:idx], cfg.CarCharger.Chargers[idx+1:]...)
	u.extSave(username, userID, cfg)
}

func (u *UI) extSave(username, userID string, cfg extensions.Config) {
	if out, err := json.Marshal(cfg); err == nil {
		if u.DB.KVSet("extensions_config", string(out)) == nil {
			u.ExtStore.Set(extensions.ResolveConfig(u.DB))
			u.DB.Audit(username, userID, "extensions.change", map[string]any{"enabled": cfg.Enabled})
		}
	}
}

// bydConfigFields are the BYD fields editable in the form (subset shown by
// the overlay: identity + charge + poll; the rest keep their stored value).
var bydConfigFields = []string{
	"name", "socId", "rangeId", "odometerId", "batteryPowerId", "chargingId",
	"pluggedId", "onlineId", "lockedId", "startChargeId", "stopChargeId",
	"forcePollId", "chargeToFullId",
}

// bydValuesMap extracts the BYD form values from the extension config (the
// subset shown in the settings form), shared by the local page and the hub.
func bydValuesMap(cfg extensions.Config) map[string]string {
	return map[string]string{
		"name":           cfg.Byd.Name,
		"socId":          cfg.Byd.SocID,
		"rangeId":        cfg.Byd.RangeID,
		"odometerId":     cfg.Byd.OdometerID,
		"batteryPowerId": cfg.Byd.BatteryPowerID,
		"chargingId":     cfg.Byd.ChargingID,
		"pluggedId":      cfg.Byd.PluggedID,
		"onlineId":       cfg.Byd.OnlineID,
		"lockedId":       cfg.Byd.LockedID,
		"startChargeId":  cfg.Byd.StartChargeID,
		"stopChargeId":   cfg.Byd.StopChargeID,
		"forcePollId":    cfg.Byd.ForcePollID,
		"chargeToFullId": cfg.Byd.ChargeToFullID,
	}
}

// handleAjustesResumenHora guarda la hora del informe diario (KV global, admin).
func (u *UI) handleAjustesResumenHora(w http.ResponseWriter, r *http.Request) {
	if _, _, isAdmin := u.currentUserActor(r); !isAdmin {
		ajustesRedirectFlag(w, r, "err", "forbidden")
		return
	}
	if err := r.ParseForm(); err != nil {
		ajustesRedirectFlag(w, r, "err", "resumenhora")
		return
	}
	flag, ok := u.ApplyResumenHora(r.PostForm)
	if ok {
		ajustesRedirectFlag(w, r, "saved", flag)
		return
	}
	ajustesRedirectFlag(w, r, "err", flag)
}

// ApplyResumenHora stores the daily report hour (global KV). Shared by the
// local PRG handler and POST /api/settings/summary-time; the admin guard is
// enforced by each caller.
func (u *UI) ApplyResumenHora(f url.Values) (string, bool) {
	h, m, ok := alerts.ParseHoraMin(f.Get("hora"))
	if !ok {
		return "resumenhora", false
	}
	if err := u.DB.KVSet(alerts.KVResumenHora, alerts.FormatHoraMin(h, m)); err != nil {
		return "resumenhora", false
	}
	return "resumenhora", true
}

// handleAjustesPushPref toggles one push preference (wrapper of
// PUT /api/push/preferences).
func (u *UI) handleAjustesPushPref(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	if err := r.ParseForm(); err != nil || !push.IsValidTipo(r.PostFormValue("tipo")) {
		ajustesRedirectFlag(w, r, "err", "pushpref")
		return
	}
	enabled := r.PostFormValue("enabled") == "1"
	if err := u.DB.SetPreference(userID, r.PostFormValue("tipo"), enabled, time.Now().UnixMilli()); err != nil {
		ajustesRedirectFlag(w, r, "err", "pushpref")
		return
	}
	ajustesRedirectFlag(w, r, "saved", "pushpref")
}

var emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// handleAjustesProfile saves display name / email / phone / language (wrapper
// of PUT /api/auth/profile).
func (u *UI) handleAjustesProfile(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	if err := r.ParseForm(); err != nil {
		ajustesRedirectFlag(w, r, "err", "profile")
		return
	}
	name := strings.TrimSpace(r.PostFormValue("display_name"))
	email := strings.TrimSpace(r.PostFormValue("email"))
	phone := strings.TrimSpace(r.PostFormValue("phone"))
	language := r.PostFormValue("language")

	validLang := false
	for _, l := range Languages {
		if l == language {
			validLang = true
			break
		}
	}
	if (email != "" && !emailRe.MatchString(email)) || (language != "" && !validLang) {
		ajustesRedirectFlag(w, r, "err", "profile")
		return
	}
	updates := db.UserUpdates{}
	if name != "" {
		n := name
		updates.DisplayName = &n
	} else {
		empty := ""
		updates.DisplayName = &empty
	}
	if email != "" {
		e := email
		updates.Email = &e
	} else {
		empty := ""
		updates.Email = &empty
	}
	if phone != "" {
		p := phone
		updates.Phone = &p
	}
	if language != "" {
		l := language
		updates.Language = &l
	}
	if _, err := u.DB.UpdateUser(userID, updates); err != nil {
		ajustesRedirectFlag(w, r, "err", "profile")
		return
	}
	ajustesRedirectFlag(w, r, "saved", "profile")
}

// handleAjustesPassword changes the own password (wrapper of
// PUT /api/auth/password).
func (u *UI) handleAjustesPassword(w http.ResponseWriter, r *http.Request) {
	userID, _ := auth.UserIDFrom(r.Context())
	if err := r.ParseForm(); err != nil {
		ajustesRedirectFlag(w, r, "err", "password")
		return
	}
	current := r.PostFormValue("current")
	password := r.PostFormValue("password")
	confirm := r.PostFormValue("confirm")
	if password != confirm || len(password) < 6 {
		ajustesRedirectFlag(w, r, "err", "password")
		return
	}
	keep := ""
	if sess := u.Auth.SessionIDFromCookie(r); sess != nil {
		keep = sess.ID
	}
	ok, _, err := u.Auth.ChangeOwnPassword(userID, current, password, keep)
	if err != nil || !ok {
		ajustesRedirectFlag(w, r, "err", "password")
		return
	}
	ajustesRedirectFlag(w, r, "saved", "password")
}

// handleAjustesUserCreate registers a user (wrapper of POST /api/auth/register).
// handleAjustesAutoUpdate turns the weekly automatic update on or off.
func (u *UI) handleAjustesAutoUpdate(w http.ResponseWriter, r *http.Request) {
	username, userID, isAdmin := u.currentUserActor(r)
	if !isAdmin {
		ajustesRedirectFlag(w, r, "err", "forbidden")
		return
	}
	if err := r.ParseForm(); err != nil {
		ajustesRedirectFlag(w, r, "err", "autoupdate")
		return
	}
	flag, ok := u.ApplyAutoUpdate(username, userID, r.PostForm)
	if ok {
		ajustesRedirectFlag(w, r, "saved", flag)
		return
	}
	ajustesRedirectFlag(w, r, "err", flag)
}

// ApplyAutoUpdate turns the weekly automatic update on or off (shared by the
// local PRG handler and POST /api/settings/auto-update).
func (u *UI) ApplyAutoUpdate(username, userID string, f url.Values) (string, bool) {
	on := f.Get("enabled") == "1"
	if err := update.SetAuto(u.DataDir, on); err != nil {
		return "autoupdate", false
	}
	_ = u.DB.Audit(username, userID, "config.change", map[string]any{"keys": []string{"auto_update"}, "enabled": on})
	return "autoupdate", true
}

func (u *UI) handleAjustesUserCreate(w http.ResponseWriter, r *http.Request) {
	username, userID, isAdmin := u.currentUserActor(r)
	if !isAdmin {
		ajustesRedirectFlag(w, r, "err", "forbidden")
		return
	}
	if err := r.ParseForm(); err != nil {
		ajustesRedirectFlag(w, r, "err", "users")
		return
	}
	newUser := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	language := r.PostFormValue("language")
	role := r.PostFormValue("role")
	if len(newUser) < 3 || len(newUser) > 50 || len(password) < 6 {
		ajustesRedirectFlag(w, r, "err", "users")
		return
	}
	if role != "user" && role != "admin" {
		role = "user"
	}
	if language == "" {
		language = langpkg.Default
	}
	user, err := u.Auth.RegisterUser(newUser, password, language, role)
	if err != nil || user == nil {
		ajustesRedirectFlag(w, r, "err", "users")
		return
	}
	u.DB.Audit(username, userID, "user.create", map[string]string{"username": user.Username, "role": user.Role})
	ajustesRedirectFlag(w, r, "saved", "users")
}

// targetUserOf extracts {id} and enforces the admin guard like the API
// handlers (same error shape via PRG). Devuelve usuario E id del actor: el
// guard de "no sobre uno mismo" comparaba el username con el id del objetivo y
// nunca casaba, asi que un admin podia cambiarse el rol o borrarse a si mismo.
func (u *UI) targetUserOf(r *http.Request) (adminUser, adminID, targetID string, ok bool) {
	adminUser, adminID, isAdmin := u.currentUserActor(r)
	targetID = chi.URLParam(r, "id")
	return adminUser, adminID, targetID, isAdmin && targetID != ""
}

// handleAjustesUserSave applies language + role + optional password of one
// user (wrappers of PUT /api/auth/users/{id}/language|role|password).
func (u *UI) handleAjustesUserSave(w http.ResponseWriter, r *http.Request) {
	adminUser, adminID, target, ok := u.targetUserOf(r)
	if !ok {
		ajustesRedirectFlag(w, r, "err", "forbidden")
		return
	}
	if err := r.ParseForm(); err != nil {
		ajustesRedirectFlag(w, r, "err", "users")
		return
	}
	if adminID == target {
		// Sobre uno mismo: la API no permite role; password/language sí.
		if pwd := r.PostFormValue("password"); pwd != "" {
			if len(pwd) < 6 {
				ajustesRedirectFlag(w, r, "err", "users")
				return
			}
			keep := ""
			if s := u.Auth.SessionIDFromCookie(r); s != nil {
				keep = s.ID
			}
			if !u.adminSetUserPassword(adminUser, adminID, target, pwd, keep) {
				ajustesRedirectFlag(w, r, "err", "users")
				return
			}
		}
		if lang := r.PostFormValue("language"); lang != "" && validLangCode(lang) {
			u.adminSetUserLanguage(adminUser, adminID, target, lang)
		}
		ajustesRedirectFlag(w, r, "saved", "users")
		return
	}
	if lang := r.PostFormValue("language"); lang != "" && validLangCode(lang) {
		u.adminSetUserLanguage(adminUser, adminID, target, lang)
	}
	if role := r.PostFormValue("role"); role == "user" || role == "admin" {
		u.adminSetUserRole(adminUser, adminID, target, role)
	}
	if pwd := r.PostFormValue("password"); pwd != "" {
		if len(pwd) < 6 {
			ajustesRedirectFlag(w, r, "err", "users")
			return
		}
		if !u.adminSetUserPassword(adminUser, adminID, target, pwd, "") {
			ajustesRedirectFlag(w, r, "err", "users")
			return
		}
	}
	ajustesRedirectFlag(w, r, "saved", "users")
}

// Same statements and audit actions as the API admin handlers. The sessions of
// the target are closed, except keepSessionID: an admin who changes their own
// password stays signed in on this device.
func (u *UI) adminSetUserPassword(adminUser, adminID, target, password, keepSessionID string) bool {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 10)
	if err != nil {
		return false
	}
	if err := u.DB.UpdateUserPasswordAndRevokeSessions(target, string(hash), keepSessionID); err != nil {
		return false
	}
	u.DB.Audit(adminUser, adminID, "user.password.admin", map[string]string{"target": target})
	return true
}

func (u *UI) adminSetUserLanguage(adminUser, adminID, target, language string) {
	if _, err := u.DB.Exec(`UPDATE users SET language = ? WHERE id = ?`, language, target); err == nil {
		u.DB.Audit(adminUser, adminID, "user.language.admin", map[string]string{"target": target})
	}
}

func (u *UI) adminSetUserRole(adminUser, adminID, target, role string) {
	if _, err := u.DB.Exec(`UPDATE users SET role = ? WHERE id = ?`, role, target); err == nil {
		u.DB.Audit(adminUser, adminID, "user.role.admin", map[string]string{"target": target, "role": role})
	}
}

// handleAjustesUserDelete deletes a user (wrapper of DELETE /api/auth/users/{id}).
func (u *UI) handleAjustesUserDelete(w http.ResponseWriter, r *http.Request) {
	adminUser, adminID, target, ok := u.targetUserOf(r)
	if !ok {
		ajustesRedirectFlag(w, r, "err", "forbidden")
		return
	}
	if adminID == target {
		ajustesRedirectFlag(w, r, "err", "users")
		return
	}
	if _, err := u.DB.Exec(`DELETE FROM users WHERE id = ?`, target); err == nil {
		u.DB.Audit(adminUser, adminID, "user.delete", map[string]string{"target": target})
	}
	ajustesRedirectFlag(w, r, "saved", "users")
}

func validLangCode(l string) bool {
	for _, v := range Languages {
		if v == l {
			return true
		}
	}
	return false
}

// firstNonEmpty returns a if set, else b (profile header falls back to the
// login name when no display name was saved).
func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// accentOption is one entry of the appearance accent picker. Hex is only the
// swatch colour; RGB feeds --accent-rgb through the accent cookie.
type accentOption struct {
	ID    string
	Hex   string
	Label string
}

// accentOptions mirrors ACCENTS in app/src/pages/Ajustes.tsx.
var accentOptions = []accentOption{
	{"naranja", "#F59E0B", "ajustes.accent.naranja"},
	{"verde", "#22C55E", "ajustes.accent.verde"},
	{"azul", "#3B82F6", "ajustes.accent.azul"},
	{"violeta", "#8B5CF6", "ajustes.accent.violeta"},
}

// handleAjustesPrices stores the energy prices (KV) and applies them to the
// server-side savings/CO2 estimates. The React app kept them in localStorage;
// server-rendered there is no per-device settings store, so they live with the
// installation (read back on startup).
func (u *UI) handleAjustesPrices(w http.ResponseWriter, r *http.Request) {
	username, userID, isAdmin := u.currentUserActor(r)
	if !isAdmin {
		ajustesRedirectFlag(w, r, "err", "forbidden")
		return
	}
	if err := r.ParseForm(); err != nil {
		ajustesRedirectFlag(w, r, "err", "prices")
		return
	}
	flag, ok := u.ApplyPrices(username, userID, r.PostForm)
	if ok {
		ajustesRedirectFlag(w, r, "saved", flag)
		return
	}
	ajustesRedirectFlag(w, r, "err", flag)
}

// ApplyPrices stores the energy prices (KV) and applies them in memory (shared
// by the local PRG handler and POST /api/settings/prices).
func (u *UI) ApplyPrices(username, userID string, f url.Values) (string, bool) {
	parse := func(name string) (float64, bool) {
		raw := strings.TrimSpace(strings.ReplaceAll(f.Get(name), ",", "."))
		v, err := strconv.ParseFloat(raw, 64)
		// ParseFloat acepta "NaN" e "Inf": una comparación de rango normal es
		// falsa para NaN y dejaba pasar el valor.
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 10 {
			return 0, false
		}
		return v, true
	}
	imp, ok1 := parse("price_import")
	exp, ok2 := parse("price_export")
	co2, ok3 := parse("co2_factor")
	if !ok1 || !ok2 || !ok3 {
		return "prices", false
	}
	kv := map[string]float64{
		"priceImportEur": imp,
		"priceExportEur": exp,
		"co2Factor":      co2,
	}
	if u.DB != nil {
		for k, val := range kv {
			u.DB.KVSet(k, strconv.FormatFloat(val, 'f', -1, 64))
		}
		u.DB.Audit(username, userID, "prices.update", map[string]string{
			"import": strconv.FormatFloat(imp, 'f', -1, 64),
			"export": strconv.FormatFloat(exp, 'f', -1, 64),
			"co2":    strconv.FormatFloat(co2, 'f', -1, 64),
		})
	}
	u.prices.Store(&solar.PriceConfig{PriceImport: imp, PriceExport: exp, Co2PerKwh: co2})
	return "prices", true
}

// handleAjustesInstall stores the installation name and location (KV). They
// were per-device settings in the React app; server-rendered they describe the
// installation.
func (u *UI) handleAjustesInstall(w http.ResponseWriter, r *http.Request) {
	username, userID, isAdmin := u.currentUserActor(r)
	if !isAdmin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	name, location := "", ""
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		// Datastar @post sends the bound signals as JSON: save on the fly.
		var body struct {
			InstallName     string `json:"installName"`
			InstallLocation string `json:"installLocation"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
			name, location = strings.TrimSpace(body.InstallName), strings.TrimSpace(body.InstallLocation)
		}
	} else {
		name = strings.TrimSpace(r.PostFormValue("install_name"))
		location = strings.TrimSpace(r.PostFormValue("install_location"))
	}
	u.ApplyInstall(username, userID, name, location)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		// Autosave: refresh the sun line in place (the page does not reload).
		lang := u.userLang(userID)
		gen := datastar.NewSSE(w, r)
		_ = gen.PatchElementTempl(ajustesSunNote(u.installSunNote(lang, location)), datastar.WithSelectorID("sun-note"), datastar.WithModeOuter())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ApplyInstall stores the installation name and location (KV), deriving the
// lat/lon from the municipality list. Shared by the local handler and
// POST /api/settings/install; the flag is the PRG key.
func (u *UI) ApplyInstall(username, userID, name, location string) (string, bool) {
	var lat, lon float64
	hasCoords := false
	if location != "" {
		if m, ok := findMunicipio(location); ok {
			lat, lon, hasCoords = m.Lat, m.Lon, true
		}
	}
	if u.DB != nil {
		u.DB.KVSet("installName", name)
		u.DB.KVSet("installLocation", location)
		if hasCoords {
			u.DB.KVSet("installLat", strconv.FormatFloat(lat, 'f', 6, 64))
			u.DB.KVSet("installLon", strconv.FormatFloat(lon, 'f', 6, 64))
		} else {
			u.DB.KVSet("installLat", "")
			u.DB.KVSet("installLon", "")
		}
		u.DB.Audit(username, userID, "install.update", map[string]string{"name": name, "location": location})
	}
	return "install", true
}

// ValidSettingsSection reports whether s is one of the editable installation
// settings sections. It is the whitelist shared by the hub route
// /hub/{site}/settings/{section} and by POST /api/settings/{section} (the api
// package calls this same function, so the two cannot drift).
func ValidSettingsSection(s string) bool {
	switch s {
	case "install", "topology", "extensions", "prices", "auto-update", "summary-time":
		return true
	}
	return false
}
