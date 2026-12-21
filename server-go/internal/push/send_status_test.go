package push

import (
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

// TestSendHandlesErrorStatusWithoutError: el envío devuelve (status, nil) para
// cualquier respuesta no 2xx, así que un 403 (el que manda FCM con
// VapidPkHashMismatch cuando el par VAPID ha cambiado) llegaba al log de error
// con err == nil y reventaba el proceso entero: el panic ocurre dentro de una
// goroutine de envío que no tiene recover propio.
func TestSendHandlesErrorStatusWithoutError(t *testing.T) {
	for _, status := range []int{400, 401, 403, 406, 413, 301} {
		d := testDB(t)
		uid := mkUser(t, d, "u1", "es")
		s := newTestService(d)
		d.UpsertPushSubscription("s1", uid, "https://push.example/1", "p", "a", "ua", time.Now().UnixMilli())

		s.SetSendFn(func(*webpush.Subscription, []byte, *webpush.Options) (int, error) {
			return status, nil
		})

		res := s.NotifyUsers([]string{uid}, "bateria_baja", Datos{}, Options{})
		if res.Fallidos != 1 {
			t.Fatalf("status %d: fallidos = %d, esperado 1", status, res.Fallidos)
		}
		if res.Enviados != 0 {
			t.Fatalf("status %d: enviados = %d", status, res.Enviados)
		}
	}
}

// TestSendKeepsSubscriptionOnErrorStatus: solo 404 y 410 significan que el
// navegador ha retirado la suscripción. Un 403 por claves VAPID rotadas no
// debe borrarla, pero tampoco puede reintentarse en bucle.
func TestSendKeepsSubscriptionOnErrorStatus(t *testing.T) {
	d := testDB(t)
	uid := mkUser(t, d, "u1", "es")
	s := newTestService(d)
	d.UpsertPushSubscription("s1", uid, "https://push.example/1", "p", "a", "ua", time.Now().UnixMilli())

	intentos := 0
	s.SetSendFn(func(*webpush.Subscription, []byte, *webpush.Options) (int, error) {
		intentos++
		return 403, nil
	})

	s.NotifyUsers([]string{uid}, "bateria_baja", Datos{}, Options{})

	if intentos != 1 {
		t.Fatalf("intentos = %d: un 403 no se arregla reintentando", intentos)
	}
	subs, err := d.SubscriptionsByUser(uid)
	if err != nil {
		t.Fatalf("subs: %v", err)
	}
	if len(subs) != 1 {
		t.Fatalf("suscripciones = %d: un 403 no significa que el navegador la haya retirado", len(subs))
	}
}
