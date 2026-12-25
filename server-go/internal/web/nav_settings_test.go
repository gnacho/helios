package web

import "testing"

// TestHubSiteSettingsSitAtTheBottom: en 1.13 los ajustes de la instalación
// entraron en la lista del menú del hub y abajo, junto a plegar, quedó un
// hueco. Vuelven abajo como en una instalación normal; en móvil, sin barra
// lateral, siguen en la fila inferior (#395).
func TestHubSiteSettingsSitAtTheBottom(t *testing.T) {
	admin := pageProps{SiteBase: "/hub/casa", IsAdmin: true, HubOnly: true}
	for _, e := range navEntriesForProps(admin) {
		if e.Key == "nav.ajustes" {
			t.Fatalf("los ajustes siguen en la lista lateral: %+v", e)
		}
	}
	if got := sideSettingsPath(admin); got != "/hub/casa/settings" {
		t.Fatalf("botón de abajo = %q, esperado /hub/casa/settings", got)
	}
	items := bottomNavEntries(admin)
	if last := items[len(items)-1]; last.Path != "/hub/casa/settings" {
		t.Fatalf("la fila inferior no lleva los ajustes: %+v", items)
	}

	reader := pageProps{SiteBase: "/hub/casa", HubOnly: true}
	if got := sideSettingsPath(reader); got != "" {
		t.Fatalf("un usuario sin admin no puede guardar, y el botón apunta a %q", got)
	}
	for _, e := range bottomNavEntries(reader) {
		if e.Key == "nav.ajustes" {
			t.Fatalf("la fila inferior ofrece ajustes a quien no puede guardarlos")
		}
	}

	if got := sideSettingsPath(pageProps{}); got != "/settings" {
		t.Fatalf("una instalación normal debe abrir /settings, no %q", got)
	}
}
