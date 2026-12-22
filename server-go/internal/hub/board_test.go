package hub

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func okFetch(sum *Summary, err error) func(context.Context, *http.Client, string, string) (*Summary, error) {
	return func(context.Context, *http.Client, string, string) (*Summary, error) {
		return sum, err
	}
}

func TestBoardStatesAndCache(t *testing.T) {
	b := NewBoard()
	b.CacheTTL = time.Minute
	b.StaleFor = time.Minute
	var calls int32
	b.SetFetch(func(context.Context, *http.Client, string, string) (*Summary, error) {
		atomic.AddInt32(&calls, 1)
		return &Summary{Site: SiteInfo{Name: "Casa", Version: "1.4.0"}}, nil
	})
	targets := []Target{{ID: "a", Name: "Casa", URL: "http://a", Token: "t"}}

	first := b.Snapshot(context.Background(), targets)
	if len(first) != 1 || first[0].State != StateOK || first[0].Summary == nil {
		t.Fatalf("primer snapshot = %+v", first)
	}
	second := b.Snapshot(context.Background(), targets)
	if second[0].State != StateOK || second[0].Summary == nil {
		t.Fatalf("segundo snapshot = %+v", second)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("llamadas = %d, quiero 1 (caché)", got)
	}
}

func TestBoardStaleAfterFailure(t *testing.T) {
	b := NewBoard()
	b.CacheTTL = 0
	b.StaleFor = time.Hour
	var fail atomic.Bool
	b.SetFetch(func(context.Context, *http.Client, string, string) (*Summary, error) {
		if fail.Load() {
			return nil, errors.New("sin conexión")
		}
		return &Summary{Site: SiteInfo{Name: "Casa"}}, nil
	})
	targets := []Target{{ID: "a", Name: "Casa"}}
	if cards := b.Snapshot(context.Background(), targets); cards[0].State != StateOK {
		t.Fatalf("primera = %+v", cards[0])
	}
	fail.Store(true)
	cards := b.Snapshot(context.Background(), targets)
	if cards[0].State != StateStale {
		t.Fatalf("estado = %q, quiero stale", cards[0].State)
	}
	if cards[0].Summary == nil || cards[0].Err == "" {
		t.Fatalf("una tarjeta stale debe llevar el último dato y el error: %+v", cards[0])
	}
}

func TestBoardOfflineWhenNoData(t *testing.T) {
	b := NewBoard()
	b.SetFetch(okFetch(nil, errors.New("caída")))
	cards := b.Snapshot(context.Background(), []Target{{ID: "a", Name: "Casa"}})
	if cards[0].State != StateOffline || cards[0].Summary != nil {
		t.Fatalf("tarjeta = %+v, quiero offline sin datos", cards[0])
	}
}

func TestBoardStaleExpires(t *testing.T) {
	b := NewBoard()
	b.CacheTTL = 0
	b.StaleFor = 10 * time.Millisecond
	var fail atomic.Bool
	b.SetFetch(func(context.Context, *http.Client, string, string) (*Summary, error) {
		if fail.Load() {
			return nil, errors.New("caída")
		}
		return &Summary{Site: SiteInfo{Name: "Casa"}}, nil
	})
	targets := []Target{{ID: "a"}}
	b.Snapshot(context.Background(), targets)
	fail.Store(true)
	time.Sleep(20 * time.Millisecond)
	if cards := b.Snapshot(context.Background(), targets); cards[0].State != StateOffline {
		t.Fatalf("estado = %q, quiero offline (el dato caducó)", cards[0].State)
	}
}

func TestBoardHonoursTimeout(t *testing.T) {
	b := NewBoard()
	b.Timeout = 20 * time.Millisecond
	b.SetFetch(func(ctx context.Context, _ *http.Client, _, _ string) (*Summary, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	start := time.Now()
	cards := b.Snapshot(context.Background(), []Target{{ID: "a"}})
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("el tablero esperó %s, debería cortar a los 20 ms", elapsed)
	}
	if cards[0].State != StateOffline {
		t.Fatalf("estado = %q", cards[0].State)
	}
}

func TestBoardDoesNotMixSites(t *testing.T) {
	b := NewBoard()
	b.SetFetch(func(_ context.Context, _ *http.Client, url, _ string) (*Summary, error) {
		if strings.HasSuffix(url, "a") {
			return &Summary{Site: SiteInfo{Name: "A"}}, nil
		}
		return nil, errors.New("caída")
	})
	cards := b.Snapshot(context.Background(), []Target{{ID: "a", URL: "http://a"}, {ID: "b", URL: "http://b"}})
	if cards[0].State != StateOK || cards[0].Summary.Site.Name != "A" {
		t.Fatalf("tarjeta a = %+v", cards[0])
	}
	if cards[1].State != StateOffline || cards[1].Summary != nil {
		t.Fatalf("tarjeta b = %+v", cards[1])
	}
}

func TestFetchContractAndAuth(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/api/site/summary" {
			t.Errorf("ruta = %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"contract":1,"site":{"name":"Casa","version":"1.4.0"},"today":null,"live":null,"windows":{}}`))
	}))
	defer srv.Close()

	sum, err := Fetch(context.Background(), srv.Client(), srv.URL+"/", "hx_abc_def")
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if sum.Contract != Contract || sum.Site.Name != "Casa" {
		t.Fatalf("resumen = %+v", sum)
	}
	if gotAuth != "Bearer hx_abc_def" {
		t.Fatalf("Authorization = %q", gotAuth)
	}
}

func TestFetchRejectsOtherContract(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"contract":99}`))
	}))
	defer srv.Close()
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL, "t"); !errors.Is(err, ErrContract) {
		t.Fatalf("err = %v, quiero ErrContract", err)
	}
}

func TestFetchRejectsHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusUnauthorized)
	}))
	defer srv.Close()
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL, "t"); err == nil {
		t.Fatal("un 401 debería fallar")
	}
}

func TestFetchRejectsGarbage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html>`))
	}))
	defer srv.Close()
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL, "t"); err == nil {
		t.Fatal("un cuerpo que no es JSON debería fallar")
	}
}

func TestWindowForNeverNil(t *testing.T) {
	var s *Summary
	if w := s.WindowFor("7"); w.Daily == nil || len(w.Daily) != 0 {
		t.Fatalf("ventana vacía = %+v", w)
	}
	s = &Summary{Windows: map[string]Window{"7": {ProductionKwh: 3}}}
	if w := s.WindowFor("7"); w.ProductionKwh != 3 || w.Daily == nil {
		t.Fatalf("ventana = %+v", w)
	}
	if w := s.WindowFor("30"); w.ProductionKwh != 0 || w.Daily == nil {
		t.Fatalf("ventana ausente = %+v", w)
	}
}

// LastGood is what a detail page reads when it cannot reach an installation:
// the last good answer, with no call of its own, and nothing at all when there
// has never been one.
func TestBoardLastGood(t *testing.T) {
	b := NewBoard()
	b.CacheTTL = 0
	b.StaleFor = time.Hour
	var fail atomic.Bool
	var calls int32
	b.SetFetch(func(context.Context, *http.Client, string, string) (*Summary, error) {
		atomic.AddInt32(&calls, 1)
		if fail.Load() {
			return nil, errors.New("sin conexión")
		}
		return &Summary{Site: SiteInfo{Name: "Casa"}, Today: &Day{ProductionKwh: 7.5}}, nil
	})
	targets := []Target{{ID: "a", Name: "Casa"}}

	if _, _, ok := b.LastGood("a"); ok {
		t.Fatal("sin ninguna lectura no puede haber última lectura")
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Fatalf("LastGood no debe llamar a nadie, llamadas = %d", got)
	}

	b.Snapshot(context.Background(), targets)
	fail.Store(true)
	b.Snapshot(context.Background(), targets)

	sum, at, ok := b.LastGood("a")
	if !ok || sum == nil || sum.Today == nil {
		t.Fatalf("tras un fallo debe quedar la última lectura buena: %v %+v", ok, sum)
	}
	if sum.Today.ProductionKwh != 7.5 {
		t.Fatalf("producción = %v, quiero la de la lectura buena", sum.Today.ProductionKwh)
	}
	if at.IsZero() || time.Since(at) > time.Minute {
		t.Fatalf("la hora de la lectura es %v", at)
	}
	// A site nobody asked about stays unknown.
	if _, _, ok := b.LastGood("otro"); ok {
		t.Fatal("una instalación sin lecturas no puede dar uno")
	}
}

// A push installation never gets fetched, so its last known reading is the
// last message it sent.
func TestBoardLastGoodFromPush(t *testing.T) {
	b := NewBoard()
	at := time.Now().Add(-5 * time.Minute)
	b.Accept("p", &Summary{Site: SiteInfo{Name: "Montesol"}, Today: &Day{ProductionKwh: 3.2}}, at)

	sum, got, ok := b.LastGood("p")
	if !ok || sum == nil || sum.Today.ProductionKwh != 3.2 {
		t.Fatalf("última lectura enviada = %v %+v", ok, sum)
	}
	if !got.Equal(at) {
		t.Fatalf("hora = %v, quiero la del mensaje %v", got, at)
	}
}
