package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"helios-server/internal/update"
)

// streamRecorder records writes so the race detector can observe whether the
// subscriber callback and the handler loop share the response writer.
type streamRecorder struct {
	header http.Header
	writes atomic.Int64
	data   []byte
	mu     sync.Mutex
}

func (w *streamRecorder) Header() http.Header {
	if w.header == nil {
		w.header = http.Header{}
	}
	return w.header
}

func (w *streamRecorder) Write(p []byte) (int, error) {
	w.writes.Add(1)
	w.mu.Lock()
	w.data = append(w.data, p...)
	w.mu.Unlock()
	return len(p), nil
}

func (w *streamRecorder) WriteHeader(int) {}

func (w *streamRecorder) Flush() {}

// contains reports whether something written so far carries s.
func (w *streamRecorder) contains(s string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return bytes.Contains(w.data, []byte(s))
}

// waitFor polls until cond holds, and fails with what it was waiting for. The
// two tests below used to sleep for a fixed window instead and read the
// counter afterwards, which measured the machine rather than the handler: they
// passed on an idle box and failed when something else was using the cores
// (#362). WatchProgress polls the file every 500 ms, so the ceiling only has
// to be generous, never exact, and a loaded machine now takes longer instead
// of failing.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("expirado esperando a que %s", what)
}

// TestUpdateStreamSerializesWrites drives the real WatchProgress goroutine so
// progress events reach the subscriber callback while the handler loop writes
// heartbeats. Both write to the same ResponseWriter, so the handler must
// serialize them instead of relying on the writer being concurrency-safe.
func TestUpdateStreamSerializesWrites(t *testing.T) {
	srv, _, router := newSecurityRouter(t)
	cookie := securityLogin(t, router, securityAdminUser, securityAdminPass)

	previous := updateHeartbeatInterval
	updateHeartbeatInterval = time.Millisecond
	defer func() { updateHeartbeatInterval = previous }()

	// The watcher polls the file, so its interval is the floor of how long
	// each event takes to appear. At the production 500 ms the six events
	// below cost three seconds of wall clock on every run, pass or fail.
	prevPoll := update.ProgressPollInterval
	update.ProgressPollInterval = 5 * time.Millisecond
	defer func() { update.ProgressPollInterval = prevPoll }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodGet, "/api/update/stream", nil).WithContext(ctx)
	req.Host = "helios.example"
	req.AddCookie(cookie)
	rec := &streamRecorder{}
	go router.ServeHTTP(rec, req)

	// The handler subscribes and only then writes its first event, so that
	// first write is the proof that the subscription is in place: waiting for
	// it is both the condition the old sleep was guessing at and the thing
	// that has to happen before the file is touched.
	waitFor(t, "el handler escriba su primer evento", func() bool { return rec.writes.Load() > 0 })

	progress := filepath.Join(srv.dataDir, "update-progress.json")
	for i := 0; i < 6; i++ {
		step := fmt.Sprintf("descarga-%d", i)
		line := fmt.Sprintf(`{"step":%q,"pct":%d,"ts":%d}`, step, i*8, time.Now().Unix())
		if err := os.WriteFile(progress, []byte(line), 0o644); err != nil {
			t.Fatalf("write progress: %v", err)
		}
		// Each event has to come out the other end while the heartbeat loop
		// writes every millisecond, which is the concurrency the race
		// detector is here to observe. Asserting on the event instead of on
		// the clock also makes the test say more than it used to: before, six
		// dropped events still left the heartbeats to satisfy writes != 0.
		waitFor(t, "el evento "+step+" llegue al stream", func() bool { return rec.contains(step) })
	}

	cancel()

	if rec.writes.Load() == 0 {
		t.Fatal("no se escribió ningún evento en el stream")
	}
}

// The subscriber callback runs on the WatchProgress goroutine. If it wrote to
// the ResponseWriter directly it would race with the handler loop, so every
// write must happen while holding a single-writer guarantee. This test checks
// the structural invariant: the callback only hands work to the handler.
func TestUpdateStreamNeverWritesFromSubscriber(t *testing.T) {
	srv, _, router := newSecurityRouter(t)
	cookie := securityLogin(t, router, securityAdminUser, securityAdminPass)

	previous := updateHeartbeatInterval
	updateHeartbeatInterval = time.Hour
	defer func() { updateHeartbeatInterval = previous }()

	prevPoll := update.ProgressPollInterval
	update.ProgressPollInterval = 5 * time.Millisecond
	defer func() { update.ProgressPollInterval = prevPoll }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	req := httptest.NewRequest(http.MethodGet, "/api/update/stream", nil).WithContext(ctx)
	req.Host = "helios.example"
	req.AddCookie(cookie)
	rec := &streamRecorder{}
	go router.ServeHTTP(rec, req)

	// With the heartbeat parked at an hour the only writes are the initial
	// status and the progress events, so the baseline is taken once the first
	// one lands and everything above it has to come from the callback.
	waitFor(t, "el handler escriba su primer evento", func() bool { return rec.writes.Load() > 0 })
	baseline := rec.writes.Load()

	progress := filepath.Join(srv.dataDir, "update-progress.json")
	for i := 0; i < 3; i++ {
		step := fmt.Sprintf("descarga-%d", i)
		line := fmt.Sprintf(`{"step":%q,"pct":%d,"ts":%d}`, step, i*10, time.Now().Unix())
		if err := os.WriteFile(progress, []byte(line), 0o644); err != nil {
			t.Fatalf("write progress: %v", err)
		}
		waitFor(t, "el evento "+step+" llegue al stream", func() bool { return rec.contains(step) })
	}

	cancel()

	if rec.writes.Load() <= baseline {
		t.Fatalf("los eventos de progreso no llegaron al stream: writes = %d, base = %d", rec.writes.Load(), baseline)
	}
}
