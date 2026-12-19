package web

import (
	"strings"
	"testing"
	"time"
)

var testToday = time.Date(2027, 3, 10, 0, 0, 0, 0, time.UTC)

func TestParseSearch(t *testing.T) {
	ok := searchForm{Origin: "LHR", Destination: "JFK", DepartureDate: "2027-03-10", Adults: "1", Cabin: "economy"}
	with := func(change func(*searchForm)) searchForm {
		f := ok
		change(&f)
		return f
	}

	tests := []struct {
		name    string
		form    searchForm
		problem string // substring of the expected problem; empty means valid
	}{
		{"valid one way, today", ok, ""},
		{"valid round trip same day", with(func(f *searchForm) { f.ReturnDate = "2027-03-10" }), ""},
		{"nine adults", with(func(f *searchForm) { f.Adults = "9" }), ""},
		{"first cabin", with(func(f *searchForm) { f.Cabin = "first" }), ""},
		{"premium economy", with(func(f *searchForm) { f.Cabin = "premium_economy" }), ""},
		{"origin too short", with(func(f *searchForm) { f.Origin = "LH" }), "From must be"},
		{"origin with digit", with(func(f *searchForm) { f.Origin = "LH1" }), "From must be"},
		{"destination too long", with(func(f *searchForm) { f.Destination = "JFKX" }), "To must be"},
		{"same airports", with(func(f *searchForm) { f.Destination = "LHR" }), "must be different"},
		{"bad date", with(func(f *searchForm) { f.DepartureDate = "2027-02-30" }), "real date"},
		{"wrong date format", with(func(f *searchForm) { f.DepartureDate = "10/03/2027" }), "real date"},
		{"past departure", with(func(f *searchForm) { f.DepartureDate = "2027-03-09" }), "in the past"},
		{"return before departure", with(func(f *searchForm) { f.DepartureDate = "2027-03-12"; f.ReturnDate = "2027-03-11" }), "before the departure"},
		{"past return", with(func(f *searchForm) { f.ReturnDate = "2027-01-01" }), "Return date can't be in the past"},
		{"zero adults", with(func(f *searchForm) { f.Adults = "0" }), "1 to 9"},
		{"ten adults", with(func(f *searchForm) { f.Adults = "10" }), "1 to 9"},
		{"adults not a number", with(func(f *searchForm) { f.Adults = "two" }), "1 to 9"},
		{"unknown cabin", with(func(f *searchForm) { f.Cabin = "luxury" }), "cabin"},
		{"AM departure", with(func(f *searchForm) { f.DepartureTime = "am" }), ""},
		{"PM return", with(func(f *searchForm) { f.ReturnDate = "2027-03-12"; f.ReturnTime = "pm" }), ""},
		{"unknown time", with(func(f *searchForm) { f.DepartureTime = "noon" }), "departure time from the list"},
		{"return time without return date", with(func(f *searchForm) { f.ReturnTime = "pm" }), "needs a return date"},
		{"empty cabin", with(func(f *searchForm) { f.Cabin = "" }), "cabin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, problems := parseSearch(tt.form, testToday)
			if tt.problem == "" {
				if problems != nil {
					t.Fatalf("unexpected problems: %v", problems)
				}
				if req.Origin != tt.form.Origin || req.Adults == 0 || req.DepartureDate.IsZero() {
					t.Fatalf("request not filled in: %+v", req)
				}
				return
			}
			if !containsProblem(problems, tt.problem) {
				t.Fatalf("problems %v do not mention %q", problems, tt.problem)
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

func TestValidOfferID(t *testing.T) {
	tests := []struct {
		id   string
		want bool
	}{
		{"off_fake0123abcd", true},
		{"off_0000A3vVmQ4hTOcCYqZDuS", true},
		{"", false},
		{"off_", false},
		{"ord_123", false},
		{"off_../../x", false},
		{"off_abc?x=1", false},
		{"off_" + strings.Repeat("a", 65), false},
	}
	for _, tt := range tests {
		if got := validOfferID(tt.id); got != tt.want {
			t.Errorf("validOfferID(%q) = %v, want %v", tt.id, got, tt.want)
		}
	}
}

func containsProblem(problems []string, substr string) bool {
	for _, p := range problems {
		if strings.Contains(p, substr) {
			return true
		}
	}
	return false
}
