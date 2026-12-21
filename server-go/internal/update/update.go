package update

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"helios-server/internal/db"
	"helios-server/internal/version"
)

// DefaultMarker es el marker de una instalación normal. Un hub convive a
// menudo con una instalación en la misma máquina y debe apuntar
// RELEASE_MARKER a su propio fichero.
const DefaultMarker = "/opt/helios/.release-id"

var (
	Repo   = getenv("GITHUB_REPO", "gnacho/helios")
	Marker = getenv("RELEASE_MARKER", DefaultMarker)
)

// BuiltVersion is the version compiled into this binary. It is a variable so
// the tests can pretend to be a hand-copied build.
var BuiltVersion = version.Version

// MarkerMismatch reports that the release marker on disk names a release the
// running binary is not. Seen on a new installation that answered
// {"build":"1.7.1","version":"0.0.0-dev-274"}: a development binary had been
// copied over a deploy, the marker still named the release, and the updater
// therefore said "up to date" about code that was not the release at all.
//
// Either value missing is not a mismatch: a build without the marker is the
// normal state before the first deploy, and statusError already covers it.
func MarkerMismatch(marker, built string) bool {
	m := strings.TrimPrefix(strings.TrimSpace(marker), "v")
	b := strings.TrimPrefix(strings.TrimSpace(built), "v")
	if m == "" || b == "" {
		return false
	}
	return m != b
}

// MisplacedHubMarker indica que un hub está leyendo el marker por defecto de
// una instalación: /api/version informaría la versión de otro despliegue y el
// actualizador compararía esa, no la que corre.
func MisplacedHubMarker(isHub bool, marker string) bool {
	return isHub && marker == DefaultMarker
}

const (
	cacheKey      = "gh_latest_release"
	cacheTTL      = 5 * time.Minute
	progressFile  = "update-progress.json"
	progressStale = 15 * time.Minute
)

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

type ProgressPayload struct {
	Type string `json:"type"`
	Step string `json:"step,omitempty"`
	Pct  int    `json:"pct,omitempty"`
}

type releaseEntry struct {
	At   int64  `json:"at"`
	ID   string `json:"id"`
	Body string `json:"body"`
}

type ProgressState struct {
	Ts   int64  `json:"ts,omitempty"`
	Step string `json:"step,omitempty"`
	Pct  int    `json:"pct,omitempty"`
}

type StatusResult struct {
	Current    string `json:"current"`
	Latest     string `json:"latest"`
	LatestBody string `json:"latestBody"`
	Available  bool   `json:"available"`
	CanApply   bool   `json:"canApply"`
	// Built is the version compiled into the running binary. It is normally
	// the same as Current, which comes from the release marker on disk.
	Built string `json:"built"`
	// Mismatch means the running binary is not the release the marker claims,
	// so "up to date" would be a lie: a build was copied in by hand.
	Mismatch bool   `json:"mismatch"`
	Updating any    `json:"updating"`
	Repo     string `json:"repo"`
	// Error explains why the comparison could not be made. Non-empty means the
	// UI must not claim "up to date": there is nothing to compare against.
	Error string `json:"error,omitempty"`
}

var listeners = struct {
	sync.Mutex
	set map[*func(ProgressPayload)]struct{}
}{set: map[*func(ProgressPayload)]struct{}{}}

func Subscribe(fn func(ProgressPayload)) func() {
	fp := &fn
	listeners.Lock()
	listeners.set[fp] = struct{}{}
	listeners.Unlock()
	return func() {
		listeners.Lock()
		delete(listeners.set, fp)
		listeners.Unlock()
	}
}

// Publish entrega un evento a los suscriptores, igual que la lectura del
// progreso desde el fichero.
func Publish(payload ProgressPayload) {
	broadcast(payload)
}

func broadcast(payload ProgressPayload) {
	listeners.Lock()
	fns := make([]func(ProgressPayload), 0, len(listeners.set))
	for fp := range listeners.set {
		fns = append(fns, *fp)
	}
	listeners.Unlock()

	for _, fn := range fns {
		func() {
			defer func() { _ = recover() }()
			fn(payload)
		}()
	}
}

// CurrentID lee el release-id del marker (vacío si no existe).
func CurrentID() string {
	b, err := os.ReadFile(Marker)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// LatestRelease consulta releases/latest con caché de 5 min en kv.
func LatestRelease(database *db.DB) (*releaseEntry, error) {
	if cached, err := database.KVGet(cacheKey); err == nil && cached != "" {
		var c releaseEntry
		if err := json.Unmarshal([]byte(cached), &c); err == nil {
			if time.Since(time.UnixMilli(c.At)) < cacheTTL {
				return &c, nil
			}
		}
	}

	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest("GET", "https://api.github.com/repos/"+Repo+"/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "helios-updater")
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil
	}

	var data struct {
		TagName string `json:"tag_name"`
		Body    string `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data); err != nil {
		return nil, err
	}

	entry := &releaseEntry{
		At:   time.Now().UnixMilli(),
		ID:   strings.TrimPrefix(data.TagName, "v"),
		Body: strings.TrimSpace(data.Body),
	}
	if raw, err := json.Marshal(entry); err == nil {
		database.KVSet(cacheKey, string(raw))
	}
	return entry, nil
}

func compareSemver(a, b string) int {
	pa := parseVersion(a)
	pb := parseVersion(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] - pb[i]
		}
	}
	return 0
}

func parseVersion(v string) [3]int {
	v = strings.TrimPrefix(v, "v")
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			n = 0
		}
		out[i] = n
	}
	return out
}

// ReadProgress lee el estado del update; null si el fichero es viejo o falta.
func ReadProgress(dataDir string) *ProgressState {
	b, err := os.ReadFile(filepath.Join(dataDir, progressFile))
	if err != nil {
		return nil
	}
	var p ProgressState
	if err := json.Unmarshal(b, &p); err != nil {
		return nil
	}
	if p.Ts > 0 && time.Since(progressTime(p.Ts)) > progressStale {
		return nil
	}
	return &p
}

// progressTime tolera el desfase de unidades entre el script de despliegue y
// el servidor. Los timestamps por debajo de 1e11 son segundos; por encima,
// milisegundos. 1e11 segundos equivale al año 5138 y 1e11 milisegundos al año
// 1973, así que el umbral separa ambas escalas sin ambigüedad práctica.
func progressTime(ts int64) time.Time {
	if ts < 100_000_000_000 {
		return time.Unix(ts, 0)
	}
	return time.UnixMilli(ts)
}

func GetStatus(database *db.DB, dataDir string) (*StatusResult, error) {
	current := CurrentID()

	rel, err := LatestRelease(database)
	var latest, latestBody string
	if err == nil && rel != nil {
		latest = rel.ID
		latestBody = rel.Body
	}
	statusErr := statusError(current, latest, err)

	built := BuiltVersion
	mismatch := MarkerMismatch(current, built)
	// A binary that is not the release the marker names must not be reported as
	// up to date, even when the marker matches releases/latest: reinstalling the
	// release is exactly what fixes it (#279).
	available := statusErr == "" && (compareSemver(latest, current) > 0 || mismatch)

	var updating any = false
	var progress *ProgressState
	if p := ReadProgress(dataDir); p != nil {
		progress = p
		updating = map[string]any{"step": p.Step, "progress": p.Pct}
	}

	return &StatusResult{
		Current:    current,
		Latest:     latest,
		LatestBody: latestBody,
		Available:  available,
		CanApply:   available && progress == nil,
		Built:      built,
		Mismatch:   mismatch,
		Updating:   updating,
		Repo:       Repo,
		Error:      statusErr,
	}, nil
}

// statusError returns the reason the update check cannot be trusted, or "" when
// current and latest were both resolved and can be compared. Without this the
// handler had no way to tell "no update" apart from "the lookup failed", and the
// UI claimed up to date in both cases (#228).
func statusError(current, latest string, err error) string {
	switch {
	case err != nil:
		return "no se pudo consultar GitHub"
	case latest == "":
		return "GitHub no devolvió ninguna versión publicada"
	case current == "":
		return "no se pudo leer la versión instalada"
	}
	return ""
}

// RequestUpdate escribe el flag que helios-update.sh observa.
func RequestUpdate(dataDir string) bool {
	flag := filepath.Join(dataDir, ".update-requested")
	if err := os.WriteFile(flag, []byte(time.Now().UTC().Format(time.RFC3339)), 0o644); err != nil {
		return false
	}
	return true
}

// WatchProgress hace polling del fichero de progreso (500 ms) y emite eventos.
// Devuelve función para detener.
func WatchProgress(dataDir string) func() {
	stop := make(chan struct{})
	go func() {
		file := filepath.Join(dataDir, progressFile)
		var lastMtime int64
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				info, err := os.Stat(file)
				if err != nil {
					continue
				}
				mtime := info.ModTime().UnixMilli()
				if mtime <= lastMtime {
					continue
				}
				lastMtime = mtime
				if p := ReadProgress(dataDir); p != nil {
					broadcast(ProgressPayload{Type: "progress", Step: p.Step, Pct: p.Pct})
				}
			}
		}
	}()
	return func() { close(stop) }
}
