package web

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"duffel_demo/internal/flights"
)

// This file owns the booking form: every field name, reading and checking
// what the browser sent, and writing it back out as hidden fields. The
// passenger page and the seat page are two views of the same form, and each
// carries the other's fields.

// step is what a submitted booking form asks for: the button pressed.
type step string

const (
	stepReview     step = "review"      // recalculate the passenger page's total
	stepSeats      step = "seats"       // go on to the seat page
	stepSeatReview step = "seat_review" // recalculate the seat page's total
	stepBack       step = "back"        // return to the passenger page
	stepBook       step = "book"        // create the order
)

// draftForm is a submitted booking form before its offer has been fetched.
type draftForm struct {
	OfferID string
	Token   string
	Step    step
	// The total the page showed. It only decides whether to ask again;
	// it's never used as a price.
	ShownAmount, ShownCurrency string

	values url.Values
}

// readDraftForm reads a submitted form. problem says why it can't be
// accepted, or is "". An unknown step is refused, so an order is made only
// when the form asks for one.
func readDraftForm(values url.Values) (f draftForm, problem string) {
	f = draftForm{
		OfferID:       values.Get("offer_id"),
		Token:         values.Get("form_token"),
		Step:          step(values.Get("action")),
		ShownAmount:   values.Get("shown_amount"),
		ShownCurrency: values.Get("shown_currency"),
		values:        values,
	}
	if !validOfferID(f.OfferID) {
		return draftForm{}, "The booking form was missing its offer. Please search again."
	}
	switch f.Step {
	case stepReview, stepSeats, stepSeatReview, stepBack, stepBook:
		return f, ""
	}
	return draftForm{}, "The booking form didn't say what to do, so nothing was booked. Please go back and use one of its buttons."
}

// bookingDraft is what a customer has entered for an offer but not booked:
// passengers, extra bags and seats.
type bookingDraft struct {
	Passengers []passengerForm // as typed, one per passenger on the offer
	Bags       []flights.BagSelection
	Seats      []flights.SeatChoice // as chosen; see checkSeats
}

// draft reads the customer's choices. Only fields for the offer's own
// passengers, bags and flights are read; anything else is ignored. A bad bag
// quantity is left out and reported in problems.
func (f draftForm) draft(offer flights.Offer) (d bookingDraft, problems []string) {
	get := func(name string) string { return strings.TrimSpace(f.values.Get(name)) }

	d.Passengers = make([]passengerForm, len(offer.Passengers))
	for i := range d.Passengers {
		p := &d.Passengers[i]
		for _, in := range passengerInputs {
			*in.value(p) = get(passengerField(i, in.name))
		}
		p.PhoneNumber = strings.ReplaceAll(p.PhoneNumber, " ", "")
	}

	for _, b := range offer.Bags {
		raw := get(bagField(b.ID))
		if raw == "" || raw == "0" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > b.MaxQuantity {
			problems = append(problems, fmt.Sprintf("Extra bags: choose from 0 to %d for each bag.", b.MaxQuantity))
			continue
		}
		d.Bags = append(d.Bags, flights.BagSelection{ID: b.ID, Quantity: n})
	}

	for _, sl := range offer.Slices {
		for _, seg := range sl.Segments {
			for i, p := range offer.Passengers {
				if v := get(seatField(seg.ID, i)); v != "" {
					d.Seats = append(d.Seats, flights.SeatChoice{PassengerID: p.ID, SegmentID: seg.ID, Designator: v})
				}
			}
		}
	}
	return d, problems
}

// checkPassengers validates every passenger. Their IDs come from the offer,
// never from the form.
func (d bookingDraft) checkPassengers(offer flights.Offer, today time.Time) ([]flights.PassengerDetails, []string) {
	travelDate := offer.Slices[0].DepartingAt()
	var out []flights.PassengerDetails
	var problems []string
	for i, f := range d.Passengers {
		p, errs := parsePassenger(f, fmt.Sprintf("Passenger %d", i+1), today, travelDate)
		problems = append(problems, errs...)
		p.ID = offer.Passengers[i].ID
		out = append(out, p)
	}
	return out, problems
}

var designatorPattern = regexp.MustCompile(`^[0-9]{1,3}[A-Z]{1,2}$`)

// checkSeats returns the chosen seats that can still be booked, and a
// problem for each one that can't: it must be free for that passenger, and
// no two passengers may share a seat on one flight. mapsDown means the maps
// couldn't be loaded, so no seat can be checked and none is kept.
func (d bookingDraft) checkSeats(offer flights.Offer, maps []flights.SeatMap, mapsDown bool) ([]flights.SeatChoice, []string) {
	if len(d.Seats) == 0 {
		return nil, nil
	}
	if mapsDown {
		return nil, []string{"Your seats couldn't be checked, so none were added. Book without seats, or try again."}
	}
	l := d.labels(offer)
	var ok []flights.SeatChoice
	var problems []string
	who := map[[2]string]string{} // segment, designator → passenger label
	for _, c := range d.Seats {
		flight, name := l.segments[c.SegmentID], l.passengers[c.PassengerID]
		seat := [2]string{c.SegmentID, c.Designator}
		if !designatorPattern.MatchString(c.Designator) {
			problems = append(problems, fmt.Sprintf("%s: choose a seat from the map for %s.", flight, name))
			continue
		}
		if other, dup := who[seat]; dup {
			problems = append(problems, fmt.Sprintf("%s: %s and %s can't both have seat %s. Choose another seat for one of them.", flight, other, name, c.Designator))
			continue
		}
		if _, err := flights.ResolveSeats(maps, []flights.SeatChoice{c}); err != nil {
			problems = append(problems, fmt.Sprintf("%s: seat %s isn't available for %s. Choose another seat.", flight, c.Designator, name))
			continue
		}
		who[seat] = name
		ok = append(ok, c)
	}
	return ok, problems
}

// labels names the offer's flights, and its passengers as far as they've
// been filled in.
func (d bookingDraft) labels(offer flights.Offer) labels {
	ids := make([]string, len(offer.Passengers))
	for i, p := range offer.Passengers {
		ids[i] = p.ID
	}
	names := make([]string, len(d.Passengers))
	for i, f := range d.Passengers {
		if f.GivenName != "" || f.FamilyName != "" {
			names[i] = fmt.Sprintf("Passenger %d (%s %s)", i+1, f.GivenName, f.FamilyName)
		}
	}
	return newLabels(ids, names, offer.Slices)
}

type hiddenField struct{ Name, Value string }

// passengerPageFields are the passenger page's hidden fields: everything on
// the form that the page has no inputs for.
func (d bookingDraft) passengerPageFields(offer flights.Offer, token, shownTotal string) []hiddenField {
	h := commonFields(offer, token, shownTotal)
	for _, c := range d.Seats {
		for i, p := range offer.Passengers {
			if p.ID == c.PassengerID {
				h = append(h, hiddenField{seatField(c.SegmentID, i), c.Designator})
			}
		}
	}
	return h
}

// seatPageFields are the seat page's hidden fields. They're validated again
// when they come back.
func (d bookingDraft) seatPageFields(offer flights.Offer, token, shownTotal string) []hiddenField {
	h := commonFields(offer, token, shownTotal)
	for i, p := range d.Passengers {
		for _, in := range passengerInputs {
			h = append(h, hiddenField{passengerField(i, in.name), *in.value(&p)})
		}
	}
	for _, b := range d.Bags {
		h = append(h, hiddenField{bagField(b.ID), strconv.Itoa(b.Quantity)})
	}
	return h
}

func commonFields(offer flights.Offer, token, shownTotal string) []hiddenField {
	return []hiddenField{
		{"offer_id", offer.ID},
		{"form_token", token},
		{"shown_amount", shownTotal},
		{"shown_currency", offer.TotalCurrency},
	}
}

func bagField(id string) string { return "bag_" + id }

// seatField names the radio group for passenger i on a segment.
func seatField(segmentID string, i int) string { return fmt.Sprintf("seat_%s_p%d", segmentID, i) }

func passengerField(i int, name string) string { return fmt.Sprintf("p%d_%s", i, name) }

// passengerForm holds one passenger's raw inputs.
type passengerForm struct {
	Title, GivenName, FamilyName, BornOn, Gender, Email, PhoneNumber string
}

// passengerInputs lists every passenger input. To add one: add it here and
// to passengerForm, check it in parsePassenger, and draw it in offer.html.
var passengerInputs = []struct {
	name  string
	value func(*passengerForm) *string
}{
	{"title", func(f *passengerForm) *string { return &f.Title }},
	{"given_name", func(f *passengerForm) *string { return &f.GivenName }},
	{"family_name", func(f *passengerForm) *string { return &f.FamilyName }},
	{"born_on", func(f *passengerForm) *string { return &f.BornOn }},
	{"gender", func(f *passengerForm) *string { return &f.Gender }},
	{"email", func(f *passengerForm) *string { return &f.Email }},
	{"phone_number", func(f *passengerForm) *string { return &f.PhoneNumber }},
}

// passengerFields is one passenger's part of the passenger page.
type passengerFields struct {
	Index  int
	Number int // shown to the user: Passenger 1
	Form   passengerForm
}

// Field is the full name of one of passengerInputs. Any other name is an
// error, which stops the page from rendering.
func (p passengerFields) Field(name string) (string, error) {
	for _, in := range passengerInputs {
		if in.name == name {
			return passengerField(p.Index, name), nil
		}
	}
	return "", fmt.Errorf("no passenger input %q", name)
}

// parsePassenger validates one passenger. label names them in messages
// ("Passenger 1"). travelDate is the first departure, used for the age check.
func parsePassenger(f passengerForm, label string, today, travelDate time.Time) (flights.PassengerDetails, []string) {
	var p flights.PassengerDetails
	var problems []string
	bad := func(msg string) { problems = append(problems, label+": "+msg) }

	if isOption(titleOptions(), f.Title) {
		p.Title = f.Title
	} else {
		bad("choose a title.")
	}
	if validName(f.GivenName) {
		p.GivenName = f.GivenName
	} else {
		bad("given name must be 1 to 20 letters (spaces, hyphens and apostrophes allowed).")
	}
	if validName(f.FamilyName) {
		p.FamilyName = f.FamilyName
	} else {
		bad("family name must be 1 to 20 letters (spaces, hyphens and apostrophes allowed).")
	}

	born, err := time.Parse(dateLayout, f.BornOn)
	switch {
	case err != nil:
		bad("date of birth must be a real date.")
	case !born.Before(today):
		bad("date of birth must be in the past.")
	case born.AddDate(18, 0, 0).After(travelDate):
		bad("must be 18 or over on the day of travel.")
	default:
		p.BornOn = born
	}

	if isOption(genderOptions(), f.Gender) {
		p.Gender = f.Gender
	} else {
		bad("choose a gender.")
	}

	if validEmail(f.Email) {
		p.Email = f.Email
	} else {
		bad("enter a valid email address.")
	}
	if phonePattern.MatchString(f.PhoneNumber) {
		p.PhoneNumber = f.PhoneNumber
	} else {
		bad("phone number must be in international format, such as +442080160508.")
	}

	if len(problems) > 0 {
		return flights.PassengerDetails{}, problems
	}
	return p, nil
}
