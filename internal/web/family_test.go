package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"duffel_demo/internal/fake"
	"duffel_demo/internal/flights"
)

// familyOffer: two adults, a child searched for as 5 and an infant searched
// for as 1, flying out on 1 April 2027 and back on 8 April.
func familyOffer() flights.Offer {
	five, one := 5, 1
	o := draftOffer()
	o.Passengers = []flights.OfferPassenger{
		{ID: "pas_a", Type: flights.PassengerAdult},
		{ID: "pas_b", Type: flights.PassengerAdult},
		{ID: "pas_c", Type: flights.PassengerChild, Age: &five},
		{ID: "pas_i", Type: flights.PassengerInfant, Age: &one},
	}
	out := time.Date(2027, 4, 1, 8, 0, 0, 0, time.UTC)
	o.Slices = []flights.Slice{
		{Segments: []flights.Segment{{ID: "seg_1", DepartingAt: out}}},
		{Segments: []flights.Segment{{ID: "seg_2", DepartingAt: out.AddDate(0, 0, 7)}}},
	}
	return o
}

func TestCheckPassengersFamily(t *testing.T) {
	person := func(born, email, phone string) passengerForm {
		return passengerForm{Title: "ms", GivenName: "Test", FamilyName: "Traveler", BornOn: born, Gender: "f", Email: email, PhoneNumber: phone}
	}
	valid := func() bookingDraft {
		d := newDraft(familyOffer())
		d.Passengers[0] = person("1990-01-01", "ann@example.com", "+442080160508")
		d.Passengers[1] = person("1991-01-01", "bob@example.com", "+442080160509")
		d.Passengers[2] = person("2021-06-01", "", "") // 5 on 1 April 2027
		lap := d.Passengers[3].Lap
		d.Passengers[3] = person("2025-06-01", "", "") // 1 on 8 April 2027
		d.Passengers[3].Lap = lap
		return d
	}

	t.Run("valid", func(t *testing.T) {
		got, problems := valid().checkPassengers(familyOffer(), testToday)
		if problems != nil {
			t.Fatal(problems)
		}
		// The infant starts on the first adult's lap.
		if got[3].LapOf != "pas_a" {
			t.Errorf("lap: %q", got[3].LapOf)
		}
	})

	// The rules are tested with flights.CheckPassengers. This checks what the
	// customer is told.
	tests := []struct {
		name    string
		change  func(d *bookingDraft)
		problem string
	}{
		{"own email kept", func(d *bookingDraft) { d.Passengers[2].Email = "bea@example.com" }, ""},
		{"infant on the second adult's lap", func(d *bookingDraft) { d.Passengers[3].Lap = "1" }, ""},
		{"child turns 5 after the first flight", func(d *bookingDraft) { d.Passengers[2].BornOn = "2022-04-02" }, "Passenger 3: this date of birth makes them 4 on the day of the first flight, but you searched for a 5-year-old"},
		{"infant turns 2 before the flight home", func(d *bookingDraft) { d.Passengers[3].BornOn = "2025-04-05" }, "2 or over by the last flight"},
		{"adult who is 17", func(d *bookingDraft) { d.Passengers[1].BornOn = "2009-04-02" }, "18 or over"},
		{"two infants on one lap", func(d *bookingDraft) { d.Passengers = append(d.Passengers, d.Passengers[3]) }, "Passenger 5: Passenger 1 already has Passenger 4 on their lap"},
		{"infant on no lap", func(d *bookingDraft) { d.Passengers[3].Lap = "" }, "choose whose lap"},
		{"adult's own contact still needed", func(d *bookingDraft) { d.Passengers[0].Email = "" }, "Passenger 1: enter a valid email"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := valid()
			tt.change(&d)
			offer := familyOffer()
			if len(d.Passengers) > len(offer.Passengers) {
				second := offer.Passengers[3]
				second.ID = "pas_j"
				offer.Passengers = append(offer.Passengers, second)
			}
			_, problems := d.checkPassengers(offer, testToday)
			if tt.problem == "" {
				if problems != nil {
					t.Fatal(problems)
				}
				return
			}
			if !containsProblem(problems, tt.problem) {
				t.Errorf("problems %v do not mention %q", problems, tt.problem)
			}
		})
	}
}

// TestFamilyBooking books one adult, a child and an infant with the fake
// provider, from the search form to the confirmation.
func TestFamilyBooking(t *testing.T) {
	ts, _ := newTestSite(t)
	_, results := get(t, ts, "/search?origin=LHR&destination=JFK&departure_date=2027-04-01&return_date=2027-04-08&adults=1&child_age_1=5&child_age_2=0&cabin=economy")
	if !strings.Contains(results, "1 adult, 1 child, 1 infant") {
		t.Fatal("results don't say who's travelling")
	}
	_, page := get(t, ts, "/offers/"+allOffers.FindStringSubmatch(results)[1])
	for _, want := range []string{
		"Flights", "for 1 adult, 1 child, 1 infant",
		"Passenger 2 (child, 5)", "Passenger 3 (infant)",
		`<select name="p2_lap" required>`, `placeholder="Same as Passenger 1"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("offer page lacks %q", want)
		}
	}
	if strings.Contains(page, `name="p0_lap"`) || strings.Contains(page, `name="p1_lap"`) {
		t.Error("only infants choose a lap")
	}

	form := bookingForm(t, page, 3)
	form.Set("p1_born_on", "2021-06-01")
	form.Set("p2_born_on", "2026-01-01")
	for _, p := range []string{"p1_", "p2_"} {
		form.Del(p + "email")
		form.Del(p + "phone_number")
	}
	form.Set("p2_lap", "0")
	form.Set("action", "seats")
	resp, seats := postForm(t, ts, form)
	if resp.StatusCode != http.StatusOK || !strings.Contains(seats, "<h1>Choose seats</h1>") {
		t.Fatalf("seat page: status %d", resp.StatusCode)
	}
	if !strings.Contains(seats, "Seat for Passenger 2") || strings.Contains(seats, "Seat for Passenger 3") {
		t.Error("the child should have a seat picker and the infant, on a lap, none")
	}

	resp, done := postForm(t, ts, seatForm(seats, "book", nil))
	if resp.StatusCode != http.StatusOK || !strings.Contains(done, "Booking confirmed") {
		t.Fatalf("book: status %d", resp.StatusCode)
	}
}

// seatedInfants is the fake, except that every airline gives a baby their
// own seat at a child fare.
type seatedInfants struct{ flights.Provider }

func (p seatedInfants) Search(ctx context.Context, req flights.SearchRequest) ([]flights.Offer, error) {
	offers, err := p.Provider.Search(ctx, req)
	for _, o := range offers {
		for i := range o.Passengers {
			if o.Passengers[i].Type == flights.PassengerInfant {
				o.Passengers[i].Type = flights.PassengerChild
			}
		}
	}
	return offers, err
}

func TestSeatedInfantOffersHidden(t *testing.T) {
	now := func() time.Time { return testToday.Add(12 * time.Hour) }
	site, err := New(seatedInfants{fake.New(now)}, slog.New(slog.NewTextHandler(io.Discard, nil)), now, true)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(site.Handler())
	t.Cleanup(ts.Close)
	_, results := get(t, ts, "/search?origin=LHR&destination=JFK&departure_date=2027-04-01&adults=1&child_age_1=0&cabin=economy")
	if allOffers.MatchString(results) || !strings.Contains(results, "would give the baby their own seat") {
		t.Error("offers giving a baby their own seat should be hidden, with the reason")
	}
}
