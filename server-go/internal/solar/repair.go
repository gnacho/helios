package solar

import (
	"fmt"
	"log"
	"math"
	"sort"
	"time"

	"helios-server/internal/db"
)

// Before #340 a missing source was written as a zero, so the history on disk
// cannot tell "the meter read nothing" from "there was no meter": both are 0.
// #340 fixed the writing and #351 fixed the painting, but neither touches the
// rows already stored, and on a real installation that is most of the history:
// a year of pages still reporting "Consumo 0,0 kWh" and "Autoconsumo 100 %"
// because the zeros are sitting in the table.
//
// A plain UPDATE of zero to NULL is not available: there are late zeros that
// are genuine readings, days when nothing really was exported, and they look
// exactly like the written ones. The only way to tell them apart is to
// recompute the day from the source, which is what this does.

// zeroRepairColumns lists the columns the repair may touch, with the accessors
// it needs on both sides. inverters_kwh is deliberately absent: it is a JSON
// blob, not a measurement, and production_kwh carries the same information.
var zeroRepairColumns = []struct {
	name string
	get  func(db.DailyRow) *float64
}{
	{"production_kwh", func(r db.DailyRow) *float64 { return r.ProductionKwh }},
	{"consumption_kwh", func(r db.DailyRow) *float64 { return r.ConsumptionKwh }},
	{"grid_import_kwh", func(r db.DailyRow) *float64 { return r.GridImportKwh }},
	{"grid_export_kwh", func(r db.DailyRow) *float64 { return r.GridExportKwh }},
	{"battery_charged_kwh", func(r db.DailyRow) *float64 { return r.BatteryChargedKwh }},
	{"battery_discharged_kwh", func(r db.DailyRow) *float64 { return r.BatteryDischargedKwh }},
	{"solis_kwh", func(r db.DailyRow) *float64 { return r.SolisKwh }},
	{"fox_kwh", func(r db.DailyRow) *float64 { return r.FoxKwh }},
}

// ZeroRepairReport is what the repair did, or refused to do.
type ZeroRepairReport struct {
	// Compared is the number of days present both on disk and in the
	// recomputation. Days the reconstruction discards (#316) are not compared.
	Compared int
	// Rows is how many days had at least one column nulled, Columns the count
	// per column.
	Rows    int
	Columns map[string]int
	// Checked and Agreed measure the recomputation against the stored
	// production: a day with a stored non-zero production that comes back the
	// same is a day the statistics still cover.
	Checked int
	Agreed  int
	// Unverified counts days that carry a written zero but whose own stored
	// production the recomputation could not reproduce, so the repair left
	// them alone. On a history older than the statistics this is most of them,
	// and saying so is the difference between "nothing to fix" and "could not
	// prove anything about these days".
	Unverified int
	// Disagreements counts columns where the recomputation says something
	// different from what is stored, which the repair deliberately does not
	// act on: it only ever turns a zero into a NULL, never rewrites a figure.
	// Counting them keeps that limitation visible in the log instead of
	// silently passing for a clean run.
	Disagreements int
	// Aborted is set when the recomputation does not reproduce what is stored,
	// and Reason says why. Nothing is written in that case.
	Aborted bool
	Reason  string
}

func (r ZeroRepairReport) String() string {
	if r.Aborted {
		return "abortada: " + r.Reason
	}
	cols := make([]string, 0, len(r.Columns))
	for c := range r.Columns {
		cols = append(cols, c)
	}
	sort.Strings(cols)
	s := fmt.Sprintf("%d días comparados, %d corregidos, %d sin poder verificar, %d discrepancias no tocadas (%d/%d días de producción reproducidos)",
		r.Compared, r.Rows, r.Unverified, r.Disagreements, r.Agreed, r.Checked)
	for _, c := range cols {
		s += fmt.Sprintf("; %s=%d", c, r.Columns[c])
	}
	return s
}

// The repair trusts the recomputation to say "this column had no source", so
// it may only act on days where that trust is earned. The proof is per day and
// it is the day's own stored production: if the recomputation reproduces it,
// the statistics reach that day and the recomputation is reading the same
// history, so its silence about the other columns is a fact about the day.
// If it does not, the statistics have been purged past that point and the
// silence means nothing, so the day is left alone and counted as unverified.
//
// A share of the whole history is the wrong shape for this gate: a measured
// installation keeps three years of daily rows while Home Assistant's
// statistics start when each sensor was created, so the global agreement sits
// at 59 % and a floor would refuse to repair even the days it can prove.
//
// minAgreed is the one global check left: with three days reproduced out of
// three any ratio is perfect and means nothing, so the repair wants a real
// sample of verified days before it writes anything at all.
const minAgreed = 30

// RepairHistoryZeros nulls the zeros that were written for want of a source,
// and only those. It recomputes the history from the statistics and compares,
// column by column:
//
//   - stored 0 and recomputed "no source", on a day whose stored production the
//     recomputation reproduces: written zero, nulled.
//   - the same on a day it cannot reproduce: left alone and counted as
//     unverified, because there the statistics have been purged and "no source"
//     only means "not any more".
//   - stored non-zero and recomputed "no source": left alone and counted as a
//     disagreement, because losing a measurement is worse than keeping a doubt.
//   - stored and recomputed both present but different: left alone, same
//     reason.
//
// So the only edit it can make is zero to NULL. It cannot change a figure and
// it cannot delete a measurement, which is what makes it safe to run against a
// database with three years of history in it.
func (s *Solar) RepairHistoryZeros(haReader HAReader) (ZeroRepairReport, error) {
	rep := ZeroRepairReport{Columns: map[string]int{}}

	computed, err := s.computeDailyRows(haReader, time.Date(2024, 1, 1, 0, 0, 0, 0, time.Local))
	if err != nil {
		return rep, err
	}
	if len(computed) == 0 {
		rep.Aborted = true
		rep.Reason = "la reconstrucción no devolvió ningún día"
		return rep, nil
	}

	today := TodayStr()
	// Planned changes are collected first and applied afterwards: the decision
	// to write at all depends on the whole comparison, not on each day.
	type plan struct {
		date string
		cols []string
	}
	var planned []plan

	for _, c := range computed {
		if c.Date >= today {
			// Today is still being written by the live path, and its row is
			// not a closed day.
			continue
		}
		stored, err := s.DB.DailyRowByDate(c.Date)
		if err != nil {
			return rep, err
		}
		if stored == nil {
			continue
		}
		rep.Compared++

		// verified: the statistics reach this day, so the recomputation's
		// silence about a column is a fact and not a gap in the retention.
		verified := false
		if p := stored.ProductionKwh; p != nil && *p != 0 {
			rep.Checked++
			if q := c.ProductionKwh; q != nil && math.Abs(*p-*q) <= 0.02 {
				rep.Agreed++
				verified = true
			}
		}

		var cols []string
		unverified := false
		for _, col := range zeroRepairColumns {
			have, want := col.get(*stored), col.get(c)
			switch {
			case have == nil:
				// Ya es NULL: no hay nada que decidir.
			case want == nil && *have == 0:
				// El cero que escribió el código viejo por falta de fuente,
				// pero solo cuenta si las estadísticas llegan a este día.
				if verified {
					cols = append(cols, col.name)
				} else {
					unverified = true
				}
			case want == nil:
				// Hay una medida en disco y la reconstrucción no la tiene.
				rep.Disagreements++
			case math.Abs(*have-*want) > 0.02:
				// Ambas tienen cifra y no coinciden.
				rep.Disagreements++
			}
		}
		if unverified {
			rep.Unverified++
		}
		if len(cols) > 0 {
			planned = append(planned, plan{date: c.Date, cols: cols})
		}
	}

	if rep.Agreed < minAgreed {
		rep.Aborted = true
		rep.Reason = fmt.Sprintf("solo %d días de producción reproducidos de %d contrastados, hacen falta %d: las estadísticas no alcanzan este histórico",
			rep.Agreed, rep.Checked, minAgreed)
		return rep, nil
	}

	for _, p := range planned {
		if err := s.DB.NullDailyColumns(p.date, p.cols); err != nil {
			return rep, err
		}
		rep.Rows++
		for _, c := range p.cols {
			rep.Columns[c]++
		}
	}
	return rep, nil
}

// repairedZerosKey marks the repair as done so it does not re-run on every
// start. It stores the version that ran it, which is also the answer to "did
// this installation get the fix".
//
// The key is versioned by the change to the recomputation, not by release. The
// first pass (#358) ran with a recomputation that turned an incomplete balance
// into a consumption, so it counted the zeros written on those days as
// disagreements and left them in place (#368). A new key makes installations
// that already ran it run once more with the corrected recomputation; the old
// key stays in kv as the record of the first pass.
const repairedZerosKey = "history:zeros-repaired:368"

// MaybeRepairHistoryZeros runs the repair once per installation. An abort is
// not recorded: if the statistics were not reachable this time they may be the
// next, and a database left with the written zeros is exactly the state this
// is meant to leave behind.
func (s *Solar) MaybeRepairHistoryZeros(haReader HAReader, version string) (bool, ZeroRepairReport, error) {
	done, err := s.DB.KVGet(repairedZerosKey)
	if err != nil {
		return false, ZeroRepairReport{}, err
	}
	if done != "" {
		return false, ZeroRepairReport{}, nil
	}
	rep, err := s.RepairHistoryZeros(haReader)
	if err != nil {
		return false, rep, err
	}
	if rep.Aborted {
		log.Printf("[reparación] ceros del histórico: %s", rep)
		return false, rep, nil
	}
	if err := s.DB.KVSet(repairedZerosKey, version); err != nil {
		return true, rep, err
	}
	log.Printf("[reparación] ceros del histórico: %s", rep)
	return true, rep, nil
}
