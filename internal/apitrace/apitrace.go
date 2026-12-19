// Package apitrace records the calls made to Duffel while one page is being
// built, so the page can show them. A Recorder lives in the request's
// context; the Duffel client adds to it and the web layer reads it.
//
// Everything here ends up in HTML, so the client must hand over bodies that
// are already safe: no token, no client keys. Headers are never recorded
// whole; the client lists the ones that are safe to show.
package apitrace

import (
	"context"
	"sync"
	"time"
)

// Exchange is one call to Duffel.
type Exchange struct {
	Method          string
	URL             string   // full URL with query; never holds the token
	RequestHeaders  []Header // only the safe ones; never Authorization
	RequestBody     string   // pretty-printed JSON, or "" for none
	Status          int      // 0 if no response arrived
	ResponseHeaders []Header
	ResponseBody    string
	Truncated       bool // ResponseBody was cut short for display
	Duration        time.Duration
	RequestID       string
	Err             string // transport failure (e.g. timeout), if any
}

// Header is one HTTP header line.
type Header struct{ Name, Value string }

// Recorder collects the exchanges of one incoming request. It is safe for
// concurrent use.
type Recorder struct {
	mu   sync.Mutex
	list []Exchange
}

// Add records an exchange. On a nil Recorder it does nothing.
func (r *Recorder) Add(e Exchange) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, e)
}

// Exchanges returns a copy of what has been recorded, in order.
func (r *Recorder) Exchanges() []Exchange {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Exchange(nil), r.list...)
}

type key struct{}

// With returns a context that carries r.
func With(ctx context.Context, r *Recorder) context.Context {
	return context.WithValue(ctx, key{}, r)
}

// From returns the context's recorder, or nil if it has none.
func From(ctx context.Context) *Recorder {
	r, _ := ctx.Value(key{}).(*Recorder)
	return r
}
