package duffel

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"duffel_demo/internal/flights"
)

// From offer_with_bags.json, recorded from Duffel test mode (LHR to JFK,
// two adults): one extra checked bag per passenger at USD 20.00.
const (
	bagsOfferID = "off_035H0krruqLrhLwAnPsYc4"
	bagA        = "ase_0000BDaRYO4kJdSfQO9ZoY" // for passenger ...Kx
	bagB        = "ase_0000BDaRYO4kJdSfQO9ZoZ" // for passenger ...L1
	paxA        = "pas_0000BDaRY8OGojp6T4a1Kx"
	paxB        = "pas_0000BDaRY8OGojp6T4a1L1"
	segment     = "seg_0000BDaRY8UISKdyllOpkc"
)

func bagsClient(t *testing.T, h http.HandlerFunc) *Client {
	c, _ := newTestClient(t, h)
	c.now = func() time.Time { return time.Date(2026, 12, 18, 20, 30, 0, 0, time.UTC) }
	return c
}

func TestGetOfferMapsBags(t *testing.T) {
	c := bagsClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("return_available_services") != "true" {
			t.Errorf("query = %q, want return_available_services=true", r.URL.RawQuery)
		}
		w.Write(readFixture(t, "offer_with_bags.json"))
	})
	offer, err := c.GetOffer(context.Background(), bagsOfferID)
	if err != nil {
		t.Fatal(err)
	}
	if len(offer.Bags) != 2 {
		t.Fatalf("got %d bags, want 2", len(offer.Bags))
	}
	b := offer.Bags[0]
	if b.ID != bagA || b.Type != "checked" || b.MaxWeightKg != 23 || b.Amount != "20.00" || b.Currency != "USD" ||
		b.MaxQuantity != 1 || len(b.PassengerIDs) != 1 || b.PassengerIDs[0] != paxA || b.SegmentIDs[0] != segment {
		t.Errorf("bag = %+v", b)
	}

	seg := offer.Slices[0].Segments[0]
	if seg.ID != segment {
		t.Errorf("segment id %q", seg.ID)
	}
	// Each passenger has 1 checked and 1 carry-on included.
	if len(seg.IncludedBags) != 4 {
		t.Errorf("included bags = %+v", seg.IncludedBags)
	}
}

func TestRouteNoExtraServices(t *testing.T) { // BTS to ABV
	c := bagsClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write(readFixture(t, "route_bts_abv_no_services.json"))
	})
	offer, err := c.GetOffer(context.Background(), "off_035H0kwVTOUoUAyoaPpwXY")
	if err != nil {
		t.Fatal(err)
	}
	if len(offer.Bags) != 0 {
		t.Errorf("got %d bags, want none", len(offer.Bags))
	}
	if len(offer.Slices[0].Segments[0].IncludedBags) == 0 {
		t.Error("included bags missing")
	}
}

func TestBookWithBag(t *testing.T) {
	var gotBody struct {
		Data orderBody `json:"data"`
	}
	c := bagsClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Write(readFixture(t, "offer_with_bags.json"))
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusCreated)
		w.Write(readFixture(t, "order_with_bag.json"))
	})

	born := time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)
	req := flights.BookingRequest{
		OfferID: bagsOfferID,
		Passengers: []flights.PassengerDetails{
			{ID: paxA, Title: "ms", GivenName: "Test", FamilyName: "Traveler", BornOn: born, Gender: "f", Email: "a@example.com", PhoneNumber: "+442080160508"},
			{ID: paxB, Title: "mr", GivenName: "Second", FamilyName: "Traveler", BornOn: born, Gender: "m", Email: "b@example.com", PhoneNumber: "+442080160509"},
		},
		Bags:             []flights.BagSelection{{ID: bagA, Quantity: 1}},
		ExpectedAmount:   "474.40", // 454.40 + 20.00
		ExpectedCurrency: "USD",
	}
	booking, err := flights.Book(context.Background(), c, req)
	if err != nil {
		t.Fatal(err)
	}

	if len(gotBody.Data.Services) != 1 || gotBody.Data.Services[0] != (orderService{ID: bagA, Quantity: 1}) {
		t.Errorf("services = %+v", gotBody.Data.Services)
	}
	if p := gotBody.Data.Payments; len(p) != 1 || p[0].Amount != "474.40" || p[0].Currency != "USD" {
		t.Errorf("payments = %+v, want USD 474.40", p)
	}
	if len(booking.Bags) != 1 || booking.Bags[0].Quantity != 1 || booking.Bags[0].PassengerIDs[0] != paxA || booking.Bags[0].Type != "checked" {
		t.Errorf("booked bags = %+v", booking.Bags)
	}
}
