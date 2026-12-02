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
	Client   *http.Client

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
		Timeout:  1500 * time.Millisecond,
		StaleFor: 10 * time.Minute,
		CacheTTL: 30 * time.Second,
		Client:   &http.Client{Timeout: 3 * time.Second},
		fetch:    Fetch,
	}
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
