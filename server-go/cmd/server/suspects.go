package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"helios-server/internal/config"
	"helios-server/internal/db"
	"helios-server/internal/extensions"
)

// cmdListChargerDuplicates lista los días que pueden tener energía del cargador
// contada dos veces. Solo lee: corregirlos es decisión de quien conoce la casa.
const cmdListChargerDuplicates = "list-charger-duplicates"

func runListChargerDuplicates(args []string, out io.Writer) error {
	fs := flag.NewFlagSet(cmdListChargerDuplicates, flag.ContinueOnError)
	path := fs.String("db", "", "base de datos a revisar (por defecto, la del servicio)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *path == "" {
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("config: %w", err)
		}
		*path = cfg.DBPath
	}
	if _, err := os.Stat(*path); err != nil {
		return err
	}
	database, err := db.OpenReadOnly(*path)
	if err != nil {
		return err
	}
	defer database.Close()

	days, err := database.ChargerDays()
	if err != nil {
		return err
	}
	suspects := extensions.SuspectChargerDays(days)
	fmt.Fprintf(out, "días con carga revisados: %d\ndías sospechosos: %d\n", len(days), len(suspects))
	for _, s := range suspects {
		fmt.Fprintf(out, "  - %s %s: %.2f kWh, %s\n", s.Date, s.Charger, s.Kwh, s.Reason)
	}
	return nil
}
