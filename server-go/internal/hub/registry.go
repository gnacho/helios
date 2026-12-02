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

// SiteView is what the UI and the API expose: never the token, only whether
// there is one.
type SiteView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Color     string `json:"color"`
	SortOrder int    `json:"sort_order"`
	Enabled   bool   `json:"enabled"`
	HasToken  bool   `json:"has_token"`
	CreatedAt int64  `json:"created_at"`
}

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
}

// Create registers an installation. The token is sealed before hitting disk.
func (r *Registry) Create(in SaveInput) (*SiteView, error) {
	u, name, err := normalize(in)
	if err != nil {
		return nil, err
	}
	if in.Token == "" {
		return nil, errors.New("falta el token de API de la instalación")
	}
	sealed, err := r.seal(in.Token)
	if err != nil {
		return nil, err
	}
	s, err := r.DB.InsertHubSite(db.HubSite{
		Name: name, URL: u, Token: sealed, Color: in.Color,
		SortOrder: in.SortOrder, Enabled: in.Enabled,
	})
	if err != nil {
		return nil, err
	}
	v := view(*s)
	return &v, nil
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
	u, name, err := normalize(in)
	if err != nil {
		return nil, err
	}
	token := current.Token
	if in.Token != "" {
		if token, err = r.seal(in.Token); err != nil {
			return nil, err
		}
	}
	current.Name, current.URL, current.Token = name, u, token
	current.Color, current.SortOrder, current.Enabled = in.Color, in.SortOrder, in.Enabled
	if err := r.DB.UpdateHubSite(*current); err != nil {
		return nil, err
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
		token := ""
		if s.Token != "" {
			if token, err = r.Cipher.Open(s.Token); err != nil {
				return nil, fmt.Errorf("descifrar el token de %s: %w", s.Name, err)
			}
		}
		out = append(out, Target{ID: s.ID, Name: s.Name, URL: s.URL, Token: token, Color: s.Color})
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
}

func (r *Registry) seal(token string) (string, error) {
	if r.Cipher == nil {
		return "", errors.New("falta la clave de cifrado (HELIOS_SECRETS_KEY o secrets.key)")
	}
	return r.Cipher.Seal(token)
}

func view(s db.HubSite) SiteView {
	name := strings.TrimSpace(s.Name)
	if name == "" {
		name = s.URL
	}
	return SiteView{
		ID: s.ID, Name: name, URL: s.URL, Color: s.Color,
		SortOrder: s.SortOrder, Enabled: s.Enabled,
		HasToken: s.Token != "", CreatedAt: s.CreatedAt,
	}
}

func normalize(in SaveInput) (urlOut, name string, err error) {
	name = strings.TrimSpace(in.Name)
	raw := strings.TrimSpace(in.URL)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", ErrInvalidURL
	}
	if name == "" {
		name = u.Host
	}
	return strings.TrimRight(u.String(), "/"), name, nil
}
