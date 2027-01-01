package extensions

import (
	"fmt"
	"math"
	"sort"
	"time"

	"helios-server/internal/db"
)

const (
	// suspectRunDays: una parada más larga no se pudo rellenar, así que tampoco
	// contar dos veces.
	suspectRunDays = 9
	// suspectSumKwh es el redondeo que se acepta al comparar con la suma.
	suspectSumKwh = 0.1
	// suspectMinKwh: por debajo es el consumo en reposo, y sumas iguales sobran.
	suspectMinKwh = 1.0
	// suspectHouseKwh es el desfase que se acepta entre los dos contadores.
	suspectHouseKwh = 0.5
)

// SuspectDay es un día cuya energía de cargador puede estar contada dos veces.
type SuspectDay struct {
	Date    string
	Charger string
	Kwh     float64
	Reason  string
}

// SuspectChargerDays busca los días que pueden llevar sumada la energía de los
// anteriores. Solo señala: una carga larga tras una parada se ve igual.
func SuspectChargerDays(days []db.ChargerDay) []SuspectDay {
	kwh := map[string]float64{}
	total := map[string]float64{}
	for _, d := range days {
		kwh[d.Charger+"|"+d.Date] = d.Kwh
		total[d.Date] += d.Kwh
	}
	var out []SuspectDay
	for _, d := range days {
		add := func(reason string) {
			out = append(out, SuspectDay{Date: d.Date, Charger: d.Charger, Kwh: d.Kwh, Reason: reason})
		}
		if d.HouseKwh != nil && total[d.Date] > *d.HouseKwh+suspectHouseKwh {
			add(fmt.Sprintf("los cargadores suman %.2f kWh y la casa entera consumió %.2f", total[d.Date], *d.HouseKwh))
			continue
		}
		day, err := time.Parse("2006-01-02", d.Date)
		if err != nil || d.Kwh < suspectMinKwh {
			continue
		}
		sum := 0.0
		for i := 1; i <= suspectRunDays; i++ {
			from := day.AddDate(0, 0, -i).Format("2006-01-02")
			v := kwh[d.Charger+"|"+from]
			if v == 0 {
				continue
			}
			sum += v
			if math.Abs(sum-d.Kwh) <= suspectSumKwh {
				add(fmt.Sprintf("igual a lo cargado desde el %s", from))
				break
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}
