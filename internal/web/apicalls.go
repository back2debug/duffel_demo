package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"duffel_demo/internal/apitrace"
)

// tracedWriter carries the request's recorder to render, so pages can show
// the Duffel calls made to build them without every handler passing it on.
type tracedWriter struct {
	http.ResponseWriter
	rec *apitrace.Recorder
}

// traceCalls gives each request a recorder for its Duffel calls.
func traceCalls(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &apitrace.Recorder{}
		next.ServeHTTP(&tracedWriter{w, rec}, r.WithContext(apitrace.With(r.Context(), rec)))
	})
}

// layoutData is what the layout template gets: the page itself, and the
// Duffel calls made while building it.
type layoutData struct {
	Page  any
	Calls []apiCallView
}

type apiCallView struct {
	apitrace.Exchange
	Step     string // what the call was for, in plain words
	Path     string // URL without the host, e.g. /air/offers/off_...?x=y
	Status   string // e.g. "200 OK", or "no response"
	Failed   bool
	Duration string
}

func apiCalls(w http.ResponseWriter) []apiCallView {
	tw, ok := w.(*tracedWriter)
	if !ok {
		return nil
	}
	var views []apiCallView
	for i, e := range tw.rec.Exchanges() {
		v := apiCallView{Exchange: e, Step: fmt.Sprintf("%d. %s", i+1, stepName(e)), Path: e.URL, Duration: e.Duration.String()}
		if u, err := url.Parse(e.URL); err == nil {
			v.Path = u.RequestURI()
		}
		switch {
		case e.Status == 0:
			v.Status, v.Failed = "no response", true
		default:
			v.Status = fmt.Sprintf("%d %s", e.Status, http.StatusText(e.Status))
			v.Failed = e.Status >= 300
		}
		views = append(views, v)
	}
	return views
}

// stepName says what a Duffel call is for.
func stepName(e apitrace.Exchange) string {
	path := e.URL
	if u, err := url.Parse(e.URL); err == nil {
		path = u.Path
	}
	switch {
	case e.Method == http.MethodPost && path == "/air/offer_requests":
		return "Search for flights (create offer request)"
	case e.Method == http.MethodGet && strings.HasPrefix(path, "/air/offers/"):
		return "Get the offer: latest price, bags and passenger IDs"
	case e.Method == http.MethodGet && path == "/air/seat_maps":
		return "Get seat maps"
	case e.Method == http.MethodPost && path == "/air/orders":
		return "Create the order (book and pay)"
	}
	return e.Method + " " + path
}
