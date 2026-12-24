package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
	Repo    = getenv("GITHUB_REPO", "gnacho/helios")
	WebBase = getenv("GITHUB_WEB_BASE", "https://github.com")
	APIBase = getenv("GITHUB_API_BASE", "https://api.github.com")
	Marker  = getenv("RELEASE_MARKER", DefaultMarker)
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

// LatestRelease resolves releases/latest with a 5-minute cache in kv. The tag
// comes from the web redirect, which costs no API quota; the release notes are
// only fetched when the tag changed, so the "up to date" check spends zero API
// calls.
func LatestRelease(database *db.DB) (*releaseEntry, error) {
	var cached *releaseEntry
	if raw, err := database.KVGet(cacheKey); err == nil && raw != "" {
		var c releaseEntry
		if err := json.Unmarshal([]byte(raw), &c); err == nil {
			cached = &c
			if time.Since(time.UnixMilli(c.At)) < cacheTTL {
				return &c, nil
			}
		}
	}

	tag, err := latestTag()
	if err != nil {
		return nil, err
	}
	id := strings.TrimPrefix(tag, "v")

	// Same tag as cached: the release did not move, so reuse the cached body and
	// refresh its timestamp without spending an API call.
	if cached != nil && cached.ID == id {
		cached.At = time.Now().UnixMilli()
		if raw, err := json.Marshal(cached); err == nil {
			database.KVSet(cacheKey, string(raw))
		}
		return cached, nil
	}

	entry := &releaseEntry{
		At: time.Now().UnixMilli(),
		ID: id,
	}
	// Notes are fetched only for a new tag. A failure that is not a quota
	// exhaustion still returns the tag: knowing a release exists beats its notes.
	if body, err := releaseBody(tag); err != nil {
		var rl *rateLimitError
		if errors.As(err, &rl) {
			return nil, rl
		}
	} else {
		entry.Body = body
	}
	if raw, err := json.Marshal(entry); err == nil {
		database.KVSet(cacheKey, string(raw))
	}
	return entry, nil
}

// latestTag resolves the latest release tag by following the web redirect.
// https://github.com/{repo}/releases/latest answers 302 with a Location ending
// in /releases/tag/vX.Y.Z and does not count against the API quota, unlike the
// equivalent API endpoint.
func latestTag() (string, error) {
	// ErrUseLastResponse stops the client on the 302 so Location can be read
	// without downloading the destination page.
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequest("GET", WebBase+"/"+Repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "helios-updater")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return "", fmt.Errorf("resolver la última versión: GitHub respondió %d", resp.StatusCode)
	}
	tag := tagFromLocation(resp.Header.Get("Location"))
	if tag == "" {
		return "", fmt.Errorf("resolver la última versión: la redirección no lleva tag")
	}
	return tag, nil
}

// tagFromLocation extracts the tag from the tail of a URL shaped like
// .../releases/tag/vX.Y.Z.
func tagFromLocation(loc string) string {
	u, err := url.Parse(loc)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i := 0; i+2 < len(parts); i++ {
		if parts[i] == "releases" && parts[i+1] == "tag" {
			return parts[i+2]
		}
	}
	return ""
}

// releaseBody fetches the notes of one release from the API. It is only called
// when the resolved tag differs from the cached one, so an up-to-date check
// never hits the API.
func releaseBody(tag string) (string, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest("GET", APIBase+"/repos/"+Repo+"/releases/tags/"+url.PathEscape(tag), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "helios-updater")
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if rl := rateLimitFrom(resp); rl != nil {
		return "", rl
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("notas de la release: GitHub respondió %d", resp.StatusCode)
	}
	var data struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data); err != nil {
		return "", err
	}
	// Degraded here and not at the template: the dialog has no Markdown
	// renderer, so raw asterisks and backticks would reach the user (#366).
	return plainNotes(data.Body), nil
}

// rateLimitError describes an exhausted API quota: GitHub answers 403 or 429
// with x-ratelimit-remaining: 0 and the reset instant in x-ratelimit-reset.
type rateLimitError struct {
	reset time.Time
}

func (e *rateLimitError) Error() string {
	msg := "límite de peticiones de GitHub alcanzado"
	if !e.reset.IsZero() {
		msg += ", se reinicia a las " + e.reset.Local().Format("15:04")
	}
	return msg
}

// rateLimitFrom returns a quota error when the response is 403 or 429 with
// x-ratelimit-remaining: 0, and nil otherwise.
func rateLimitFrom(resp *http.Response) *rateLimitError {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return nil
	}
	if strings.TrimSpace(resp.Header.Get("x-ratelimit-remaining")) != "0" {
		return nil
	}
	reset := time.Time{}
	if v, err := strconv.ParseInt(resp.Header.Get("x-ratelimit-reset"), 10, 64); err == nil {
		reset = time.Unix(v, 0)
	}
	return &rateLimitError{reset: reset}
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
		var rl *rateLimitError
		if errors.As(err, &rl) {
			return rl.Error()
		}
		return "no se pudo consultar GitHub"
	case latest == "":
		return "GitHub no devolvió ninguna versión publicada"
	case current == "":
		return "no se pudo leer la versión instalada"
	}
	return ""
}

// RequestUpdate escribe el flag que helios-update.sh observa.
// autoOffName is the file in the data directory that turns the weekly update
// off. A file and not a database row because the one reading it is
// helios-update.sh, run by the systemd timer as root, which has no business
// opening the app's database. No file means on, which is what every instance
// had before the switch existed.
const autoOffName = ".auto-update-off"

// AutoEnabled reports whether the weekly timer may apply a release.
func AutoEnabled(dataDir string) bool {
	if dataDir == "" {
		return true
	}
	_, err := os.Lstat(filepath.Join(dataDir, autoOffName))
	return errors.Is(err, os.ErrNotExist)
}

// SetAuto turns the weekly update on (removes the file) or off (creates it).
func SetAuto(dataDir string, on bool) error {
	if dataDir == "" {
		return errors.New("sin directorio de datos")
	}
	path := filepath.Join(dataDir, autoOffName)
	if on {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	return f.Close()
}

func RequestUpdate(dataDir string) bool {
	flag := filepath.Join(dataDir, ".update-requested")
	if err := os.WriteFile(flag, []byte(time.Now().UTC().Format(time.RFC3339)), 0o644); err != nil {
		return false
	}
	return true
}

// ProgressPollInterval es cada cuánto WatchProgress mira el fichero de
// progreso. Es variable por el mismo motivo que updateHeartbeatInterval en la
// capa HTTP: un test que tiene que ver llegar seis eventos pagaba tres
// segundos de reloj por el intervalo de producción, y un reloj dentro de un
// test acaba midiendo la máquina (#362).
var ProgressPollInterval = 500 * time.Millisecond

// WatchProgress hace polling del fichero de progreso y emite eventos.
// Devuelve función para detener.
func WatchProgress(dataDir string) func() {
	stop := make(chan struct{})
	go func() {
		file := filepath.Join(dataDir, progressFile)
		var lastMtime int64
		ticker := time.NewTicker(ProgressPollInterval)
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
