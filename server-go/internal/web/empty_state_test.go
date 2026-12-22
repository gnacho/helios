package web

import (
	"strings"
	"testing"
	"time"

	"helios-server/internal/db"
)

func onDay(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

// TestEmptyDetailNamesTheRealFirstDay covers #339: the sentence under the empty
// state was one fixed translation with "marzo de 2023" written inside it, so
// every installation was told it started recording on one particular roof's
// date. Measured: the installation at home has 2024-01-15 as its first row and
// zero rows in 2023, and Montesol started on 2026-12-22, and both printed
// March 2023.
func TestEmptyDetailNamesTheRealFirstDay(t *testing.T) {
	hist := []db.DailyRow{
		{Date: "2024-01-15"},
		{Date: "2024-01-16"},
		{Date: "2026-12-21"},
	}
	today := onDay("2026-12-23")

	got := emptyDetail("es", PeriodAno, onDay("2023-01-01"), today, hist)
	if !strings.Contains(got, "15 de enero de 2024") {
		t.Fatalf("no nombra el primer día real: %q", got)
	}
	if strings.Contains(got, "2023") {
		t.Fatalf("sigue hablando de 2023 en un histórico que empieza en 2024: %q", got)
	}
	if strings.Contains(got, "futur") {
		t.Fatalf("llama futuro a un periodo pasado: %q", got)
	}

	// English and Chinese carry the date too, so no language is left with a
	// sentence that cannot name it.
	if en := emptyDetail("en", PeriodAno, onDay("2023-01-01"), today, hist); !strings.Contains(en, "January 15, 2024") {
		t.Fatalf("en: %q", en)
	}
	if zh := emptyDetail("zh-CN", PeriodAno, onDay("2023-01-01"), today, hist); !strings.Contains(zh, "2024年1月15日") {
		t.Fatalf("zh: %q", zh)
	}
}

// TestEmptyDetailTellsTheThreeReasonsApart is the other half of #339: a period
// in the past was told there are no records for future dates.
func TestEmptyDetailTellsTheThreeReasonsApart(t *testing.T) {
	hist := []db.DailyRow{{Date: "2024-01-15"}, {Date: "2026-12-21"}}
	today := onDay("2026-12-23")

	past := emptyDetail("es", PeriodDia, onDay("1999-01-01"), today, hist)
	future := emptyDetail("es", PeriodDia, onDay("2030-01-01"), today, hist)
	gap := emptyDetail("es", PeriodDia, onDay("2025-06-15"), today, hist)

	if past == future {
		t.Fatalf("1999 y 2030 reciben la misma explicación: %q", past)
	}
	if gap == past || gap == future {
		t.Fatalf("un hueco dentro del rango no se distingue: hueco=%q pasado=%q futuro=%q", gap, past, future)
	}
	if !strings.Contains(future, "ocurrido") {
		t.Fatalf("el futuro no dice que aún no ha ocurrido: %q", future)
	}
	if strings.Contains(past, "futur") {
		t.Fatalf("1999 sigue siendo futuro para la app: %q", past)
	}

	// An installation with nothing at all must not name a first day it does
	// not have.
	if none := emptyDetail("es", PeriodDia, onDay("2026-12-01"), today, nil); strings.Contains(none, "20") {
		t.Fatalf("sin un solo día registrado se inventa una fecha: %q", none)
	}
}
