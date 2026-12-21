package web

import (
	"testing"

	"duffel_demo/internal/flights"
)

func TestLabels(t *testing.T) {
	offer := draftOffer()
	draft := bookingDraft{Passengers: []passengerForm{{GivenName: "Ann", FamilyName: "Smith"}, {}}} // second not filled in
	booking := flights.Booking{Slices: offer.Slices, Passengers: []flights.BookedPassenger{
		{ID: "pas_b", GivenName: "Zoë", FamilyName: "Jones"}, // not in the offer's order
		{ID: "pas_a", GivenName: "Ann", FamilyName: "Smith"},
	}}
	tests := []struct {
		name string
		l    labels
		want string // for pas_a, pas_b and an ID that isn't there
	}{
		{"offer", offerLabels(offer), "Passenger 1, Passenger 2, unknown"},
		{"draft", draft.labels(offer), "Passenger 1 (Ann Smith), Passenger 2, unknown"},
		{"booking", bookingLabels(booking), "Ann Smith, Zoë Jones, unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.l.passenger("pas_a", "pas_b", "pas_x"); got != tt.want {
				t.Errorf("passengers %q, want %q", got, tt.want)
			}
			if got := tt.l.flight("seg_1", "seg_2"); got != "LHR → AMS (DM200), AMS → JFK (DM201)" {
				t.Errorf("flights %q", got)
			}
		})
	}
}
