package duffel

import (
	"context"
	"net/http"
	"testing"
	"time"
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
