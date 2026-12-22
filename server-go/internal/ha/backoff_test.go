package ha

import (
	"testing"
	"time"
)

// TestReconnectDelayIsInSeconds covers #336: the backoff was computed in
// milliseconds and converted with time.Duration(x), which reads as
// nanoseconds, so the intended thirty second ceiling was thirty microseconds
// and a dead Home Assistant turned into a tight reconnect loop. Measured in
// production: 877 attempts in a single second and 168.167 in one day.
func TestReconnectDelayIsInSeconds(t *testing.T) {
	// With jitter at 0.5 the factor is exactly 1, so the delay is the base.
	for _, c := range []struct {
		retries int
		want    time.Duration
	}{
		{0, 1 * time.Second},
		{1, 2 * time.Second},
		{2, 4 * time.Second},
		{3, 8 * time.Second},
		{4, 16 * time.Second},
		{5, 30 * time.Second},
		{20, 30 * time.Second},
	} {
		if got := reconnectDelay(c.retries, 0.5); got != c.want {
			t.Fatalf("reintento %d espera %v, quiero %v", c.retries, got, c.want)
		}
	}
}

// TestReconnectDelayNeverBurnsTheCPU is the guard that matters: whatever the
// jitter and the attempt number, no delay may be short enough to let the loop
// run hundreds of times per second.
func TestReconnectDelayNeverBurnsTheCPU(t *testing.T) {
	const floor = 400 * time.Millisecond // half of the first second, minus slack
	for retries := 0; retries < 50; retries++ {
		for _, j := range []float64{0, 0.001, 0.25, 0.5, 0.75, 0.999} {
			d := reconnectDelay(retries, j)
			if d < floor {
				t.Fatalf("reintento %d con jitter %.3f espera %v: por debajo de %v el bucle quema la CPU", retries, j, d, floor)
			}
			if d > 45*time.Second {
				t.Fatalf("reintento %d con jitter %.3f espera %v: demasiado, la reconexión se percibe muerta", retries, j, d)
			}
		}
	}
}

// TestReconnectDelayKeepsItsJitter makes sure the fix did not flatten the
// spread: two installations reconnecting at the same moment must not line up.
func TestReconnectDelayKeepsItsJitter(t *testing.T) {
	low, high := reconnectDelay(10, 0), reconnectDelay(10, 0.999)
	if low == high {
		t.Fatal("el jitter ha desaparecido: todas las instalaciones reconectarían a la vez")
	}
	if high < low*2 {
		t.Fatalf("el jitter se ha encogido: %v .. %v, se espera un rango de 1 a 3", low, high)
	}
}
