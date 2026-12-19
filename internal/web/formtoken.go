package web

import (
	"crypto/rand"
	"sync"
	"time"
)

const formTokenTTL = time.Hour

// formTokens issues one-time tokens for the booking form. Each token is tied
// to one offer and can be used once, which stops a double submit (or a page
// refresh) from booking twice.
type formTokens struct {
	now func() time.Time

	mu     sync.Mutex
	tokens map[string]formToken
}

type formToken struct {
	offerID   string
	expiresAt time.Time
}

func newFormTokens(now func() time.Time) *formTokens {
	return &formTokens{now: now, tokens: make(map[string]formToken)}
}

// issue creates a token for offerID.
func (t *formTokens) issue(offerID string) string {
	tok := rand.Text()
	now := t.now()

	t.mu.Lock()
	defer t.mu.Unlock()
	for k, v := range t.tokens {
		if now.After(v.expiresAt) {
			delete(t.tokens, k)
		}
	}
	t.tokens[tok] = formToken{offerID: offerID, expiresAt: now.Add(formTokenTTL)}
	return tok
}

// valid reports whether tok is unused, unexpired and for offerID, without
// using it up.
func (t *formTokens) valid(tok, offerID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	v, ok := t.tokens[tok]
	return ok && v.offerID == offerID && !t.now().After(v.expiresAt)
}

// consume uses up tok. It returns false if the token was not valid, which
// includes having been used already.
func (t *formTokens) consume(tok, offerID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	v, ok := t.tokens[tok]
	if !ok || v.offerID != offerID || t.now().After(v.expiresAt) {
		return false
	}
	delete(t.tokens, tok)
	return true
}
