package web

import (
	"strconv"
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
		{"child and infant", with(func(f *searchForm) { f.Ages = [maxChildren]string{"5", "0"} }), ""},
		{"no adult with a child", with(func(f *searchForm) { f.Adults = "0"; f.Ages[0] = "5" }), "1 to 9"},
		{"more infants than adults", with(func(f *searchForm) { f.Ages = [maxChildren]string{"0", "1"} }), "more infants than adults"},
		{"ten travellers", with(func(f *searchForm) { f.Adults = "6"; f.Ages = [maxChildren]string{"2", "3", "4", "5"} }), "At most 9"},
		{"age not on the list", with(func(f *searchForm) { f.Ages[0] = "18" }), "Choose each child's age"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, problems := parseSearch(tt.form, testToday)
			if tt.problem == "" {
				if problems != nil {
					t.Fatalf("unexpected problems: %v", problems)
				}
				ret := ""
				if !req.ReturnDate.IsZero() {
					ret = req.ReturnDate.Format(dateLayout)
				}
				got := searchForm{
					Origin: req.Origin, Destination: req.Destination, DepartureDate: req.DepartureDate.Format(dateLayout), ReturnDate: ret,
					Adults: strconv.Itoa(req.Adults), Cabin: string(req.Cabin), DepartureTime: req.DepartureTime.Name, ReturnTime: req.ReturnTime.Name,
				}
				for i, age := range req.Ages {
					got.Ages[i] = strconv.Itoa(age)
				}
				if got != tt.form {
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
