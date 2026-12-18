package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// oldHubSitesSchema is the shape hub_sites had before push mode. A hub that is
// already running has this table with rows in it, and CREATE TABLE IF NOT
// EXISTS would never add the new columns.
const oldHubSitesSchema = `
CREATE TABLE hub_sites (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  url TEXT NOT NULL UNIQUE,
  token TEXT NOT NULL DEFAULT '',
  color TEXT NOT NULL DEFAULT '',
  sort_order INTEGER NOT NULL DEFAULT 0,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL
);`

func TestHubSitesGainsPushColumnsOnExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")

	// An existing hub: the old table, with one installation already registered.
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open raw: %v", err)
	}
	if _, err := raw.Exec(oldHubSitesSchema); err != nil {
		t.Fatalf("old schema: %v", err)
	}
	if _, err := raw.Exec(
		`INSERT INTO hub_sites (id, name, url, token, color, sort_order, enabled, created_at)
		 VALUES ('casa', 'Casa', 'https://panelsolar.example.org', 'v1:sellado', '#0af', 0, 1, 1764000000000)`,
	); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close raw: %v", err)
	}

	d, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	for _, col := range []string{"mode", "push_prefix", "push_hash"} {
		has, err := hasColumn(d.db, "hub_sites", col)
		if err != nil {
			t.Fatalf("hasColumn(%s): %v", col, err)
		}
		if !has {
			t.Fatalf("falta la columna %s tras abrir una base existente", col)
		}
	}

	// La instalación que ya estaba sigue ahí y queda en modo consulta, que es
	// como funcionaba hasta ahora.
	site, err := d.GetHubSite("casa")
	if err != nil || site == nil {
		t.Fatalf("GetHubSite = %+v, %v", site, err)
	}
	if site.Name != "Casa" || site.Token != "v1:sellado" || !site.Enabled {
		t.Fatalf("la fila existente ha cambiado: %+v", site)
	}
	if site.Mode != ModePull {
		t.Fatalf("mode = %q, quiero %q", site.Mode, ModePull)
	}
	if site.PushPrefix != "" || site.PushHash != "" {
		t.Fatalf("una instalación migrada no debe tener credencial de envío: %+v", site)
	}

	// Y abrir otra vez no vuelve a intentar el ALTER.
	d2, err := Open(path)
	if err != nil {
		t.Fatalf("segunda apertura: %v", err)
	}
	d2.Close()
}

func TestSetHubSitePushCredentialRotates(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { d.Close() })

	s, err := d.InsertHubSite(HubSite{Name: "Montesol", URL: "push://montesol", Mode: ModePush, Enabled: true})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := d.SetHubSitePushCredential(s.ID, "abcdef123456", "huella1"); err != nil {
		t.Fatalf("set: %v", err)
	}
	found, err := d.GetHubSiteByPushPrefix("abcdef123456")
	if err != nil || found == nil || found.ID != s.ID {
		t.Fatalf("GetHubSiteByPushPrefix = %+v, %v", found, err)
	}
	if err := d.SetHubSitePushCredential(s.ID, "ffffff000000", "huella2"); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if old, _ := d.GetHubSiteByPushPrefix("abcdef123456"); old != nil {
		t.Fatalf("el prefijo anterior sigue resolviendo: %+v", old)
	}
	if none, _ := d.GetHubSiteByPushPrefix(""); none != nil {
		t.Fatal("un prefijo vacío no debe resolver")
	}
}
