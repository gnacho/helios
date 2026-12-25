package web

import (
	"bytes"
	"html"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func pngUpload(t *testing.T, r *chi.Mux, cookie *http.Cookie, path, charger string) *httptest.ResponseRecorder {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	for y := 0; y < 30; y++ {
		for x := 0; x < 40; x++ {
			img.Set(x, y, color.NRGBA{R: 200, G: uint8(x * 5), B: uint8(y * 7), A: 255})
		}
	}
	var pic bytes.Buffer
	if err := png.Encode(&pic, img); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("charger", charger)
	fw, _ := mw.CreateFormFile("image", "coche.png")
	_, _ = fw.Write(pic.Bytes())
	_ = mw.Close()
	req := httptest.NewRequest("POST", path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// TestHubChargerImageUpload (#386): the photo chosen in the hub is processed
// there and stored at the installation with the site token.
func TestHubChargerImageUpload(t *testing.T) {
	cs := &controlSite{}
	r := hubControlSetup(t, cs)
	admin := doLoginAs(t, r, "nacho", "password1")

	rec := pngUpload(t, r, admin, "/hub/montesol/charger/charger-image", "main")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/hub/montesol/charger?tab=main" {
		t.Fatalf("subida: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	cs.mu.Lock()
	if len(cs.images) != 1 || !strings.HasPrefix(cs.images[0], "main|data:image/") || cs.auth[0] != "Bearer hx_a_b" {
		cs.mu.Unlock()
		t.Fatalf("a la instalación llegó %v con %v", cs.images, cs.auth)
	}
	cs.mu.Unlock()

	// A token without write scope: the page says so instead of a bare error.
	cs.mu.Lock()
	cs.status = http.StatusForbidden
	cs.mu.Unlock()
	rec = pngUpload(t, r, admin, "/hub/montesol/charger/charger-image", "main")
	loc := rec.Header().Get("Location")
	if !strings.HasSuffix(loc, "&imgerr=token") {
		t.Fatalf("403: location %q", loc)
	}
	page := html.UnescapeString(ajustesGetPath(t, r, admin, loc).Body.String())
	if !strings.Contains(page, "permiso de escritura") {
		t.Fatal("la página no explica que el token no puede escribir")
	}

	// Someone who is not a hub admin never reaches the installation.
	cs.mu.Lock()
	cs.status, cs.images = 0, nil
	cs.mu.Unlock()
	user := doLoginAs(t, r, "pepe", "password2")
	if rec := pngUpload(t, r, user, "/hub/montesol/charger/charger-image", "main"); rec.Code != http.StatusForbidden {
		t.Fatalf("usuario normal: %d", rec.Code)
	}
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if len(cs.images) != 0 {
		t.Fatal("la subida de un usuario normal ha llegado a la instalación")
	}
}

// TestHubChargerCurveAndPanelPatch (#386): the day curve refreshes and the
// panel swaps through hub endpoints, like /ui/chg-curve and /ui/chg locally.
func TestHubChargerCurveAndPanelPatch(t *testing.T) {
	r := hubControlSetup(t, &controlSite{})
	admin := doLoginAs(t, r, "nacho", "password1")

	if body := ajustesGetPath(t, r, admin, "/hub/montesol/ui/chg-curve?key=main").Body.String(); !strings.Contains(body, "selector #chg-curve-main") {
		t.Fatalf("la curva no se parchea: %.200s", body)
	}
	if rec := ajustesGetPath(t, r, admin, "/hub/montesol/ui/chg-curve?key=../x"); rec.Code != http.StatusNoContent {
		t.Fatalf("clave inválida: %d", rec.Code)
	}
	body := ajustesGetPath(t, r, admin, "/hub/montesol/ui/chg?period=month&tab=main").Body.String()
	if !strings.Contains(body, "selector #chg-body") {
		t.Fatalf("el panel no se parchea: %.300s", body)
	}
}
