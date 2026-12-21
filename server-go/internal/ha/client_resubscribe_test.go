package ha

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// fakeHAFailingSubscribe simula un HA que rechaza los primeros subscribe_entities
// (lo que hace mientras arranca: "Home Assistant is starting") y acepta el
// siguiente. Cuenta cuántos ha recibido.
func fakeHAFailingSubscribe(t *testing.T, frames *atomic.Int32, fallos int32) *httptest.Server {
	t.Helper()
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !endsWithWebSocket(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		conn.WriteJSON(map[string]any{"type": "auth_required"})
		var authMsg map[string]any
		if err := conn.ReadJSON(&authMsg); err != nil {
			return
		}
		conn.WriteJSON(map[string]any{"type": "auth_ok"})

		for {
			var msg map[string]any
			if err := conn.ReadJSON(&msg); err != nil {
				return
			}
			id := msg["id"]
			if msg["type"] == "subscribe_entities" {
				n := frames.Add(1)
				if n <= fallos {
					conn.WriteJSON(map[string]any{
						"id": id, "type": "result", "success": false,
						"error": map[string]any{"code": "unknown_error", "message": "Home Assistant is starting"},
					})
					continue
				}
			}
			conn.WriteJSON(map[string]any{"id": id, "type": "result", "success": true, "result": nil})
		}
	}))
}

// Un subscribe_entities fallido no se reintentaba nunca: el socket quedaba
// abierto, IsConnected() seguía en true y la app servía valores congelados sin
// disparar la alerta de "sin conexión con Home Assistant". Peor: la lista ya
// constaba como enviada, así que cualquier SubscribeEntities posterior con la
// misma lista se deduplicaba y tampoco mandaba nada.
func TestSubscribeRetriesAfterFailure(t *testing.T) {
	var frames atomic.Int32
	srv := fakeHAFailingSubscribe(t, &frames, 1)
	defer srv.Close()

	client := NewClient(srv.URL, "good-token")
	client.Start()
	defer client.Stop()

	if !waitFor(t, client.IsConnected, 2*time.Second) {
		t.Fatal("el cliente no conectó")
	}

	// El primer intento lo rechaza HA; el segundo entra.
	err := client.SubscribeEntities([]string{"sensor.a"})
	if err == nil {
		t.Fatal("el primer subscribe debe devolver el error de HA")
	}
	if client.SubscriptionHealthy() {
		t.Fatal("la suscripción no está confirmada: no puede darse por sana")
	}

	// La misma lista TIENE que reenviarse: es la oportunidad de arreglarlo.
	if err := client.SubscribeEntities([]string{"sensor.a"}); err != nil {
		t.Fatalf("reintento con la misma lista: %v", err)
	}
	if !waitFor(t, func() bool { return frames.Load() >= 2 }, 3*time.Second) {
		t.Fatalf("frames = %d: la lista no se reenvió tras el fallo", frames.Load())
	}
	if !client.SubscriptionHealthy() {
		t.Fatal("tras el subscribe correcto la suscripción debe constar como sana")
	}
}

// La resuscripción de auth_ok reintenta sola: si HA rechaza el primer comando
// mientras arranca, el cliente insiste sin esperar a que nadie llame.
func TestResubscribeRetriesOnItsOwn(t *testing.T) {
	var frames atomic.Int32
	srv := fakeHAFailingSubscribe(t, &frames, 1)
	defer srv.Close()

	client := NewClient(srv.URL, "good-token")
	// Lista guardada antes de conectar: auth_ok dispara resubscribe.
	if err := client.SubscribeEntities([]string{"sensor.a"}); err != nil {
		t.Fatalf("guardar la lista sin conexión: %v", err)
	}
	client.Start()
	defer client.Stop()

	if !waitFor(t, client.SubscriptionHealthy, 10*time.Second) {
		t.Fatalf("la suscripción no se recuperó sola (frames = %d)", frames.Load())
	}
	if frames.Load() < 2 {
		t.Fatalf("frames = %d: debería haber reintentado tras el rechazo", frames.Load())
	}
}
