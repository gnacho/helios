package db

import (
	"database/sql"
	"fmt"
)

// OpenReadOnly abre una base existente sin migrarla ni poder escribir en ella.
func OpenReadOnly(path string) (*DB, error) {
	sqldb, err := sql.Open("sqlite", fmt.Sprintf("file:%s?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)", path))
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	sqldb.SetMaxOpenConns(1)
	if err := sqldb.Ping(); err != nil {
		sqldb.Close()
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	return &DB{db: sqldb}, nil
}

// ChargerDay es la energía de un cargador en un día, con el consumo de la casa.
type ChargerDay struct {
	Date     string
	Charger  string
	Kwh      float64
	HouseKwh *float64 // nil: ese día no tiene balance
}

// ChargerDays devuelve los días con energía de todos los cargadores, por
// cargador y fecha.
func (d *DB) ChargerDays() ([]ChargerDay, error) {
	rows, err := d.db.Query(
		`SELECT c.date, c.charger, c.kwh, d.consumption_kwh
		 FROM daily_charger c LEFT JOIN daily d ON d.date = c.date
		 WHERE c.kwh > 0 ORDER BY c.charger, c.date`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ChargerDay
	for rows.Next() {
		var r ChargerDay
		if err := rows.Scan(&r.Date, &r.Charger, &r.Kwh, &r.HouseKwh); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
