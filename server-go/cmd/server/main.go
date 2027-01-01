package main

import (
	"context"
	"encoding/json"
	"fmt"
	"helios-server/internal/lang"
	"log"
	"math"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"helios-server/internal/alerts"
	"helios-server/internal/api"
	"helios-server/internal/auth"
	"helios-server/internal/config"
	"helios-server/internal/db"
	"helios-server/internal/extensions"
	"helios-server/internal/ha"
	hubpkg "helios-server/internal/hub"
	"helios-server/internal/install"
	"helios-server/internal/push"
	"helios-server/internal/secrets"
	"helios-server/internal/solar"
	"helios-server/internal/sse"
	"helios-server/internal/update"
	"helios-server/internal/version"
	"helios-server/internal/web"
)

type livePayload struct {
	solar.LiveData
	Chargers []extensions.LiveCharger `json:"chargers"`
	Byd      *extensions.BydLive      `json:"byd"`
}

// newHAClient builds the Home Assistant client after enforcing transport rules.
func newHAClient(cfg *config.Config) (*ha.Client, error) {
	if cfg.HAOSToken == "" {
		return nil, nil
	}
	if err := ha.ValidateHAURL(cfg.HAOSURL, cfg.HAOSAllowInsecure); err != nil {
		return nil, err
	}
	return ha.NewClient(cfg.HAOSURL, cfg.HAOSToken), nil
}

// timeZoneSource es lo único que applyHATimeZone necesita de HA: el time_zone
// configurado en /api/config.
type timeZoneSource interface {
	TimeZone() (string, error)
}

// applyHATimeZone alinea la zona horaria del proceso con Home Assistant (#426):
// las claves de día, ventanas de backfill y etiquetas de las series usan
// time.Local. Un TZ explícito en el entorno manda; si no, se instala el
// time_zone de /api/config. Si algo falla se queda la zona del host y se dice.
func applyHATimeZone(client timeZoneSource) {
	host := time.Local.String()
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" {
		log.Printf("[tz] TZ=%s en el entorno: se usa la zona del host (%s)", tz, host)
		return
	}
	if client == nil {
		return
	}
	tz, err := client.TimeZone()
	if err != nil {
		log.Printf("[tz] no se pudo leer time_zone de Home Assistant: %v; se usa la zona del host (%s)", err, host)
		return
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		log.Printf("[tz] time_zone de Home Assistant no válida (%q): %v; se usa la zona del host (%s)", tz, err, host)
		return
	}
	time.Local = loc
	log.Printf("[tz] zona horaria de Home Assistant: %s", tz)
}

func main() {
	// Recálculo único del reparto FV del cargador: subcomando explícito, nunca
	// parte del arranque normal.
	if len(os.Args) > 1 && os.Args[1] == cmdRecomputeChargerPV {
		if err := runRecomputeChargerPV(os.Args[2:], os.Stdout); err != nil {
			log.Fatalf("recompute-charger-pv: %v", err)
		}
		return
	}

	if len(os.Args) > 1 && os.Args[1] == cmdListChargerDuplicates {
		if err := runListChargerDuplicates(os.Args[2:], os.Stdout); err != nil {
			log.Fatalf("%s: %v", cmdListChargerDuplicates, err)
		}
		return
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	database, err := db.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("db: %v", err)
	}
	defer database.Close()

	trustedProxies, err := auth.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		log.Fatalf("trusted proxies: %v", err)
	}
	a := &auth.Auth{
		DB:             database,
		SessionTTL:     cfg.SessionTTL,
		SessionSecret:  os.Getenv("SESSION_SECRET"),
		TrustedProxies: trustedProxies,
		DemoUser:       cfg.DemoUser,
	}

	if err := ensureBootstrapAdmin(database, a); err != nil {
		log.Fatalf("bootstrap admin: %v", err)
	}
	if cfg.DemoUser != "" {
		changed, err := a.EnsureDemoUser(cfg.DemoUser, cfg.DemoPass)
		if err != nil {
			log.Fatalf("demo user: %v", err)
		}
		log.Printf("[helios] modo demo: cuenta %q (reparada: %v)", cfg.DemoUser, changed)
	}

	store := install.NewStore()
	store.Set(install.ResolveInstall(database))
	sol := solar.New(store, database)

	extStore := extensions.NewStore()
	extStore.Set(extensions.ResolveConfig(database))
	ext := extensions.New(extStore, database, store)

	pushSvc := push.New(database, cfg.VAPIDPublicKey, cfg.VAPIDPrivateKey, cfg.VAPIDSubject)

	// Cliente HAOS + hub SSE + motor de alertas.
	var client *ha.Client
	var hub *sse.Hub

	if cfg.HAOSToken != "" {
		haClient, err := newHAClient(cfg)
		if err != nil {
			log.Fatalf("[ha] %v", err)
		}
		client = haClient
		applyHATimeZone(client)

		hub = sse.NewHub(func() []byte {
			payload := livePayload{
				LiveData: sol.ComputeLive(client),
				Chargers: extensions.ComputeChargerLive(client, extStore.Get()),
				Byd:      extensions.ComputeBydLive(client, extStore.Get()),
			}
			raw, err := json.Marshal(map[string]any{"type": "live", "data": payload})
			if err != nil {
				return []byte(`{"type":"live","data":{}}`)
			}
			return raw
		})

		client.OnConnected = func() {
			log.Printf("[ha] conectado a %s", ha.LogSafeURL(cfg.HAOSURL))
			if err := client.SubscribeEntities(haSubscribeIDs(store, extStore.Get())); err != nil {
				log.Printf("[ha] subscribe: %v", err)
			}
		}
		// Al guardar la config de extensions, las entidades nuevas entran en la
		// suscripción sin reiniciar el servicio (#201).
		extStore.OnChange = func() {
			go func() {
				if err := client.SubscribeEntities(haSubscribeIDs(store, extStore.Get())); err != nil {
					log.Printf("[ha] resubscribe: %v", err)
				}
			}()
		}
		client.OnDisconnect = func() { log.Printf("[ha] desconectado") }
		client.OnFatal = func(msg string) { log.Printf("[ha] fatal: %s", msg) }
		client.OnWSError = func(msg string) { log.Printf("[ha] ws: %s", msg) }
		client.OnEntity = func(string) { hub.Broadcast() }
		client.Start()
		defer client.Stop()

		hub.LogStart()
		startBackgroundLoops(database, client, store, ext, extStore, sol, pushSvc)
	} else {
		hub = sse.NewHub(func() []byte { return []byte(`{"type":"live","data":{}}`) })
		log.Printf("[ha] HAOS_TOKEN no definido: API solar deshabilitada")
	}

	prices := solar.PriceConfig{
		PriceImport: cfg.PriceImport,
		PriceExport: cfg.PriceExport,
		Co2PerKwh:   cfg.Co2PerKwh,
	}
	// Los precios editados en Ajustes viven en KV y ganan sobre la configuración del servicio.
	if database != nil {
		applyStoredPrices(database, &prices)
	}

	var haReader solar.HAReader
	var extHA extensions.HA
	if client != nil {
		haReader = client
		extHA = client
	}

	srv := api.NewServer(a, database, cfg.DataDir, sol, haReader, ext, extStore, extHA, prices, store)
	srv.Push = pushSvc
	srv.SSE = hub
	cipher, err := secrets.LoadOrCreate(cfg.DataDir)
	if err != nil {
		log.Fatalf("secrets: %v", err)
	}
	srv.Hub = &hubpkg.Registry{DB: database, Cipher: cipher}
	srv.Board = hubpkg.NewBoard()

	// La UI es la de templ: la SPA React se retiró (ya no hay vuelta atrás).
	ui := web.New(a, database, sol, haReader, store, extStore, ext, extHA, prices, hub)
	ui.DataDir = cfg.DataDir
	ui.Push = pushSvc
	ui.HubSites = srv.Hub
	ui.Board = srv.Board
	ui.HubMode = cfg.IsHub()
	ui.DemoUser, ui.DemoPass = cfg.DemoUser, cfg.DemoPass
	if update.MisplacedHubMarker(cfg.IsHub(), update.Marker) {
		log.Printf("[hub] RELEASE_MARKER sin definir: se lee %s, el marker de una instalación, así que la versión informada puede ser la de otro despliegue", update.Marker)
	}
	// Las fotos heredadas del React solo se escalaron: recorta el aire
	// sobrante una vez para que ocupen el alto de la tarjeta.
	ui.OptimizeStoredChargerImages()
	srv.UI = ui
	log.Printf("[helios] UI templ servida por el binario")

	// Instalación que informa a un hub por envío: nadie la llama, ella abre la
	// conexión. Un hub no se informa a sí mismo.
	if cfg.PushesToHub() && !cfg.IsHub() {
		startHubPushLoop(srv, cfg.HubURL, cfg.HubPushToken, cfg.HubPushInterval)
	}

	addr := fmt.Sprintf(":%d", cfg.Port)
	log.Printf("helios-server go listening on %s (db=%s)", addr, cfg.DBPath)
	httpSrv := newHTTPServer(addr, srv.Routes())
	if err := httpSrv.ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

// startHubPushLoop envía el resumen de esta instalación al hub cada intervalo.
// Es el modo para redes que no admiten conexiones entrantes: solo salida, sin
// puertos nuevos y sin exponer la app. Un fallo se registra y se reintenta en
// el siguiente tick: el hub marca el sitio como stale y luego offline solo si
// dejan de llegar mensajes.
func startHubPushLoop(srv *api.Server, hubURL, token string, every time.Duration) {
	client := &http.Client{Timeout: 10 * time.Second}
	send := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		summary := srv.BuildSummary()
		if err := hubpkg.Send(ctx, client, hubURL, token, &summary); err != nil {
			log.Printf("[hub-push] no se pudo enviar el resumen: %v", err)
			return
		}
		log.Printf("[hub-push] resumen enviado a %s", hubURL)
	}
	go func() {
		// Primer envío inmediato: el tablero del hub no debe esperar un
		// intervalo entero tras arrancar la instalación.
		send()
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for range ticker.C {
			send()
		}
	}()
	log.Printf("[hub-push] informando a %s cada %s", hubURL, every)
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
		// WriteTimeout stays disabled: SSE streams are long-lived.
	}
}

// haSubscribeIDs une las entidades del panel, de los cargadores y de BYD para
// la suscripción a HA (cada lista ya viene deduplicada; se deduplica la unión).
func haSubscribeIDs(store *install.Store, extCfg extensions.Config) []string {
	ids := append(store.LiveEntities(), extensions.ChargerEntities(extCfg)...)
	ids = append(ids, extensions.BydEntities(extCfg)...)
	slices.Sort(ids)
	return slices.Compact(ids)
}

// startBackgroundLoops arranca los ticks del motor de alertas, la acumulación
// de cargadores, el flush de la cola push y el resumen diario.
func startBackgroundLoops(database *db.DB, client *ha.Client, store *install.Store, ext *extensions.Ext, extStore *extensions.Store, sol *solar.Solar, pushSvc *push.Service) {
	engine := alerts.New(database, client, store, func(tipo string, datos push.Datos, opts push.Options) {
		pushSvc.NotifyAll(tipo, datos, opts)
	})
	engine.LiveFn = func(h alerts.HA) alerts.LiveSnapshot {
		live := sol.ComputeLive(client)
		return alerts.LiveSnapshot{
			Soc:            live.Soc,
			BatteryPower:   live.BatteryPower,
			RespaldoKw:     live.RespaldoKw,
			NoRespaldadaKw: live.NoRespaldadaKw,
		}
	}
	// Cargadores con extensión activa: el motor vigila la carga programada
	// (push de inicio/fin) leyendo sus entidades HA en cada tick.
	engine.ChargersFn = func() []extensions.Charger {
		cfg := extStore.Get()
		if !extensions.ChargerActive(cfg) {
			return nil
		}
		return cfg.CarCharger.Chargers
	}

	kpisFn := func(dateStr string) (alerts.KpisResumen, error) {
		if dateStr == "" {
			dateStr = solar.TodayStr()
		}
		// Un día cerrado se consolida antes de leerlo, para que el informe
		// lleve exactamente las cifras del histórico. Si aun así no hay fila,
		// se devuelve error y no se envía nada: mejor sin informe que con
		// números de otra fuente.
		if dateStr != solar.TodayStr() {
			if _, err := sol.ConsolidateDaily(client); err != nil {
				log.Printf("[resumen] consolidación: %v", err)
			}
			if row, _ := database.DailyRowByDate(dateStr); row == nil {
				return alerts.KpisResumen{}, fmt.Errorf("sin fila daily consolidada para %s", dateStr)
			}
		}
		k, err := sol.GetKpis(client, dateStr, solar.PriceConfig{})
		if err != nil {
			return alerts.KpisResumen{}, err
		}
		return alerts.KpisResumen{
			ProductionKwh:  k.ProductionKwh,
			ConsumptionKwh: k.ConsumptionKwh,
			AutoconsumoPct: k.AutoconsumoPct,
		}, nil
	}

	// Tick de alertas: cada minuto.
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("[alerts] panic en tick: %v", r)
					}
				}()
				engine.Tick()
			}()
		}
	}()

	// Consolidación del histórico diario: cada 30 min (idempotente). El cierre
	// de ayer se escribe en cuanto HA publica las estadísticas del día, sin
	// depender de una hora exacta ni de que el proceso estuviera vivo a las
	// 00:00; además rellena cualquier hueco previo.
	go func() {
		ticker := time.NewTicker(30 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("[backfill] panic en consolidación: %v", r)
					}
				}()
				if rows, err := sol.ConsolidateDaily(client); err != nil {
					log.Printf("[backfill] consolidación: %v", err)
				} else if rows > 0 {
					log.Printf("[backfill] consolidación: %d filas", rows)
				}
				sol.BackfillDaySeries(client, ha.Stats{})
				if n := ext.SettleProvisional(client); n > 0 {
					log.Printf("[backfill] cargadores: %d días atrasados", n)
				}
			}()
		}
	}()

	// Acumulación de cargadores: cada 60 s.
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("[extensions] panic en acumulación: %v", r)
					}
				}()
				ext.AccumulateChargerDaily(client)
			}()
		}
	}()

	// Flush de la cola push (quiet hours): cada hora.
	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for range ticker.C {
			func() {
				defer func() {
					if r := recover(); r != nil {
						log.Printf("[push] panic en flush: %v", r)
					}
				}()
				pushSvc.FlushNotificationQueue()
			}()
		}
	}()

	// Backfill inicial (solo si daily está vacío) y curvas.
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[backfill] panic: %v", r)
			}
		}()
		time.Sleep(5 * time.Second)
		if rows, err := sol.ConsolidateDaily(client); err != nil {
			log.Printf("[backfill] error: %v", err)
		} else if rows > 0 {
			log.Printf("[backfill] histórico: %d filas", rows)
		}
		// Una sola vez por instalación: los ceros escritos antes de #340 siguen
		// en la tabla, y sin esto los arreglos de #340 y #351 no se ven en un
		// histórico ya consolidado (issue #354). Solo puede pasar cero a NULL, y
		// se planta si la reconstrucción no reproduce lo que hay en disco.
		if _, rep, err := sol.MaybeRepairHistoryZeros(client, version.Version); err != nil {
			log.Printf("[reparación] ceros del histórico: %v (%s)", err, rep)
		}
		if ran, rows := sol.BackfillDaySeries(client, ha.Stats{}); ran {
			log.Printf("[backfill] series: %d días", rows)
		}
		if n := ext.BackfillChargerHistory(client); n > 0 {
			log.Printf("[backfill] cargadores: %d días", n)
		}
		_ = extStore
	}()

	engine.ScheduleResumenDiario(kpisFn)
	engine.ScheduleResumenAnochecer(kpisFn)
}

// applyStoredPrices pone los precios guardados en Ajustes. El 0 vale: es lo que
// guarda quien no paga esa energía o no quiere la cifra de CO2.
func applyStoredPrices(database *db.DB, prices *solar.PriceConfig) {
	for key, dst := range map[string]*float64{
		"priceImportEur": &prices.PriceImport,
		"priceExportEur": &prices.PriceExport,
		"co2Factor":      &prices.Co2PerKwh,
	} {
		v, err := database.KVGet(key)
		if err != nil || v == "" {
			continue
		}
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 && !math.IsInf(f, 0) {
			*dst = f
		}
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func ensureBootstrapAdmin(database *db.DB, a *auth.Auth) error {
	username := os.Getenv("AUTH_USER")
	password := os.Getenv("AUTH_PASS")
	if username == "" || password == "" {
		return nil
	}
	existing, err := database.GetUserByUsername(username)
	if err != nil {
		return err
	}
	if existing != nil {
		return nil
	}
	if _, err := a.RegisterUser(username, password, lang.Default, "admin"); err != nil {
		return err
	}
	log.Printf("[helios] admin bootstrap creado: %s", username)
	return nil
}
