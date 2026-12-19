package web

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"duffel_demo/internal/apitrace"
	"duffel_demo/internal/fake"
	"duffel_demo/internal/flights"
)

// tracingProvider pretends to call Duffel, recording one call per search.
type tracingProvider struct{ *fake.Provider }

func (p tracingProvider) Search(ctx context.Context, req flights.SearchRequest) ([]flights.Offer, error) {
	apitrace.From(ctx).Add(apitrace.Exchange{
		Method: "POST", URL: "https://api.duffel.com/air/offer_requests?return_offers=true", Status: 201,
		Duration: 1500 * time.Millisecond, RequestID: "req_x", RequestBody: `{"data": "<b>sent</b>"}`, ResponseBody: `{"data": {}}`,
	})
	apitrace.From(ctx).Add(apitrace.Exchange{Method: "GET", URL: "https://api.duffel.com/air/seat_maps?offer_id=off_1", Err: "timeout"})
	return p.Provider.Search(ctx, req)
}

func TestAPICallsPanel(t *testing.T) {
	now := func() time.Time { return testToday.Add(12 * time.Hour) }
	site, err := New(tracingProvider{fake.New(now)}, slog.New(slog.DiscardHandler), now, false)
	if err != nil {
		t.Fatal(err)
	}
	// Off unless asked for.
	off := httptest.NewServer(site.Handler())
	defer off.Close()
	if _, b := get(t, off, searchQuery); strings.Contains(b, "Duffel API details") {
		t.Error("panel shown without ShowAPICalls")
	}
	site.ShowAPICalls()
	ts := httptest.NewServer(site.Handler())
	defer ts.Close()

	_, body := get(t, ts, searchQuery)
	for _, want := range []string{
		"Duffel API details: 2 calls for this page",
		"1. Search for flights (create offer request)",
		"<code>POST /air/offer_requests?return_offers=true</code> → <span class=\"status\">201 Created</span> · 1.5s · request ID req_x",
		"&lt;b&gt;sent&lt;/b&gt;", // bodies are escaped
		`<details class="api-call failed">`,
		"2. Get seat maps",
		"no response",
		"Error: timeout",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}

	// Pages that make no calls (and the fake data) show no panel.
	_, home := get(t, ts, "/")
	if strings.Contains(home, "Duffel API details") {
		t.Error("home page shows a panel")
	}
	plain, _ := newTestSite(t)
	if _, b := get(t, plain, searchQuery); strings.Contains(b, "Duffel API details") {
		t.Error("fake data shows a panel")
	}
}
