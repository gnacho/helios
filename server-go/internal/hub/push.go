package hub

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
)

// PushTokenPrefix is the visible, non-secret marker of a push credential. The
// wire format is "<PushTokenPrefix>_<prefix>_<secret>": the prefix finds the
// row and the secret only ever exists in plain text in the answer that issues
// it.
const PushTokenPrefix = "hpush"

// pushHexRe keeps anything that is not hex out of the lookup.
var pushHexRe = regexp.MustCompile(`^[a-f0-9]{12,64}$`)

// ErrPushToken means the credential is malformed, unknown or does not match.
// The caller answers 401 without saying which of the three happened.
var ErrPushToken = errors.New("credencial de push no válida")

// NewPushToken mints a credential. The plain form is returned once: only the
// prefix and the hash are meant to be stored.
func NewPushToken() (plain, prefix, hash string, err error) {
	var p [6]byte
	if _, err = rand.Read(p[:]); err != nil {
		return "", "", "", err
	}
	var secret [32]byte
	if _, err = rand.Read(secret[:]); err != nil {
		return "", "", "", err
	}
	prefix = hex.EncodeToString(p[:])
	secretStr := hex.EncodeToString(secret[:])
	plain = PushTokenPrefix + "_" + prefix + "_" + secretStr
	return plain, prefix, HashPushSecret(secretStr), nil
}

// HashPushSecret is the stored form of the secret half.
func HashPushSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// ParsePushToken splits the wire format without touching the database.
func ParsePushToken(raw string) (prefix, secret string, ok bool) {
	head, rest, found := strings.Cut(strings.TrimSpace(raw), "_")
	if !found || head != PushTokenPrefix {
		return "", "", false
	}
	prefix, secret, found = strings.Cut(rest, "_")
	if !found || !pushHexRe.MatchString(prefix) || !pushHexRe.MatchString(secret) {
		return "", "", false
	}
	return prefix, secret, true
}

// MatchPushSecret compares a presented secret against the stored hash in
// constant time.
func MatchPushSecret(secret, storedHash string) bool {
	expected := HashPushSecret(secret)
	if storedHash == "" {
		// Keep the cost of a site without a credential identical to a wrong
		// secret, so timing does not reveal which sites have one.
		subtle.ConstantTimeCompare([]byte(expected), []byte(strings.Repeat("0", len(expected))))
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(storedHash)) == 1
}

// PushStore keeps the last summary each push installation sent. Like the
// board, it lives in memory only: a hub restart starts empty and refills with
// the next push, and nothing about a remote site is written to disk.
type PushStore struct {
	mu      sync.Mutex
	entries map[string]pushed
}

type pushed struct {
	summary *Summary
	at      time.Time
}

// NewPushStore returns an empty store.
func NewPushStore() *PushStore { return &PushStore{entries: map[string]pushed{}} }

// Put records the summary one installation just pushed.
func (p *PushStore) Put(siteID string, s *Summary, at time.Time) {
	if p == nil || siteID == "" || s == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries == nil {
		p.entries = map[string]pushed{}
	}
	p.entries[siteID] = pushed{summary: s, at: at}
}

// Get returns the last summary of one installation and when it arrived.
func (p *PushStore) Get(siteID string) (*Summary, time.Time, bool) {
	if p == nil {
		return nil, time.Time{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.entries[siteID]
	if !ok {
		return nil, time.Time{}, false
	}
	return e.summary, e.at, true
}

// Forget drops what one installation pushed, for when it is deleted or moved
// back to pull mode.
func (p *PushStore) Forget(siteID string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.entries, siteID)
}
