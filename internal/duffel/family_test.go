package duffel

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"duffel_demo/internal/flights"
)

// TestFamilyRoute replays a test-mode search and booking for one adult, a
// child of 5 and an infant of 1 (LHR to JFK and back). Duffel takes children
// and infants by age, prices them by type, and needs each infant on an
// adult's lap when booking.
func TestFamilyRoute(t *testing.T) {
	const offerID = "off_035Io9MSzohQpmaOyNplSa"
	adult, child, infant := "pas_0000BDgyeGWzTYYq1Cby2T", "pas_0000BDgyeGWzTYYq1Cby2U", "pas_0000BDgyeGWzTYYq1Cby2V"

	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Data json.RawMessage `json:"data"`
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/air/offer_requests":
			json.NewDecoder(r.Body).Decode(&body)
			var got offerRequestBody
			json.Unmarshal(body.Data, &got)
			want := `[{"type":"adult"},{"age":5},{"age":1}]`
			if b, _ := json.Marshal(got.Passengers); string(b) != want {
				t.Errorf("search passengers %s, want %s", b, want)
			}
			w.WriteHeader(http.StatusCreated)
			w.Write(readFixture(t, "route_lhr_jfk_family_search.json"))
		case r.Method == http.MethodGet && r.URL.Path == "/air/offers/"+offerID:
			w.Write(readFixture(t, "route_lhr_jfk_family_offer.json"))
		case r.Method == http.MethodPost && r.URL.Path == "/air/orders":
			json.NewDecoder(r.Body).Decode(&body)
			var got orderBody
			json.Unmarshal(body.Data, &got)
			laps := map[string]string{}
			for _, p := range got.Passengers {
				laps[p.ID] = p.InfantPassengerID
			}
			if want := map[string]string{adult: infant, child: "", infant: ""}; !maps.Equal(laps, want) {
				t.Errorf("laps sent %v, want %v", laps, want)
			}
			w.WriteHeader(http.StatusCreated)
			w.Write(readFixture(t, "route_lhr_jfk_family_order.json"))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	c.now = func() time.Time { return time.Date(2026, 12, 21, 19, 0, 0, 0, time.UTC) }

	req := searchReq
	req.Adults, req.Ages = 1, []int{5, 1}
	req.DepartureDate, req.ReturnDate = time.Date(2027, 2, 15, 0, 0, 0, 0, time.UTC), time.Date(2027, 2, 22, 0, 0, 0, 0, time.UTC)
	offers, err := c.Search(context.Background(), req)
	if err != nil || len(offers) == 0 {
		t.Fatalf("%d offers, %v", len(offers), err)
	}
	type kind struct {
		Type flights.PassengerType
		Age  int
	}
	var kinds []kind
	for _, p := range offers[0].Passengers {
		k := kind{Type: p.Type, Age: -1}
		if p.Age != nil {
			k.Age = *p.Age
		}
		kinds = append(kinds, k)
	}
	if want := []kind{{flights.PassengerAdult, -1}, {flights.PassengerChild, 5}, {flights.PassengerInfant, 1}}; !slices.Equal(kinds, want) {
		t.Errorf("passengers %+v, want %+v", kinds, want)
	}

	born := func(y int) time.Time { return time.Date(y, 6, 1, 0, 0, 0, 0, time.UTC) }
	p := flights.PassengerDetails{Title: "ms", FamilyName: "Traveler", Gender: "f", Email: "family@example.com", PhoneNumber: "+442080160508"}
	a, ch, in := p, p, p
	a.ID, a.GivenName, a.BornOn = adult, "Ann", born(1990)
	ch.ID, ch.GivenName, ch.BornOn, ch.Title = child, "Bea", born(2021), "miss"
	in.ID, in.GivenName, in.BornOn, in.Title, in.LapOf = infant, "Cat", born(2026), "miss", adult
	booking, err := flights.Book(context.Background(), c, flights.BookingRequest{
		OfferID: offerID, Passengers: []flights.PassengerDetails{a, ch, in},
		ExpectedAmount: "817.68", ExpectedCurrency: "USD",
	})
	if err != nil {
		t.Fatal(err)
	}
	if booking.BookingReference != "FAKE02" || len(booking.Passengers) != 3 {
		t.Errorf("booking %+v", booking)
	}
}
