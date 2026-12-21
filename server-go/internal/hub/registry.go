package hub

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"helios-server/internal/db"
	"helios-server/internal/secrets"
)

// ErrInvalidURL rejects anything that is not an absolute http(s) URL.
var ErrInvalidURL = errors.New("la URL debe ser http o https y llevar host")

// ErrPushURL rejects an http(s) URL that a push site does not need.
var ErrPushURL = errors.New("una instalación en modo push no necesita URL pública")

// ErrPullToken means a pull site would be left with no credential to call the
// installation with.
var ErrPullToken = errors.New("falta el token de API de la instalación")

// SiteView is what the UI and the API expose: never the token, only whether
// there is one.
type SiteView struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	URL          string `json:"url"`
	Color        string `json:"color"`
	SortOrder    int    `json:"sort_order"`
	Enabled      bool   `json:"enabled"`
	HasToken     bool   `json:"has_token"`
	CreatedAt    int64  `json:"created_at"`
	Mode         string `json:"mode"`
	HasPushToken bool   `json:"has_push_token"`
}

// IsPush reports whether this installation reports by pushing.
func (v SiteView) IsPush() bool { return v.Mode == db.ModePush }

// LinkURL is the address the board may link to. A push site stores a synthetic
// URL, which is not something a browser can open.
func (v SiteView) LinkURL() string {
	if isLinkable(v.URL) {
		return v.URL
	}
	return ""
}

func isLinkable(raw string) bool {
	return strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")
}

// pushPlaceholderURL keeps the unique URL column satisfied for installations
// that have no address to call. It is never rendered as a link.
func pushPlaceholderURL(id string) string { return "push://" + id }

// Registry owns the list of installations a hub aggregates. Tokens are sealed
// at rest with the instance key.
type Registry struct {
	DB     *db.DB
	Cipher *secrets.Cipher
}

// List returns every installation without its token.
func (r *Registry) List() ([]SiteView, error) {
	sites, err := r.DB.ListHubSites()
	if err != nil {
		return nil, err
	}
	out := make([]SiteView, 0, len(sites))
	for _, s := range sites {
		out = append(out, view(s))
	}
	return out, nil
}

// Get returns one installation without its token.
func (r *Registry) Get(id string) (*SiteView, error) {
	s, err := r.DB.GetHubSite(id)
	if err != nil || s == nil {
		return nil, err
	}
	v := view(*s)
	return &v, nil
}

// Count reports how many installations are registered.
func (r *Registry) Count() (int, error) { return r.DB.CountHubSites() }

type SaveInput struct {
	Name      string
	URL       string
	Token     string // empty on update keeps the stored one
	Color     string
	SortOrder int
	Enabled   bool
	Mode      string // "pull" (default) or "push"
}

// Create registers an installation. In pull mode the API token is sealed
// before hitting disk. In push mode there is no token to store and no URL to
// call: the installation authenticates itself with a credential issued later.
func (r *Registry) Create(in SaveInput) (*SiteView, error) {
	mode := normalizeMode(in.Mode)
	u, name, err := normalize(in, mode)
	if err != nil {
		return nil, err
	}
	sealed := ""
	if mode == db.ModePull {
		if in.Token == "" {
			return nil, ErrPullToken
		}
		if sealed, err = r.seal(in.Token); err != nil {
			return nil, err
		}
	}
	id := db.NewHubSiteID()
	if mode == db.ModePush && u == "" {
		u = pushPlaceholderURL(id)
	}
	s, err := r.DB.InsertHubSite(db.HubSite{
		ID: id, Name: name, URL: u, Token: sealed, Color: in.Color,
		SortOrder: in.SortOrder, Enabled: in.Enabled, Mode: mode,
	})
	if err != nil {
		return nil, err
	}
	v := view(*s)
	return &v, nil
}

// IssuePushToken mints a push credential for one installation and returns the
// plain token once. Issuing again replaces the stored hash, which is what
// revokes the previous one.
func (r *Registry) IssuePushToken(id string) (string, error) {
	s, err := r.DB.GetHubSite(id)
	if err != nil {
		return "", err
	}
	if s == nil {
		return "", errors.New("instalación no encontrada")
	}
	if s.Mode != db.ModePush {
		return "", errors.New("la instalación no está en modo push")
	}
	plain, prefix, hash, err := NewPushToken()
	if err != nil {
		return "", err
	}
	if err := r.DB.SetHubSitePushCredential(id, prefix, hash); err != nil {
		return "", err
	}
	return plain, nil
}

// AuthenticatePush resolves a push credential to the installation it belongs
// to. A malformed, unknown, revoked or disabled credential is one single
// error, so the answer never says which.
func (r *Registry) AuthenticatePush(raw string) (*db.HubSite, error) {
	prefix, secret, ok := ParsePushToken(raw)
	if !ok {
		return nil, ErrPushToken
	}
	s, err := r.DB.GetHubSiteByPushPrefix(prefix)
	if err != nil {
		return nil, err
	}
	if s == nil {
		// Spend the same work as a real comparison on an unknown prefix.
		MatchPushSecret(secret, "")
		return nil, ErrPushToken
	}
	if !MatchPushSecret(secret, s.PushHash) {
		return nil, ErrPushToken
	}
	if s.Mode != db.ModePush || !s.Enabled {
		return nil, ErrPushToken
	}
	return s, nil
}

// Update writes the mutable fields. An empty token keeps the stored one, which
// is what an edit form that does not show secrets sends.
func (r *Registry) Update(id string, in SaveInput) (*SiteView, error) {
	current, err := r.DB.GetHubSite(id)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, errors.New("instalación no encontrada")
	}
	mode := normalizeMode(in.Mode)
	u, name, err := normalize(in, mode)
	if err != nil {
		return nil, err
	}
	if mode == db.ModePush && u == "" {
		u = pushPlaceholderURL(current.ID)
	}
	token := current.Token
	if in.Token != "" {
		if token, err = r.seal(in.Token); err != nil {
			return nil, err
		}
	}
	// Un sitio creado en modo push nunca tuvo token de API: al pasarlo a pull
	// hay que pedirlo, o el tablero lo llamaría sin credencial y la tarjeta
	// solo diría "respuesta HTTP 401".
	if mode == db.ModePull && token == "" {
		return nil, ErrPullToken
	}
	current.Name, current.URL, current.Token = name, u, token
	current.Color, current.SortOrder, current.Enabled = in.Color, in.SortOrder, in.Enabled
	current.Mode = mode
	if err := r.DB.UpdateHubSite(*current); err != nil {
		return nil, err
	}
	// Salir del modo push revoca su credencial: emitirla de nuevo es la forma
	// documentada de revocar, y un cambio de modo no puede dejar un secreto
	// dormido que vuelva a valer si el sitio regresa a push.
	if mode != db.ModePush && (current.PushPrefix != "" || current.PushHash != "") {
		if err := r.DB.SetHubSitePushCredential(id, "", ""); err != nil {
			return nil, err
		}
		current.PushPrefix, current.PushHash = "", ""
	}
	v := view(*current)
	return &v, nil
}

// Delete removes an installation from the registry. The installation itself
// keeps running: they are independent deployments.
func (r *Registry) Delete(id string) error { return r.DB.DeleteHubSite(id) }

// Credentials returns the URL and the plain token of one installation, for the
// fetcher only.
func (r *Registry) Credentials(id string) (string, string, error) {
	s, err := r.DB.GetHubSite(id)
	if err != nil {
		return "", "", err
	}
	if s == nil {
		return "", "", errors.New("instalación no encontrada")
	}
	if s.Token == "" {
		return s.URL, "", nil
	}
	token, err := r.Cipher.Open(s.Token)
	if err != nil {
		return "", "", fmt.Errorf("descifrar el token de %s: %w", s.Name, err)
	}
	return s.URL, token, nil
}

// Targets returns the enabled installations with URL and plain token, ready for
// the board.
func (r *Registry) Targets() ([]Target, error) {
	sites, err := r.DB.ListHubSites()
	if err != nil {
		return nil, err
	}
	out := make([]Target, 0, len(sites))
	for _, s := range sites {
		if !s.Enabled {
			continue
		}
		if s.Mode == db.ModePush {
			out = append(out, Target{
				ID: s.ID, Name: displayName(s), URL: s.URL, Color: s.Color, Mode: db.ModePush,
			})
			continue
		}
		token := ""
		if s.Token != "" {
			if token, err = r.Cipher.Open(s.Token); err != nil {
				return nil, fmt.Errorf("descifrar el token de %s: %w", s.Name, err)
			}
		}
		out = append(out, Target{
			ID: s.ID, Name: displayName(s), URL: s.URL, Token: token, Color: s.Color, Mode: db.ModePull,
		})
	}
	return out, nil
}

// Target is one installation ready to be queried.
type Target struct {
	ID    string
	Name  string
	URL   string
	Token string
	Color string
	Mode  string
}

// IsPush reports whether this installation reports by pushing, so the board
// reads its last message instead of calling it.
func (t Target) IsPush() bool { return t.Mode == db.ModePush }

// LinkURL is the address a card may link to, empty when there is none.
func (t Target) LinkURL() string {
	if isLinkable(t.URL) {
		return t.URL
	}
	return ""
}

func (r *Registry) seal(token string) (string, error) {
	if r.Cipher == nil {
		return "", errors.New("falta la clave de cifrado (HELIOS_SECRETS_KEY o secrets.key)")
	}
	return r.Cipher.Seal(token)
}

func view(s db.HubSite) SiteView {
	return SiteView{
		ID: s.ID, Name: displayName(s), URL: s.URL, Color: s.Color,
		SortOrder: s.SortOrder, Enabled: s.Enabled,
		HasToken: s.Token != "", CreatedAt: s.CreatedAt,
		Mode: s.Mode, HasPushToken: s.PushHash != "",
	}
}

// displayName falls back to the address only when it is one a person reads: a
// push placeholder would be noise on the board.
func displayName(s db.HubSite) string {
	name := strings.TrimSpace(s.Name)
	if name != "" {
		return name
	}
	if isLinkable(s.URL) {
		return s.URL
	}
	return ""
}

func normalizeMode(raw string) string {
	if strings.ToLower(strings.TrimSpace(raw)) == db.ModePush {
		return db.ModePush
	}
	return db.ModePull
}

// normalize validates the address. A pull site needs a reachable http(s) URL. A
// push site may have none, and keeps the optional one only as a link for the
// card.
func normalize(in SaveInput, mode string) (urlOut, name string, err error) {
	name = strings.TrimSpace(in.Name)
	raw := strings.TrimRight(strings.TrimSpace(in.URL), "/")
	if mode == db.ModePush {
		if raw == "" {
			return "", name, nil
		}
		if !isLinkable(raw) {
			return "", "", ErrPushURL
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", ErrInvalidURL
	}
	if name == "" {
		name = u.Host
	}
	return strings.TrimRight(u.String(), "/"), name, nil
}
