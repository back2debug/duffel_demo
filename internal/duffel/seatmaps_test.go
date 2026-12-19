package duffel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"duffel_demo/internal/flights"
)

// Recorded from Duffel test mode on 2026-12-18 (two adults, economy).
const (
	jfkOffer   = "off_035H10aP6DxTMi4gqirLRA"
	jfkSegment = "seg_0000BDaSTIU7uuOnvq5L60"
	jfkPaxA    = "pas_0000BDaSTIMKNuA1XeR6wO"
	jfkPaxB    = "pas_0000BDaSTIMKNuA1XeR6wP"
	jfkBagA    = "ase_0000BDaSTSDPuZkGWOa8ES"
	seat28CA   = "ase_0000BDaSTQXbxpwKuxmEdg" // 28C for passenger A
	seat28EB   = "ase_0000BDaSTQXbxpwKuxmEdj" // 28E for passenger B
)

// seatServer serves a recorded offer and its seat maps, and records orders.
type seatServer struct {
	t        *testing.T
	offer    string // fixture names
	seatMaps []byte
	orders   atomic.Int32
	order    []byte // last order body
}

func (s *seatServer) handler(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/air/seat_maps":
		w.Write(s.seatMaps)
	case r.Method == http.MethodGet:
		w.Write(readFixture(s.t, s.offer))
	default:
		s.orders.Add(1)
		s.order, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusCreated)
		w.Write(readFixture(s.t, "order.json"))
	}
}

func newSeatClient(t *testing.T, offer, seatMaps string) (*Client, *seatServer) {
	s := &seatServer{t: t, offer: offer, seatMaps: readFixture(t, seatMaps)}
	c, _ := newTestClient(t, s.handler)
	c.now = func() time.Time { return time.Date(2026, 12, 18, 20, 50, 0, 0, time.UTC) }
	return c, s
}

func countSeats(m flights.SeatMap, passengerID string) (seats, free int, types map[string]int) {
	types = map[string]int{}
	for _, c := range m.Cabins {
		for _, r := range c.Rows {
			for _, s := range r.Sections {
				for _, e := range s.Elements {
					types[e.Type]++
					if e.Type == "seat" {
						seats++
						if _, ok := e.ServiceFor(passengerID); ok {
							free++
						}
					}
				}
			}
		}
	}
	return seats, free, types
}

func TestSeatMapsDirect(t *testing.T) { // LHR to JFK: one flight, one map
	c, _ := newSeatClient(t, "offer_seats_lhr_jfk.json", "seat_maps_lhr_jfk.json")
	maps, err := c.SeatMaps(context.Background(), getOffer(t, c, jfkOffer))
	if err != nil {
		t.Fatal(err)
	}
	if len(maps) != 1 || maps[0].SegmentID != jfkSegment {
		t.Fatalf("maps = %d, first for %q", len(maps), maps[0].SegmentID)
	}
	cabin := maps[0].Cabins[0]
	if cabin.CabinClass != "economy" || len(cabin.Rows) != 27 || len(cabin.Rows[0].Sections) != 3 {
		t.Errorf("cabin %s: %d rows, %d sections", cabin.CabinClass, len(cabin.Rows), len(cabin.Rows[0].Sections))
	}
	seats, free, types := countSeats(maps[0], jfkPaxA)
	if seats != 192 || free != 76 {
		t.Errorf("%d seats, %d free; want 192 and 76", seats, free)
	}
	for _, typ := range []string{"exit_row", "lavatory", "galley", "bassinet", "empty"} {
		if types[typ] == 0 {
			t.Errorf("no %s elements kept", typ)
		}
	}
}

func TestBookWithSeatsAndBag(t *testing.T) {
	c, s := newSeatClient(t, "offer_seats_lhr_jfk.json", "seat_maps_lhr_jfk.json")
	born := time.Date(1990, 1, 1, 0, 0, 0, 0, time.UTC)
	req := flights.BookingRequest{
		OfferID: jfkOffer,
		Passengers: []flights.PassengerDetails{
			{ID: jfkPaxA, Title: "ms", GivenName: "Test", FamilyName: "Traveler", BornOn: born, Gender: "f", Email: "a@example.com", PhoneNumber: "+442080160508"},
			{ID: jfkPaxB, Title: "mr", GivenName: "Second", FamilyName: "Traveler", BornOn: born, Gender: "m", Email: "b@example.com", PhoneNumber: "+442080160509"},
		},
		Bags: []flights.BagSelection{{ID: jfkBagA, Quantity: 1}},
		Seats: []flights.SeatChoice{
			{PassengerID: jfkPaxA, SegmentID: jfkSegment, Designator: "28C"},
			{PassengerID: jfkPaxB, SegmentID: jfkSegment, Designator: "28E"},
		},
		ExpectedAmount:   "499.02", // 439.02 + 20.00 bag + 2 × 20.00 seats
		ExpectedCurrency: "USD",
	}
	if _, err := c.Book(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	var body struct {
		Data orderBody `json:"data"`
	}
	if err := json.Unmarshal(s.order, &body); err != nil {
		t.Fatal(err)
	}
	want := []orderService{{jfkBagA, 1}, {seat28CA, 1}, {seat28EB, 1}}
	if len(body.Data.Services) != 3 || body.Data.Services[0] != want[0] || body.Data.Services[1] != want[1] || body.Data.Services[2] != want[2] {
		t.Errorf("services = %+v, want %+v", body.Data.Services, want)
	}
	if body.Data.Payments[0].Amount != "499.02" {
		t.Errorf("paid %s, want 499.02", body.Data.Payments[0].Amount)
	}
}

func TestBookSeatTakenMeanwhile(t *testing.T) {
	c, s := newSeatClient(t, "offer_seats_lhr_jfk.json", "seat_maps_lhr_jfk.json")
	// 28C was free when chosen; by booking time its services are gone.
	before := s.seatMaps
	s.seatMaps = bytes.Replace(s.seatMaps, []byte(`"available_services":[{"passenger_id":"pas_0000BDaSTIMKNuA1XeR6wO","total_currency":"USD","total_amount":"20.00","id":"`+seat28CA+`"}`),
		[]byte(`"available_services":[{"passenger_id":"pas_0000BDaSTIMKNuA1XeR6wX","total_currency":"USD","total_amount":"20.00","id":"`+seat28CA+`"}`), 1)
	if bytes.Equal(before, s.seatMaps) {
		t.Fatal("fixture edit didn't apply")
	}
	_, err := c.Book(context.Background(), flights.BookingRequest{
		OfferID:          jfkOffer,
		Passengers:       []flights.PassengerDetails{{ID: jfkPaxA}, {ID: jfkPaxB}},
		Seats:            []flights.SeatChoice{{PassengerID: jfkPaxA, SegmentID: jfkSegment, Designator: "28C"}},
		ExpectedAmount:   "459.02",
		ExpectedCurrency: "USD",
	})
	if !errors.Is(err, flights.ErrSeatUnavailable) {
		t.Fatalf("got %v, want ErrSeatUnavailable", err)
	}
	if s.orders.Load() != 0 {
		t.Error("an order was sent")
	}
}

// getOffer fetches an offer the way the web layer does before asking for
// its seat maps.
func getOffer(t *testing.T, c *Client, id string) flights.Offer {
	t.Helper()
	o, err := c.GetOffer(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return o
}
