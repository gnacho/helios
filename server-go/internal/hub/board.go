package hub

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// States of one card in the board.
const (
	StateOK      = "ok"      // fetched right now
	StateStale   = "stale"   // fetch failed, last good answer is still fresh enough
	StateOffline = "offline" // fetch failed and there is nothing recent to show
)

// Board fetches every installation in parallel with a short timeout and keeps
// the last good answer in memory. No table, no series: if the process restarts,
// the board starts empty and refills on the next request, as agreed.
type Board struct {
	// Timeout per installation. Short on purpose: one dead site must not delay
	// the rest of the board.
	Timeout time.Duration
	// StaleFor is how long a failed answer may still be shown as stale.
	StaleFor time.Duration
	// CacheTTL avoids hammering the installations while the board is open.
	CacheTTL time.Duration
	// PushFreshFor is how recent the last push must be for a push site to
	// count as ok. It leaves room for a missed message at the default send
	// interval of one minute.
	PushFreshFor time.Duration
	Client       *http.Client

	// Push holds what installations that cannot be called have sent.
	Push *PushStore

	fetch func(ctx context.Context, client *http.Client, url, token string) (*Summary, error)

	mu      sync.Mutex
	entries map[string]entry
}

type entry struct {
	summary   *Summary
	fetchedAt time.Time
	lastErr   string
}

// Card is one row of the board.
type Card struct {
	Target    Target
	State     string
	Summary   *Summary
	Err       string
	FetchedAt time.Time
}

// NewBoard returns a board with the production timings.
func NewBoard() *Board {
	return &Board{
		Timeout:      1500 * time.Millisecond,
		StaleFor:     10 * time.Minute,
		CacheTTL:     30 * time.Second,
		PushFreshFor: 3 * time.Minute,
		Client:       &http.Client{Timeout: 3 * time.Second},
		Push:         NewPushStore(),
		fetch:        Fetch,
	}
}

// Accept records a summary one installation pushed. The board is the only
// owner of the store, so the API handler does not need to know about it.
func (b *Board) Accept(siteID string, s *Summary, at time.Time) {
	if b.Push == nil {
		b.Push = NewPushStore()
	}
	b.Push.Put(siteID, s, at)
}

// LastPush reports when one installation last sent a summary, so the sites
// page can say whether the channel works without calling anything.
func (b *Board) LastPush(siteID string) (time.Time, bool) {
	if b.Push == nil {
		return time.Time{}, false
	}
	sum, at, ok := b.Push.Get(siteID)
	if !ok || sum == nil {
		return time.Time{}, false
	}
	return at, true
}

// LastGood returns the last good answer of one installation and when it was
// taken, without calling anything. A detail page that has just failed to reach
// an installation uses it to say what it last knew, instead of showing an
// empty error and nothing else.
func (b *Board) LastGood(siteID string) (*Summary, time.Time, bool) {
	if b.Push != nil {
		if sum, at, ok := b.Push.Get(siteID); ok && sum != nil {
			return sum, at, true
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.entries[siteID]
	if !ok || e.summary == nil {
		return nil, time.Time{}, false
	}
	return e.summary, e.fetchedAt, true
}

// ForgetPush drops what one installation pushed, for when it is deleted or
// moved back to pull mode.
func (b *Board) ForgetPush(siteID string) {
	if b.Push != nil {
		b.Push.Forget(siteID)
	}
	b.mu.Lock()
	delete(b.entries, siteID)
	b.mu.Unlock()
}

// Snapshot returns one card per target, in the given order. Cached answers
// younger than CacheTTL are served without asking again.
func (b *Board) Snapshot(ctx context.Context, targets []Target) []Card {
	b.mu.Lock()
	if b.entries == nil {
		b.entries = map[string]entry{}
	}
	cached := make(map[string]entry, len(b.entries))
	for k, v := range b.entries {
		cached[k] = v
	}
	b.mu.Unlock()

	now := time.Now()
	cards := make([]Card, len(targets))
	var wg sync.WaitGroup
	for i := range targets {
		t := targets[i]
		// A push installation is never called: the board reads the last
		// message it sent, so an unreachable network is not a failure.
		if t.IsPush() {
			cards[i] = b.pushCard(t)
			continue
		}
		if e, ok := cached[t.ID]; ok && now.Sub(e.fetchedAt) < b.CacheTTL && e.lastErr == "" {
			cards[i] = Card{Target: t, State: StateOK, Summary: e.summary, FetchedAt: e.fetchedAt}
			continue
		}
		wg.Add(1)
		go func(i int, t Target) {
			defer wg.Done()
			cards[i] = b.fetchOne(ctx, t, cached[t.ID])
		}(i, t)
	}
	wg.Wait()

	b.mu.Lock()
	for _, c := range cards {
		if c.Target.IsPush() {
			continue
		}
		if c.State == StateOK && c.Summary != nil {
			b.entries[c.Target.ID] = entry{summary: c.Summary, fetchedAt: c.FetchedAt}
			continue
		}
		if prev, ok := b.entries[c.Target.ID]; ok {
			prev.lastErr = c.Err
			b.entries[c.Target.ID] = prev
		} else {
			b.entries[c.Target.ID] = entry{lastErr: c.Err, fetchedAt: c.FetchedAt}
		}
	}
	b.mu.Unlock()
	return cards
}

// pushCard builds the card of an installation that reports by pushing. It is
// ok while the last message is recent, stale within the same window a failed
// fetch may be shown, and offline after that: a site that stopped sending must
// not keep showing yesterday's figures as current.
func (b *Board) pushCard(t Target) Card {
	sum, at, ok := b.Push.Get(t.ID)
	if !ok || sum == nil {
		return Card{Target: t, State: StateOffline, Err: "sin datos enviados por la instalación"}
	}
	age := time.Since(at)
	card := Card{Target: t, Summary: sum, FetchedAt: at}
	switch {
	case age <= b.PushFreshFor:
		card.State = StateOK
	case age <= b.StaleFor:
		card.State = StateStale
	default:
		card.State = StateOffline
		card.Summary = nil
		card.Err = "la instalación lleva " + age.Round(time.Minute).String() + " sin enviar datos"
	}
	return card
}

func (b *Board) fetchOne(parent context.Context, t Target, prev entry) Card {
	ctx, cancel := context.WithTimeout(parent, b.Timeout)
	defer cancel()
	sum, err := b.fetch(ctx, b.Client, t.URL, t.Token)
	if err == nil {
		return Card{Target: t, State: StateOK, Summary: sum, FetchedAt: time.Now()}
	}
	age := time.Since(prev.fetchedAt)
	card := Card{Target: t, Err: err.Error(), FetchedAt: time.Now()}
	if prev.summary != nil && age <= b.StaleFor {
		card.State = StateStale
		card.Summary = prev.summary
		card.FetchedAt = prev.fetchedAt
		return card
	}
	card.State = StateOffline
	return card
}

// SetFetch is for tests: replaces the network call.
func (b *Board) SetFetch(fn func(ctx context.Context, client *http.Client, url, token string) (*Summary, error)) {
	b.fetch = fn
}
