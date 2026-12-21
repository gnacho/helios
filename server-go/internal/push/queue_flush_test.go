package push

import (
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

// TestFlushKeepsQueueWhenSendFails: el resumen de las horas de silencio es la
// única vía por la que el usuario se entera de lo que pasó de madrugada. Si el
// envío falla, las filas tienen que seguir ahí para el paso horario siguiente.
func TestFlushKeepsQueueWhenSendFails(t *testing.T) {
	d := testDB(t)
	uid := mkUser(t, d, "u1", "es")
	s := newTestService(d)
	d.UpsertPushSubscription("s1", uid, "https://push.example/1", "p", "a", "ua", time.Now().UnixMilli())

	for i := 0; i < 3; i++ {
		d.EnqueueNotification(newUUID(), uid, "bateria_baja", "normal", `{"soc":10}`, time.Now().UnixMilli())
	}

	s.SetSendFn(func(*webpush.Subscription, []byte, *webpush.Options) (int, error) {
		return 500, nil
	})

	s.FlushNotificationQueue()

	groups, err := d.QueueGroups()
	if err != nil {
		t.Fatalf("groups: %v", err)
	}
	if len(groups) != 1 || groups[0].Total != 3 {
		t.Fatalf("la cola debe conservarse si el resumen no se entrega: %v", groups)
	}
}

// TestFlushDeletesPerSeverity: QueueGroups agrupa por (user, tipo, severity),
// así que el borrado tiene que usar esa misma clave. Antes, el primer grupo
// borraba también las filas del segundo y este mandaba un aviso extra con un
// recuento de filas que ya no existían.
func TestFlushDeletesPerSeverity(t *testing.T) {
	d := testDB(t)
	uid := mkUser(t, d, "u1", "es")
	s := newTestService(d)
	d.UpsertPushSubscription("s1", uid, "https://push.example/1", "p", "a", "ua", time.Now().UnixMilli())

	for i := 0; i < 2; i++ {
		d.EnqueueNotification(newUUID(), uid, "bateria_baja", "normal", `{"soc":20}`, time.Now().UnixMilli())
	}
	d.EnqueueNotification(newUUID(), uid, "bateria_baja", "critical", `{"soc":5}`, time.Now().UnixMilli())

	totales := []float64{}
	s.SetSendFn(func(*webpush.Subscription, []byte, *webpush.Options) (int, error) {
		return 201, nil
	})

	groups, err := d.QueueGroups()
	if err != nil {
		t.Fatalf("groups: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("esperados 2 grupos (normal y critical), hay %d: %v", len(groups), groups)
	}
	for _, g := range groups {
		totales = append(totales, float64(g.Total))
	}

	// Borrar el grupo 'normal' no puede tocar las filas de 'critical'.
	if err := d.DeleteQueueFor(uid, "bateria_baja", "normal"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	rest, err := d.QueueGroups()
	if err != nil {
		t.Fatalf("groups: %v", err)
	}
	if len(rest) != 1 || rest[0].Severity != "critical" || rest[0].Total != 1 {
		t.Fatalf("el borrado de una severidad no debe afectar a la otra: %v", rest)
	}

	// Y el flush completo vacía las dos, con un aviso por grupo.
	s.FlushNotificationQueue()
	final, err := d.QueueGroups()
	if err != nil {
		t.Fatalf("groups: %v", err)
	}
	if len(final) != 0 {
		t.Fatalf("cola no vaciada tras un envío correcto: %v", final)
	}
}
