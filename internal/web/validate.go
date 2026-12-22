package web

import (
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"duffel_demo/internal/flights"
)

const dateLayout = "2006-01-02"

var (
	iataPattern     = regexp.MustCompile(`^[A-Z]{3}$`)
	offerIDPattern  = regexp.MustCompile(`^off_[A-Za-z0-9]{1,64}$`)
	phonePattern    = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)
	amountPattern   = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,4})?$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
	detailPattern   = regexp.MustCompile(`^[A-Za-z0-9_\-]{1,100}$`)
	// Letters from any script, plus spaces, hyphens and apostrophes inside.
	namePattern = regexp.MustCompile(`^\p{L}+(?:[ '\-]\p{L}+)*$`)
)

// option is a value and label for a <select> or radio group.
type option struct{ Value, Label string }

func titleOptions() []option {
	return []option{{"mr", "Mr"}, {"ms", "Ms"}, {"mrs", "Mrs"}, {"miss", "Miss"}, {"dr", "Dr"}}
}

func genderOptions() []option {
	return []option{{"f", "Female"}, {"m", "Male"}}
}

func isOption(opts []option, v string) bool {
	for _, o := range opts {
		if o.Value == v {
			return true
		}
	}
	return false
}

// searchForm holds the raw search inputs, so the form can be shown again
// with what the user typed.
type searchForm struct {
	Origin, Destination, DepartureDate, ReturnDate, Adults, Cabin string
	DepartureTime, ReturnTime                                     string              // a TimeWindow name, or "" for any time
	Ages                                                          [maxChildren]string // "" for none, else 0 to 17
}

// maxChildren is how many children and infants one search can have: the
// search form has one age list for each.
const maxChildren = 4

func ageField(i int) string { return fmt.Sprintf("child_age_%d", i+1) }

func searchFormFrom(q url.Values) searchForm {
	return searchForm{
		Origin:        strings.ToUpper(strings.TrimSpace(q.Get("origin"))),
		Destination:   strings.ToUpper(strings.TrimSpace(q.Get("destination"))),
		DepartureDate: strings.TrimSpace(q.Get("departure_date")),
		ReturnDate:    strings.TrimSpace(q.Get("return_date")),
		Adults:        strings.TrimSpace(q.Get("adults")),
		Cabin:         strings.TrimSpace(q.Get("cabin")),
		DepartureTime: strings.TrimSpace(q.Get("departure_time")),
		ReturnTime:    strings.TrimSpace(q.Get("return_time")),
		Ages:          ages(q),
	}
}

func ages(q url.Values) (out [maxChildren]string) {
	for i := range out {
		out[i] = strings.TrimSpace(q.Get(ageField(i)))
	}
	return out
}

// parseSearch validates the form. today is the current date at midnight UTC.
// It returns every problem found, not just the first.
func parseSearch(f searchForm, today time.Time) (flights.SearchRequest, []string) {
	var req flights.SearchRequest
	var problems []string

	if iataPattern.MatchString(f.Origin) {
		req.Origin = f.Origin
	} else {
		problems = append(problems, "From must be a three-letter airport code, such as LHR.")
	}
	if iataPattern.MatchString(f.Destination) {
		req.Destination = f.Destination
	} else {
		problems = append(problems, "To must be a three-letter airport code, such as JFK.")
	}
	if req.Origin != "" && req.Origin == req.Destination {
		problems = append(problems, "From and To must be different airports.")
	}

	dep, err := time.Parse(dateLayout, f.DepartureDate)
	switch {
	case err != nil:
		problems = append(problems, "Departure date must be a real date.")
	case dep.Before(today):
		problems = append(problems, "Departure date can't be in the past.")
	default:
		req.DepartureDate = dep
	}

	if f.ReturnDate != "" {
		ret, err := time.Parse(dateLayout, f.ReturnDate)
		switch {
		case err != nil:
			problems = append(problems, "Return date must be a real date.")
		case ret.Before(today):
			problems = append(problems, "Return date can't be in the past.")
		case !req.DepartureDate.IsZero() && ret.Before(req.DepartureDate):
			problems = append(problems, "Return date can't be before the departure date.")
		default:
			req.ReturnDate = ret
		}
	}

	adults, err := strconv.Atoi(f.Adults)
	if err != nil || adults < 1 || adults > 9 {
		problems = append(problems, "Adults must be a number from 1 to 9.")
	} else {
		req.Adults = adults
	}

	for _, raw := range f.Ages {
		if raw == "" {
			continue
		}
		age, err := strconv.Atoi(raw)
		if err != nil || age < 0 || age > 17 {
			problems = append(problems, "Choose each child's age from the list.")
			break
		}
		req.Ages = append(req.Ages, age)
	}
	if adults, _, infants := req.Travellers(); req.Adults > 0 && infants > adults {
		problems = append(problems, "Each infant travels on an adult's lap, so there can't be more infants than adults.")
	}
	if req.Adults > 0 && req.Adults+len(req.Ages) > 9 {
		problems = append(problems, "At most 9 people can travel on one booking.")
	}

	cabinOK := false
	for _, c := range flights.Cabins() {
		if string(c) == f.Cabin {
			req.Cabin, cabinOK = c, true
		}
	}
	if !cabinOK {
		problems = append(problems, "Choose a cabin from the list.")
	}

	var ok bool
	if req.DepartureTime, ok = timeWindow(f.DepartureTime); !ok {
		problems = append(problems, "Choose a departure time from the list.")
	}
	if req.ReturnTime, ok = timeWindow(f.ReturnTime); !ok {
		problems = append(problems, "Choose a return time from the list.")
	}
	if f.ReturnDate == "" && !req.ReturnTime.Any() {
		problems = append(problems, "A return time needs a return date. Add a return date, or set the return time to Any time.")
	}

	if len(problems) > 0 {
		return flights.SearchRequest{}, problems
	}
	return req, nil
}

func validName(s string) bool {
	// Duffel allows 1 to 20 characters.
	return len([]rune(s)) <= 20 && namePattern.MatchString(s)
}

func validEmail(s string) bool {
	if len(s) > 254 {
		return false
	}
	a, err := mail.ParseAddress(s)
	// Reject display-name forms like "Bob <bob@example.com>".
	return err == nil && a.Address == s && a.Name == ""
}

func validOfferID(s string) bool {
	return offerIDPattern.MatchString(s)
}

func validAmount(s string) bool   { return amountPattern.MatchString(s) }
func validCurrency(s string) bool { return currencyPattern.MatchString(s) }

// safeDetail keeps an error code or request ID only if it looks like one,
// so nothing unexpected from the provider is shown.
func safeDetail(s string) string {
	if detailPattern.MatchString(s) {
		return s
	}
	return ""
}

// timeWindow finds a search form time by name. "" is any time.
func timeWindow(name string) (flights.TimeWindow, bool) {
	if name == "" {
		return flights.TimeWindow{}, true
	}
	for _, w := range flights.TimeWindows() {
		if w.Name == name {
			return w, true
		}
	}
	return flights.TimeWindow{}, false
}
