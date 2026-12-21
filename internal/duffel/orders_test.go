package duffel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"duffel_demo/internal/flights"
)

const (
	fixtureOfferID  = "off_0000AT1testDirectOffer"
	fixtureAmount   = "524.10"
	fixtureCurrency = "USD"
)

func fixturePassengers() []flights.PassengerDetails {
	born := time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)
	p := flights.PassengerDetails{
		Title: "ms", GivenName: "Test", FamilyName: "Traveler", BornOn: born,
		Gender: "f", Email: "test@example.com", PhoneNumber: "+442080160508",
	}
	a, b := p, p
	a.ID, b.ID = "pas_0000AT1testPassengerA", "pas_0000AT1testPassengerB"
	return []flights.PassengerDetails{a, b}
}

func bookingRequest() flights.BookingRequest {
	return flights.BookingRequest{
		OfferID:          fixtureOfferID,
		Passengers:       fixturePassengers(),
		ExpectedAmount:   fixtureAmount,
		ExpectedCurrency: fixtureCurrency,
	}
}

func TestGetOfferRequest(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != "/air/offers/"+fixtureOfferID {
			t.Errorf("got %s %s", r.Method, r.URL.EscapedPath())
		}
		if r.Header.Get("Content-Type") != "" {
			t.Error("GET should not send Content-Type")
		}
		if r.Header.Get("Authorization") != "Bearer "+testToken || r.Header.Get("Duffel-Version") != "v2" {
			t.Error("missing Duffel headers")
		}
		w.Write(readFixture(t, "offer.json"))
	})
	offer, err := c.GetOffer(context.Background(), fixtureOfferID)
	if err != nil {
		t.Fatal(err)
	}
	if offer.TotalAmount != fixtureAmount || len(offer.Passengers) != 2 {
		t.Errorf("offer = %+v", offer)
	}
}

func TestBookRequest(t *testing.T) {
	var orders atomic.Int32
	c, logs := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/air/offers/"+fixtureOfferID:
			w.Write(readFixture(t, "offer.json"))
		case r.Method == http.MethodPost && r.URL.Path == "/air/orders":
			orders.Add(1)
			if r.Header.Get("Content-Type") != "application/json" {
				t.Error("missing Content-Type")
			}
			var got struct {
				Data orderBody `json:"data"`
			}
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			want := orderBody{
				Type:           "instant",
				SelectedOffers: []string{fixtureOfferID},
				Payments:       []paymentJSON{{Type: "balance", Currency: fixtureCurrency, Amount: fixtureAmount}},
			}
			for _, id := range []string{"pas_0000AT1testPassengerA", "pas_0000AT1testPassengerB"} {
				want.Passengers = append(want.Passengers, orderPassenger{
					ID: id, Title: "ms", GivenName: "Test", FamilyName: "Traveler", BornOn: "1990-01-01",
					Gender: "f", Email: "test@example.com", PhoneNumber: "+442080160508",
				})
			}
			gotJSON, _ := json.Marshal(got.Data)
			wantJSON, _ := json.Marshal(want)
			if string(gotJSON) != string(wantJSON) {
				t.Errorf("order body\n got %s\nwant %s", gotJSON, wantJSON)
			}
			w.Header().Set("X-Request-Id", "req_order_1")
			w.WriteHeader(http.StatusCreated)
			w.Write(readFixture(t, "order.json"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})

	booking, err := flights.Book(context.Background(), c, bookingRequest())
	if err != nil {
		t.Fatal(err)
	}
	if booking.ID != "ord_0000AT7fakeOrder" || booking.BookingReference != "FAKE01" ||
		booking.TotalAmount != fixtureAmount || len(booking.Passengers) != 2 || len(booking.Slices) != 1 {
		t.Errorf("booking = %+v", booking)
	}
	if orders.Load() != 1 {
		t.Errorf("sent %d orders, want 1", orders.Load())
	}
	if !strings.Contains(logs.String(), "request_id=req_order_1") {
		t.Error("order request ID not logged")
	}
	for _, secret := range []string{testToken, "Traveler", "test@example.com", "+442080160508", "1990-01-01"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("logs contain %q", secret)
		}
	}
}

// TestBookOutcomes checks which failures might hide a real booking, and that
// an order is never sent twice.
func TestBookOutcomes(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		stall       bool // never answer, so the client times out
		wantOK      bool
		wantUnknown bool
	}{
		{name: "created", status: 201, body: "fixture", wantOK: true},
		{name: "accepted, still pending", status: 202, body: `{}`, wantUnknown: true},
		{name: "order not created", status: 422, body: `{"errors":[{"type":"invalid_state_error","code":"order_not_created","message":"Order not created"}],"meta":{"status":422,"request_id":"r"}}`},
		// Recorded from Duffel's test routes.
		{name: "insufficient balance (LGW to STN)", status: 422, body: string(readFixture(t, "route_lgw_stn_insufficient_balance.json"))},
		{name: "server error", status: 500, body: `{"errors":[{"type":"api_error","code":"internal_server_error"}],"meta":{"status":500,"request_id":"r"}}`, wantUnknown: true},
		{name: "airline error (LHR to LGW)", status: 502, body: string(readFixture(t, "route_lhr_lgw_order_fails.json")), wantUnknown: true},
		{name: "unavailable, nothing booked", status: 503, body: `{"errors":[],"meta":{"status":503,"request_id":"r"}}`},
		{name: "gateway timeout", status: 504, body: ``, wantUnknown: true},
		{name: "created but unreadable", status: 201, body: `{"data":`, wantUnknown: true},
		{name: "created without reference", status: 201, body: `{"data":{"id":"ord_x1"}}`, wantUnknown: true},
		{name: "client timeout", stall: true, wantUnknown: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var orders atomic.Int32
			c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					w.Write(readFixture(t, "offer.json"))
					return
				}
				orders.Add(1)
				io.Copy(io.Discard, r.Body)
				if tt.stall {
					select {
					case <-r.Context().Done():
					case <-time.After(5 * time.Second):
					}
					return
				}
				w.WriteHeader(tt.status)
				if tt.body == "fixture" {
					w.Write(readFixture(t, "order.json"))
				} else {
					io.WriteString(w, tt.body)
				}
			})

			ctx := context.Background()
			if tt.stall {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 200*time.Millisecond)
				defer cancel()
			}
			_, err := flights.Book(ctx, c, bookingRequest())

			if tt.wantOK != (err == nil) {
				t.Fatalf("err = %v, want ok=%v", err, tt.wantOK)
			}
			if got := errors.Is(err, flights.ErrOutcomeUnknown); got != tt.wantUnknown {
				t.Errorf("outcome unknown = %v, want %v (err %v)", got, tt.wantUnknown, err)
			}
			if orders.Load() != 1 {
				t.Errorf("sent %d orders, want exactly 1", orders.Load())
			}
		})
	}
}

func TestPlaceOrderPriceChanged(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		io.WriteString(w, `{"errors":[{"type":"invalid_state_error","code":"price_changed"}],"meta":{"status":422,"request_id":"req_pc"}}`)
	})
	_, err := c.PlaceOrder(context.Background(), flights.OrderRequest{
		Offer: flights.Offer{ID: fixtureOfferID, TotalCurrency: fixtureCurrency}, Amount: fixtureAmount,
	})
	if !errors.Is(err, flights.ErrOrderPriceChanged) || errors.Is(err, flights.ErrOutcomeUnknown) {
		t.Errorf("err = %v, want ErrOrderPriceChanged only", err)
	}
	wantDiagnostics(t, err, "price_changed", "req_pc")
}
