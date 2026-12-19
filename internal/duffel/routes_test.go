package duffel

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	"duffel_demo/internal/flights"
)

// These tests replay responses saved from Duffel's test routes
// (https://duffel.com/docs/api/overview/test-your-integration), recorded on
// 2026-12-18. They run without a token.

// replay answers every request with one saved response.
func replay(t *testing.T, status int, fixture, requestID string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("X-Request-Id", requestID)
		w.WriteHeader(status)
		w.Write(readFixture(t, fixture))
	}
}

func wantDiagnostics(t *testing.T, err error, code, requestID string) {
	t.Helper()
	var d flights.Diagnostics
	if !errors.As(err, &d) {
		t.Fatalf("error %v carries no code or request ID", err)
	}
	if d.ErrorCode() != code || d.RequestID() != requestID {
		t.Errorf("code %q, request ID %q; want %q, %q", d.ErrorCode(), d.RequestID(), code, requestID)
	}
}

func TestRouteNoFlights(t *testing.T) { // PVD to RAI
	c, _ := newTestClient(t, replay(t, 201, "route_pvd_rai_no_offers.json", "r"))
	offers, err := c.Search(context.Background(), searchReq)
	if err != nil || len(offers) != 0 {
		t.Fatalf("got %d offers, err %v; want none and no error", len(offers), err)
	}
}

func TestRouteConnectingFlights(t *testing.T) { // LHR to DXB
	c, _ := newTestClient(t, replay(t, 201, "route_lhr_dxb_connecting.json", "r"))
	offers, err := c.Search(context.Background(), searchReq)
	if err != nil {
		t.Fatal(err)
	}
	if len(offers) != 3 {
		t.Fatalf("got %d offers, want 3", len(offers))
	}
	for _, o := range offers {
		s := o.Slices[0]
		if s.Stops() != 1 || s.Segments[0].Destination != s.Segments[1].Origin {
			t.Errorf("%s: %d stops, segments %+v", o.Airline, s.Stops(), s.Segments)
		}
	}
}

func TestRouteSearchTimeout(t *testing.T) { // STN to LHR
	c, _ := newTestClient(t, replay(t, 504, "route_stn_lhr_search_timeout.json", "GPJyx9Q5GrZUFosAimIC"))
	_, err := c.Search(context.Background(), searchReq)
	if !errors.Is(err, flights.ErrTimeout) {
		t.Fatalf("got %v, want ErrTimeout", err)
	}
	wantDiagnostics(t, err, "gateway_timeout_error", "GPJyx9Q5GrZUFosAimIC")
}

func TestRouteOfferGone(t *testing.T) { // LGW to LHR
	c, _ := newTestClient(t, replay(t, 422, "route_lgw_lhr_offer_gone.json", "GPJyy3A4FQ1JiS0ARdkL"))
	_, err := c.GetOffer(context.Background(), "off_035H0cqbyEwN7t9IIeqIfg")
	if !errors.Is(err, flights.ErrOfferNotFound) {
		t.Fatalf("got %v, want ErrOfferNotFound", err)
	}
	wantDiagnostics(t, err, "offer_no_longer_available", "GPJyy3A4FQ1JiS0ARdkL")
}
