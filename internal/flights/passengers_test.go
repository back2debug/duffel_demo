package flights

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// family is two adults, a child of 5 and two infants of 1, flying out on
// 1 April 2027 and back on 8 April, with details that break no rule.
func family() (Offer, []PassengerDetails) {
	five, one := 5, 1
	offer := Offer{
		ID: "off_1", TotalAmount: "100.00", TotalCurrency: "USD",
		Passengers: []OfferPassenger{
			{ID: "pas_a", Type: PassengerAdult},
			{ID: "pas_b", Type: PassengerAdult},
			{ID: "pas_c", Type: PassengerChild, Age: &five},
			{ID: "pas_i", Type: PassengerInfant, Age: &one},
			{ID: "pas_j", Type: PassengerInfant, Age: &one},
		},
		Slices: []Slice{
			{Segments: []Segment{{ID: "seg_1", DepartingAt: day(2027, 4, 1)}}},
			{Segments: []Segment{{ID: "seg_2", DepartingAt: day(2027, 4, 8)}}},
		},
	}
	return offer, []PassengerDetails{
		{ID: "pas_a", BornOn: day(1990, 1, 1), Email: "ann@example.com", PhoneNumber: "+442080160508"},
		{ID: "pas_b", BornOn: day(1991, 1, 1), Email: "bob@example.com", PhoneNumber: "+442080160509"},
		{ID: "pas_c", BornOn: day(2021, 6, 1)},
		{ID: "pas_i", BornOn: day(2025, 6, 1), LapOf: "pas_a"},
		{ID: "pas_j", BornOn: day(2025, 6, 1), LapOf: "pas_b"},
	}
}

func TestCheckPassengers(t *testing.T) {
	tests := []struct {
		name   string
		change func(p []PassengerDetails)
		want   []PassengerProblem
	}{
		{"all fine", func([]PassengerDetails) {}, nil},
		{"adult turns 18 on the first flight", func(p []PassengerDetails) { p[1].BornOn = day(2009, 4, 1) }, nil},
		{"adult turns 18 the day after", func(p []PassengerDetails) { p[1].BornOn = day(2009, 4, 2) }, []PassengerProblem{{Passenger: 1, Reason: ErrNotAdult}}},
		{"child turns 5 on the first flight", func(p []PassengerDetails) { p[2].BornOn = day(2022, 4, 1) }, nil},
		{"child turns 5 the day after", func(p []PassengerDetails) { p[2].BornOn = day(2022, 4, 2) }, []PassengerProblem{{Passenger: 2, Reason: ErrWrongAge, Age: 4}}},
		{"child older than searched", func(p []PassengerDetails) { p[2].BornOn = day(2020, 6, 1) }, []PassengerProblem{{Passenger: 2, Reason: ErrWrongAge, Age: 6}}},
		{"infant turns 2 the day after the last flight", func(p []PassengerDetails) { p[3].BornOn = day(2025, 4, 9) }, nil},
		{"infant turns 2 on the last flight", func(p []PassengerDetails) { p[3].BornOn = day(2025, 4, 8) }, []PassengerProblem{{Passenger: 3, Reason: ErrNotInfant}}},
		{"no date of birth", func(p []PassengerDetails) { p[0].BornOn = time.Time{} }, []PassengerProblem{{Passenger: 0, Reason: ErrNoBirthDate}}},
		{"adult without a phone", func(p []PassengerDetails) { p[1].PhoneNumber = "" }, []PassengerProblem{{Passenger: 1, Reason: ErrNoContact}}},
		{"infant on no lap", func(p []PassengerDetails) { p[3].LapOf = "" }, []PassengerProblem{{Passenger: 3, Reason: ErrNoLap}}},
		{"infant on a child's lap", func(p []PassengerDetails) { p[3].LapOf = "pas_c" }, []PassengerProblem{{Passenger: 3, Reason: ErrNoLap}}},
		{"two infants on one lap", func(p []PassengerDetails) { p[4].LapOf = "pas_a" }, []PassengerProblem{{Passenger: 4, Reason: ErrLapTaken, Adult: 0, Infant: 3}}},
		{"every problem is listed", func(p []PassengerDetails) { p[0].BornOn, p[3].LapOf = day(2024, 1, 1), "" },
			[]PassengerProblem{{Passenger: 0, Reason: ErrNotAdult}, {Passenger: 3, Reason: ErrNoLap}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			offer, passengers := family()
			tt.change(passengers)
			if got := CheckPassengers(offer, passengers); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// Book applies the same rules, and fills in missing contact details.
func TestBookFamily(t *testing.T) {
	offer, passengers := family()
	passengers[2].Email = "bea@example.com"
	p := &memProvider{offer: offer}
	req := BookingRequest{OfferID: "off_1", Passengers: passengers, ExpectedAmount: "100.00", ExpectedCurrency: "USD"}
	if _, err := Book(context.Background(), p, req); err != nil {
		t.Fatal(err)
	}
	got := p.orders[0].Passengers
	if got[2].Email != "bea@example.com" || got[2].PhoneNumber != "+442080160508" || got[3].Email != "ann@example.com" {
		t.Errorf("contacts: %+v", got)
	}
	if passengers[3].Email != "" {
		t.Error("Book changed the caller's passengers")
	}

	passengers[0].BornOn = day(2024, 1, 1)
	if _, err := Book(context.Background(), p, req); !errors.Is(err, ErrNotAdult) || len(p.orders) != 1 {
		t.Errorf("under-age adult: err %v, %d orders", err, len(p.orders))
	}
}

// The app only books infants on a lap, so it must not order an offer that
// gives one their own seat.
func TestBookRefusesSeatedInfant(t *testing.T) {
	offer, passengers := family()
	offer.Passengers[3].Type = PassengerChild
	p := &memProvider{offer: offer}
	req := BookingRequest{OfferID: "off_1", Passengers: passengers, ExpectedAmount: "100.00", ExpectedCurrency: "USD"}
	if _, err := Book(context.Background(), p, req); err == nil || len(p.orders) != 0 {
		t.Errorf("err %v, %d orders", err, len(p.orders))
	}
}

func TestQuoteRejectsInfantSeat(t *testing.T) {
	offer := bagOffer()
	zero := 0
	offer.Passengers = []OfferPassenger{{ID: "pas_a", Type: PassengerInfant, Age: &zero}}
	q, err := NewQuote(offer, []SeatMap{testSeatMap()}, nil, []SeatChoice{{"pas_a", "seg_1", "1A"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Seats) != 0 || !errors.Is(q.Rejected(), ErrSeatUnavailable) || q.Total != "454.40" {
		t.Errorf("quote %+v", q)
	}
}
