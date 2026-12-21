package web

import (
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"duffel_demo/internal/flights"
)

// draftOffer has two passengers, one bag option and two flights.
func draftOffer() flights.Offer {
	return flights.Offer{
		ID: "off_1", TotalAmount: "100.00", TotalCurrency: "USD",
		Passengers: []flights.OfferPassenger{{ID: "pas_a"}, {ID: "pas_b"}},
		Bags:       []flights.BagOption{{ID: "ase_a", MaxQuantity: 2}},
		Slices: []flights.Slice{{Segments: []flights.Segment{
			{ID: "seg_1", Origin: "LHR", Destination: "AMS", FlightNumber: "DM200"},
			{ID: "seg_2", Origin: "AMS", Destination: "JFK", FlightNumber: "DM201"},
		}}},
	}
}

func fullDraft() bookingDraft {
	return bookingDraft{
		Passengers: []passengerForm{
			{"ms", "Ann", "O'Neil", "1990-01-01", "f", "ann@example.com", "+442080160508"},
			{"mr", "Zoë", "Smith", "1991-02-02", "m", "zoe@example.com", "+442080160509"},
		},
		Bags: []flights.BagSelection{{ID: "ase_a", Quantity: 2}},
		Seats: []flights.SeatChoice{
			{PassengerID: "pas_a", SegmentID: "seg_1", Designator: "1A"},
			{PassengerID: "pas_b", SegmentID: "seg_1", Designator: "1C"},
			{PassengerID: "pas_a", SegmentID: "seg_2", Designator: "9F"},
		},
	}
}

// submit reads the two pages' hidden fields back, as one form.
func submit(t *testing.T, d bookingDraft, change func(url.Values)) draftForm {
	t.Helper()
	v := url.Values{"action": {"book"}}
	for _, fields := range [][]hiddenField{
		d.passengerPageFields(draftOffer(), "tok", "140.00"), d.seatPageFields(draftOffer(), "tok", "140.00"),
	} {
		for _, f := range fields {
			v.Set(f.Name, f.Value)
		}
	}
	if change != nil {
		change(v)
	}
	f, problem := readDraftForm(v)
	if problem != "" {
		t.Fatal(problem)
	}
	return f
}

// Between them the two pages carry the whole draft, so nothing the customer
// entered is lost moving from one to the other.
func TestDraftRoundTrip(t *testing.T) {
	want := fullDraft()
	for i, p := range want.Passengers {
		if v := reflect.ValueOf(p); v.NumField() != len(passengerInputs) {
			t.Fatalf("passengerForm has %d fields, passengerInputs %d", v.NumField(), len(passengerInputs))
		} else {
			for j := range v.NumField() {
				if v.Field(j).String() == "" {
					t.Fatalf("passenger %d: fill in every field, or this test proves nothing", i)
				}
			}
		}
	}

	f := submit(t, want, nil)
	if f.OfferID != "off_1" || f.Token != "tok" || f.Step != stepBook || f.ShownAmount != "140.00" || f.ShownCurrency != "USD" {
		t.Errorf("form = %+v", f)
	}
	got, problems := f.draft(draftOffer())
	if len(problems) != 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("problems %v\n got %+v\nwant %+v", problems, got, want)
	}
}

func TestUnknownStepRefused(t *testing.T) {
	for _, action := range []string{"", "BOOK", "pay"} {
		_, problem := readDraftForm(url.Values{"offer_id": {"off_1"}, "action": {action}})
		if !strings.Contains(problem, "nothing was booked") {
			t.Errorf("action %q: problem %q", action, problem)
		}
	}
}

func TestDraftIgnoresFieldsNotOnTheOffer(t *testing.T) {
	want := fullDraft()
	f := submit(t, want, func(v url.Values) {
		v.Set("bag_ase_injected", "5")
		v.Set("seat_seg_injected_p0", "1A")
		v.Set("seat_seg_1_p2", "2A") // no third passenger
		v.Set("p2_given_name", "Extra")
	})
	if got, problems := f.draft(draftOffer()); len(problems) != 0 || !reflect.DeepEqual(got, want) {
		t.Errorf("problems %v, draft %+v", problems, got)
	}
}

func TestDraftBadBagQuantity(t *testing.T) {
	for _, bad := range []string{"-1", "3", "x", "1.5"} {
		f := submit(t, fullDraft(), func(v url.Values) { v.Set("bag_ase_a", bad) })
		if d, problems := f.draft(draftOffer()); len(problems) != 1 || len(d.Bags) != 0 {
			t.Errorf("quantity %q: problems %v, bags %+v", bad, problems, d.Bags)
		}
	}
}

func TestCheckSeats(t *testing.T) {
	seat := func(d string, passengers ...string) flights.SeatElement {
		e := flights.SeatElement{Type: "seat", Designator: d}
		for _, p := range passengers {
			e.Services = append(e.Services, flights.SeatService{PassengerID: p})
		}
		return e
	}
	// Only the first flight has a map. 1B is taken.
	maps := []flights.SeatMap{{SegmentID: "seg_1", Cabins: []flights.SeatCabin{{Rows: []flights.SeatRow{{Sections: []flights.SeatSection{
		{Elements: []flights.SeatElement{seat("1A", "pas_a", "pas_b"), seat("1B"), seat("1C", "pas_a", "pas_b")}},
	}}}}}}}
	a := func(seg, d string) flights.SeatChoice {
		return flights.SeatChoice{PassengerID: "pas_a", SegmentID: seg, Designator: d}
	}
	b := func(seg, d string) flights.SeatChoice {
		return flights.SeatChoice{PassengerID: "pas_b", SegmentID: seg, Designator: d}
	}

	tests := []struct {
		name     string
		seats    []flights.SeatChoice
		mapsDown bool
		kept     int
		problems []string // substrings, one per problem
	}{
		{"both free", []flights.SeatChoice{a("seg_1", "1A"), b("seg_1", "1C")}, false, 2, nil},
		{"one taken, one free", []flights.SeatChoice{a("seg_1", "1B"), b("seg_1", "1C")}, false, 1,
			[]string{"LHR → AMS (DM200): seat 1B isn't available for Passenger 1 (Ann O'Neil)."}},
		{"shared", []flights.SeatChoice{a("seg_1", "1A"), b("seg_1", "1A")}, false, 1,
			[]string{"Passenger 1 (Ann O'Neil) and Passenger 2 (Zoë Smith) can't both have seat 1A."}},
		{"every problem reported", []flights.SeatChoice{a("seg_1", "<b>"), b("seg_1", "1B")}, false, 0,
			[]string{"choose a seat from the map for Passenger 1", "seat 1B isn't available for Passenger 2"}},
		{"flight without a map", []flights.SeatChoice{a("seg_2", "1A")}, false, 0,
			[]string{"AMS → JFK (DM201): seat 1A isn't available"}},
		{"maps down", []flights.SeatChoice{a("seg_1", "1A"), b("seg_1", "1C")}, true, 0, []string{"Your seats couldn't be checked"}},
		{"maps down, no seats chosen", nil, true, 0, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := fullDraft()
			d.Seats = tt.seats
			kept, problems := d.checkSeats(draftOffer(), maps, tt.mapsDown)
			if len(kept) != tt.kept || len(problems) != len(tt.problems) {
				t.Fatalf("kept %+v, problems %q", kept, problems)
			}
			for i, want := range tt.problems {
				if !strings.Contains(problems[i], want) {
					t.Errorf("problem %q lacks %q", problems[i], want)
				}
			}
		})
	}
}

func TestParsePassenger(t *testing.T) {
	travel := time.Date(2027, 4, 1, 8, 15, 0, 0, time.UTC)
	ok := passengerForm{
		Title: "ms", GivenName: "Test", FamilyName: "Traveler", BornOn: "1990-01-01",
		Gender: "f", Email: "test@example.com", PhoneNumber: "+442080160508",
	}
	with := func(change func(*passengerForm)) passengerForm {
		f := ok
		change(&f)
		return f
	}

	tests := []struct {
		name    string
		form    passengerForm
		problem string
	}{
		{"valid", ok, ""},
		{"hyphen and apostrophe", with(func(f *passengerForm) { f.FamilyName = "O'Neil-Smith" }), ""},
		{"accented letters", with(func(f *passengerForm) { f.GivenName = "Zoë" }), ""},
		{"turns 18 on travel day", with(func(f *passengerForm) { f.BornOn = "2009-04-01" }), ""},
		{"missing title", with(func(f *passengerForm) { f.Title = "" }), "title"},
		{"unknown title", with(func(f *passengerForm) { f.Title = "sir" }), "title"},
		{"empty given name", with(func(f *passengerForm) { f.GivenName = "" }), "given name"},
		{"digits in name", with(func(f *passengerForm) { f.FamilyName = "Smith2" }), "family name"},
		{"markup in name", with(func(f *passengerForm) { f.GivenName = "<b>x</b>" }), "given name"},
		{"name too long", with(func(f *passengerForm) { f.GivenName = strings.Repeat("a", 21) }), "given name"},
		{"bad birth date", with(func(f *passengerForm) { f.BornOn = "1990-13-01" }), "real date"},
		{"future birth date", with(func(f *passengerForm) { f.BornOn = "2030-01-01" }), "in the past"},
		{"under 18 on travel day", with(func(f *passengerForm) { f.BornOn = "2009-04-02" }), "18 or over"},
		{"bad gender", with(func(f *passengerForm) { f.Gender = "x" }), "gender"},
		{"bad email", with(func(f *passengerForm) { f.Email = "not-an-email" }), "email"},
		{"email with display name", with(func(f *passengerForm) { f.Email = "Bob <bob@example.com>" }), "email"},
		{"phone without plus", with(func(f *passengerForm) { f.PhoneNumber = "02080160508" }), "phone"},
		{"phone too short", with(func(f *passengerForm) { f.PhoneNumber = "+44123" }), "phone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, problems := parsePassenger(tt.form, "Passenger 1", testToday, travel)
			if tt.problem == "" {
				if problems != nil {
					t.Fatalf("unexpected problems: %v", problems)
				}
				if p.GivenName != tt.form.GivenName || p.BornOn.IsZero() {
					t.Fatalf("passenger not filled in: %+v", p)
				}
				return
			}
			if !containsProblem(problems, tt.problem) {
				t.Fatalf("problems %v do not mention %q", problems, tt.problem)
			}
		})
	}
}
