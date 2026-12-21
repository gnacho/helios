package solar

import "testing"

// Los porcentajes solo se recortaban por arriba. Con importación por encima del
// consumo consolidado (batería cargada desde la red sin que esa carga entre en
// el consumo) la autosuficiencia salía negativa, y ese número iba tal cual al
// aviso push ("Autoconsumo -11%") y a un width de CSS, donde es una declaración
// inválida que el navegador descarta.
func TestDayPercentagesClampedToZero(t *testing.T) {
	// Importación (20) por encima del consumo (12): autosuficiencia negativa.
	ac, as := DayPercentages(10, 12, 20, 0)
	if as < 0 {
		t.Fatalf("autosuficiencia = %v, no puede ser negativa", as)
	}
	if as != 0 {
		t.Fatalf("autosuficiencia = %v, esperado 0", as)
	}
	if ac < 0 {
		t.Fatalf("autoconsumo = %v, no puede ser negativa", ac)
	}

	// Exportación (15) por encima de la producción (10): autoconsumo negativo.
	ac, _ = DayPercentages(10, 20, 0, 15)
	if ac != 0 {
		t.Fatalf("autoconsumo = %v, esperado 0", ac)
	}

	// Un día normal sigue dando lo de siempre.
	ac, as = DayPercentages(20, 25, 5, 4)
	if ac != 80 {
		t.Fatalf("autoconsumo = %v, esperado 80", ac)
	}
	if as != 80 {
		t.Fatalf("autosuficiencia = %v, esperado 80", as)
	}
}
