package main

import (
	"fmt"
	"os"
	"time"

	"helios-server/internal/config"
	"helios-server/internal/db"
	"helios-server/internal/ha"
	"helios-server/internal/install"
	"helios-server/internal/solar"
)

func main() {
	cfg, _ := config.Load()
	database, err := db.Open(cfg.DBPath)
	if err != nil {
		fmt.Println("db:", err)
		os.Exit(1)
	}
	t := install.ResolveInstall(database)
	fmt.Printf("grid mode=%q attrsId=%v sensorId=%v importId=%v exportId=%v\n",
		t.Grid.Mode, deref(t.Grid.AttrsID), deref(t.Grid.SensorID), deref(t.Grid.ImportID), deref(t.Grid.ExportID))

	client := ha.NewClient(cfg.HAOSURL, cfg.HAOSToken)
	client.Start()
	deadline := time.Now().Add(20 * time.Second)
	for !client.IsConnected() && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
	}
	for _, id := range []string{"sensor.solis_scraper", "sensor.inversor_solis_a8c4a3_red_potencia", "sensor.solis_potencia_actual", "sensor.vivienda_medidor_power"} {
		st, ok := client.GetState(id)
		attrs := st.Attributes
		fmt.Printf("%-45s ok=%v state=%q unit=%v currentGridPower=%v dir=%v\n",
			id, ok, st.State, attrs["unit_of_measurement"], attrs["currentGridPower"], attrs["gridDirection"])
	}

	p := solar.ReadLivePower(t, client)
	fmt.Printf("Produccion=%.3f kW Grid=%.3f Battery=%.3f gridDown=%v configured=%v\n",
		p.Production, p.Grid, p.BatteryPower, p.GridDown, p.GridConfigured)
	hc := p.HouseConsumption(0, false)
	fmt.Printf("Consumo casa=%.3f kW ok=%v fromGrid=%v\n", hc.Kw, hc.OK, hc.FromGrid)
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
