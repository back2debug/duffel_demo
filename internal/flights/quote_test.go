package flights

import (
	"errors"
	"testing"
)

func bagOffer() Offer {
	return Offer{
		ID: "off_1", TotalAmount: "454.40", TotalCurrency: "USD",
		Bags: []BagOption{
			{ID: "ase_a", Amount: "20.00", Currency: "USD", MaxQuantity: 1},
			{ID: "ase_b", Amount: "35.5", Currency: "USD", MaxQuantity: 3},
			{ID: "ase_c", Amount: "0.105", Currency: "USD", MaxQuantity: 2},
			{ID: "ase_gbp", Amount: "15.00", Currency: "GBP", MaxQuantity: 1},
		},
	}
}

// testSeatMap has 1A free for both passengers, 1B taken, 1C free for pas_a
// only, and 1D priced in another currency.
func testSeatMap() SeatMap {
	seat := func(d string, services ...SeatService) SeatElement {
		return SeatElement{Type: "seat", Designator: d, Services: services}
	}
	forA := SeatService{ID: "ase_1a", PassengerID: "pas_a", Amount: "20.00", Currency: "USD"}
	forB := SeatService{ID: "ase_1b", PassengerID: "pas_b", Amount: "20.00", Currency: "USD"}
	onlyA := SeatService{ID: "ase_2a", PassengerID: "pas_a", Amount: "0.00", Currency: "USD"}
	gbp := SeatService{ID: "ase_3a", PassengerID: "pas_a", Amount: "9.00", Currency: "GBP"}
	return SeatMap{SegmentID: "seg_1", Cabins: []SeatCabin{{Rows: []SeatRow{{Sections: []SeatSection{
		{Elements: []SeatElement{seat("1A", forA, forB), seat("1B"), {Type: "lavatory"}}},
		{Elements: []SeatElement{seat("1C", onlyA), seat("1D", gbp)}},
	}}}}}}
}

func mustQuote(t *testing.T, bags []BagSelection, seats []SeatChoice) Quote {
	t.Helper()
	q, err := NewQuote(bagOffer(), []SeatMap{testSeatMap()}, bags, seats)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestQuoteBags(t *testing.T) {
	tests := []struct {
		name     string
		bags     []BagSelection
		lines    []string // amount of each accepted bag
		total    string
		rejected []error
	}{
		{"none", nil, nil, "454.40", nil},
		{"one", []BagSelection{{"ase_a", 1}}, []string{"20.00"}, "474.40", nil},
		{"two kinds, quantity three", []BagSelection{{"ase_a", 1}, {"ase_b", 3}}, []string{"20.00", "106.5"}, "580.90", nil},
		// Floats would drift here.
		{"three decimals", []BagSelection{{"ase_c", 2}}, []string{"0.210"}, "454.610", nil},
		{"over the maximum", []BagSelection{{"ase_a", 2}}, nil, "454.40", []error{ErrBagUnavailable}},
		{"zero", []BagSelection{{"ase_b", 0}}, nil, "454.40", []error{ErrBagUnavailable}},
		{"negative", []BagSelection{{"ase_b", -1}}, nil, "454.40", []error{ErrBagUnavailable}},
		{"not on the offer", []BagSelection{{"ase_x", 1}}, nil, "454.40", []error{ErrBagUnavailable}},
		{"chosen twice", []BagSelection{{"ase_b", 1}, {"ase_b", 1}}, []string{"35.5"}, "489.90", []error{ErrBagUnavailable}},
		{"other currency, next to a good one", []BagSelection{{"ase_gbp", 1}, {"ase_a", 1}}, []string{"20.00"}, "474.40", []error{ErrCurrencyMismatch}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := mustQuote(t, tt.bags, nil)
			if q.Total != tt.total || q.Currency != "USD" {
				t.Errorf("total %s %s, want USD %s", q.Currency, q.Total, tt.total)
			}
			if len(q.Bags) != len(tt.lines) || len(q.RejectedBags) != len(tt.rejected) {
				t.Fatalf("bags %+v, rejected %+v", q.Bags, q.RejectedBags)
			}
			for i, want := range tt.lines {
				if q.Bags[i].Amount != want {
					t.Errorf("line %d = %s, want %s", i, q.Bags[i].Amount, want)
				}
			}
			for i, want := range tt.rejected {
				if q.RejectedBags[i].Reason != want {
					t.Errorf("reason %d = %v, want %v", i, q.RejectedBags[i].Reason, want)
				}
			}
		})
	}
}

func TestQuoteSeats(t *testing.T) {
	a := func(d string) SeatChoice { return SeatChoice{"pas_a", "seg_1", d} }
	b := func(d string) SeatChoice { return SeatChoice{"pas_b", "seg_1", d} }
	tests := []struct {
		name     string
		seats    []SeatChoice
		services []string // of each accepted seat
		total    string
		rejected []error
		conflict string // ConflictWith of the first rejected seat
	}{
		{"own service, not the other passenger's", []SeatChoice{b("1A")}, []string{"ase_1b"}, "474.40", nil, ""},
		{"two passengers", []SeatChoice{a("1C"), b("1A")}, []string{"ase_2a", "ase_1b"}, "474.40", nil, ""},
		{"taken", []SeatChoice{a("1B")}, nil, "454.40", []error{ErrSeatUnavailable}, ""},
		{"not offered to this passenger", []SeatChoice{b("1C")}, nil, "454.40", []error{ErrSeatUnavailable}, ""},
		{"not on the map", []SeatChoice{a("9Z")}, nil, "454.40", []error{ErrSeatUnavailable}, ""},
		{"flight without a map", []SeatChoice{{"pas_a", "seg_2", "1A"}}, nil, "454.40", []error{ErrSeatUnavailable}, ""},
		{"same seat: first keeps it", []SeatChoice{a("1A"), b("1A")}, []string{"ase_1a"}, "474.40", []error{ErrSeatConflict}, "pas_a"},
		{"two seats for one passenger", []SeatChoice{a("1A"), a("1C")}, []string{"ase_1a"}, "474.40", []error{ErrSeatConflict}, "pas_a"},
		{"a rejected seat blocks nobody", []SeatChoice{a("1D"), a("1C")}, []string{"ase_2a"}, "454.40", []error{ErrCurrencyMismatch}, ""},
		{"every problem listed", []SeatChoice{a("1D"), b("1B")}, nil, "454.40", []error{ErrCurrencyMismatch, ErrSeatUnavailable}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := mustQuote(t, nil, tt.seats)
			if q.Total != tt.total {
				t.Errorf("total %s, want %s", q.Total, tt.total)
			}
			if len(q.Seats) != len(tt.services) || len(q.RejectedSeats) != len(tt.rejected) {
				t.Fatalf("seats %+v, rejected %+v", q.Seats, q.RejectedSeats)
			}
			for i, want := range tt.services {
				if q.Seats[i].Service.ID != want {
					t.Errorf("service %d = %s, want %s", i, q.Seats[i].Service.ID, want)
				}
			}
			for i, want := range tt.rejected {
				if q.RejectedSeats[i].Reason != want {
					t.Errorf("reason %d = %v, want %v", i, q.RejectedSeats[i].Reason, want)
				}
			}
			if len(tt.rejected) > 0 && q.RejectedSeats[0].ConflictWith != tt.conflict {
				t.Errorf("conflict with %q, want %q", q.RejectedSeats[0].ConflictWith, tt.conflict)
			}
		})
	}
}

// A bad bag doesn't cost the customer their seat, and Rejected reports
// every reason.
func TestQuoteMixed(t *testing.T) {
	q := mustQuote(t, []BagSelection{{"ase_gbp", 1}, {"ase_a", 1}}, []SeatChoice{{"pas_a", "seg_1", "1A"}, {"pas_b", "seg_1", "1B"}})
	if len(q.Bags) != 1 || len(q.Seats) != 1 || q.Total != "494.40" {
		t.Errorf("quote = %+v", q)
	}
	if err := q.Rejected(); !errors.Is(err, ErrCurrencyMismatch) || !errors.Is(err, ErrSeatUnavailable) {
		t.Errorf("Rejected = %v", err)
	}
	if err := mustQuote(t, []BagSelection{{"ase_a", 1}}, nil).Rejected(); err != nil {
		t.Errorf("Rejected = %v with nothing rejected", err)
	}
}

func TestQuoteUnreadableOfferPrice(t *testing.T) {
	if _, err := NewQuote(Offer{TotalAmount: "free", TotalCurrency: "USD"}, nil, nil, nil); err == nil {
		t.Error("no error")
	}
}

func TestQuoteMatches(t *testing.T) {
	q := mustQuote(t, []BagSelection{{"ase_a", 1}}, nil) // 474.40
	tests := []struct {
		amount, currency string
		want             bool
	}{
		{"474.40", "USD", true},
		{"474.4", "USD", true},
		{"474.41", "USD", false},
		{"454.40", "USD", false}, // the price without the bag
		{"474.40", "GBP", false},
		{"", "USD", false},
		{"abc", "USD", false},
	}
	for _, tt := range tests {
		if got := q.Matches(tt.amount, tt.currency); got != tt.want {
			t.Errorf("Matches(%q, %q) = %v", tt.amount, tt.currency, got)
		}
	}
}
