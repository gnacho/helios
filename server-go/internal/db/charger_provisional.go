package db

import "database/sql"

// ChargerMove quita de un día la energía que se le sumó de forma provisional.
// PvKwh nil: aquella suma no llevaba reparto solar.
type ChargerMove struct {
	Date  string
	Kwh   float64
	PvKwh *float64
}

// AddChargerKwhProvisional suma kWh a un día y guarda en la misma transacción
// el apunte (kv) que permitirá moverlos. pvKwh nil deja el reparto sin tocar.
func (d *DB) AddChargerKwhProvisional(date, charger string, kwh float64, pvKwh *float64, kvKey, kvValue string) error {
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if pvKwh != nil {
		err = addChargerKwh(tx, date, charger, kwh, *pvKwh)
	} else {
		err = addChargerKwhUnknownPV(tx, date, charger, kwh)
	}
	if err != nil {
		return err
	}
	if err := kvSet(tx, kvKey, kvValue); err != nil {
		return err
	}
	return tx.Commit()
}

// SetChargerKwhMoving escribe un día vacío y, si lo ha escrito, quita del día
// provisional lo que ya se había contado y actualiza el apunte. Todo o nada: a
// medias la energía contaría dos veces o ninguna.
func (d *DB) SetChargerKwhMoving(date, charger string, kwh float64, pvKwh *float64, move ChargerMove, kvKey, kvValue string) error {
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	wrote, err := setChargerKwhIfNull(tx, date, charger, kwh, pvKwh)
	if err != nil || !wrote {
		return err
	}
	pv := 0.0
	if move.PvKwh != nil {
		pv = *move.PvKwh
	}
	if _, err := tx.Exec(
		`UPDATE daily_charger SET
		   kwh = ROUND(MAX(0, kwh - ?), 3),
		   pv_kwh = ROUND(MIN(MAX(0, pv_kwh - ?), MAX(0, kwh - ?)), 3)
		 WHERE date = ? AND charger = ? AND kwh IS NOT NULL`,
		move.Kwh, pv, move.Kwh, move.Date, charger,
	); err != nil {
		return err
	}
	if err := kvSet(tx, kvKey, kvValue); err != nil {
		return err
	}
	return tx.Commit()
}

// execer es lo común a *sql.DB y *sql.Tx.
type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}
