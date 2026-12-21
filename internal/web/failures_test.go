package web

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"duffel_demo/internal/fake"
	"duffel_demo/internal/flights"
)

// diagErr is a provider error with a code and request ID, like Duffel's.
type diagErr struct{ code, requestID, message string }

func (e diagErr) Error() string     { return e.message }
func (e diagErr) ErrorCode() string { return e.code }
func (e diagErr) RequestID() string { return e.requestID }

// stubProvider wraps the fake provider and fails whichever step is set.
type stubProvider struct {
	*fake.Provider
	searchErr, getErr, orderErr error
}

func (p stubProvider) Search(ctx context.Context, req flights.SearchRequest) ([]flights.Offer, error) {
	if p.searchErr != nil {
		return nil, p.searchErr
	}
	return p.Provider.Search(ctx, req)
}

func (p stubProvider) GetOffer(ctx context.Context, id string) (flights.Offer, error) {
	if p.getErr != nil {
		return flights.Offer{}, p.getErr
	}
	return p.Provider.GetOffer(ctx, id)
}

func (p stubProvider) PlaceOrder(ctx context.Context, req flights.OrderRequest) (flights.Booking, error) {
	if p.orderErr != nil {
		return flights.Booking{}, p.orderErr
	}
	return p.Provider.PlaceOrder(ctx, req)
}

func TestFailurePages(t *testing.T) {
	// The raw message must never reach the page; only the code and ID may.
	duffelErr := func(code string) error {
		return diagErr{code: code, requestID: "req_" + code, message: "RAW-DUFFEL-MESSAGE"}
	}
	wrap := func(sentinel error, code string) error {
		return fmt.Errorf("layer: %w: %w", sentinel, duffelErr(code))
	}

	tests := []struct {
		name        string
		stub        stubProvider
		step        string // "search", "offer" or "book"
		status      int
		title, code string
	}{
		{"search timeout", stubProvider{searchErr: wrap(flights.ErrTimeout, "gateway_timeout_error")}, "search", 504, "Search timed out", "gateway_timeout_error"},
		{"search failed", stubProvider{searchErr: duffelErr("airline_internal")}, "search", 502, "Search failed", "airline_internal"},
		{"offer gone", stubProvider{getErr: wrap(flights.ErrOfferNotFound, "offer_no_longer_available")}, "offer", 404, "Offer no longer available", "offer_no_longer_available"},
		{"offer lookup failed", stubProvider{getErr: duffelErr("internal_server_error")}, "offer", 502, "Offer unavailable", "internal_server_error"},
		{"order fails", stubProvider{orderErr: wrap(flights.ErrOutcomeUnknown, "airline_unknown")}, "book", 502, "Booking not confirmed", "airline_unknown"},
		{"insufficient balance", stubProvider{orderErr: wrap(flights.ErrInsufficientBalance, "insufficient_balance")}, "book", 402, "Payment failed", "insufficient_balance"},
		{"offer gone at order", stubProvider{orderErr: wrap(flights.ErrOfferNotFound, "offer_expired")}, "book", 404, "Offer no longer available", "offer_expired"},
		{"order refused", stubProvider{orderErr: duffelErr("order_not_created")}, "book", 502, "Booking failed", "order_not_created"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := func() time.Time { return testToday.Add(12 * time.Hour) }
			tt.stub.Provider = fake.New(now)
			site, err := New(tt.stub, slog.New(slog.DiscardHandler), now, false)
			if err != nil {
				t.Fatal(err)
			}
			ts := httptest.NewServer(site.Handler())
			defer ts.Close()

			// Searches always go to the fake when the stub doesn't fail them.
			offerID := ""
			if tt.step != "search" {
				offers, err := tt.stub.Provider.Search(context.Background(), flights.SearchRequest{
					Origin: "LHR", Destination: "JFK", DepartureDate: testToday.AddDate(0, 1, 0), Adults: 1, Cabin: flights.CabinEconomy,
				})
				if err != nil {
					t.Fatal(err)
				}
				offerID = offers[0].ID
			}

			var resp *http.Response
			var body string
			switch tt.step {
			case "search":
				resp, body = get(t, ts, searchQuery)
			case "offer":
				resp, body = get(t, ts, "/offers/"+offerID)
			case "book":
				// The stub only fails PlaceOrder, so the offer page and form are real.
				_, page := get(t, ts, "/offers/"+offerID)
				resp, body = postForm(t, ts, bookingForm(t, page, 1))
			}

			if resp.StatusCode != tt.status {
				t.Errorf("status %d, want %d", resp.StatusCode, tt.status)
			}
			if !strings.Contains(body, "<h1>"+tt.title+"</h1>") {
				t.Errorf("page lacks title %q", tt.title)
			}
			if !strings.Contains(body, "Error code: "+tt.code) || !strings.Contains(body, "Request ID: req_"+tt.code) {
				t.Errorf("page lacks code and request ID for %s", tt.code)
			}
			if strings.Contains(body, "RAW-DUFFEL-MESSAGE") {
				t.Error("raw provider message reached the page")
			}
		})
	}
}

func TestSafeDetail(t *testing.T) {
	tests := []struct{ in, want string }{
		{"offer_no_longer_available", "offer_no_longer_available"},
		{"GPJyy-NlkIbtFSYAiFuC", "GPJyy-NlkIbtFSYAiFuC"},
		{"", ""},
		{"<script>", ""},
		{"has space", ""},
		{strings.Repeat("a", 101), ""},
	}
	for _, tt := range tests {
		if got := safeDetail(tt.in); got != tt.want {
			t.Errorf("safeDetail(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
