package web

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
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
	Seats      []flights.SeatChoice // as chosen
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
				if !p.TakesSeat() {
					continue // on a lap
				}
				if v := get(seatField(seg.ID, i)); v != "" {
					d.Seats = append(d.Seats, flights.SeatChoice{PassengerID: p.ID, SegmentID: seg.ID, Designator: v})
				}
			}
		}
	}
	return d, problems
}

// newDraft is an empty draft for an offer. Each infant starts on the lap of
// the adult with the same position among the adults: the first infant with
// the first adult, and so on.
func newDraft(offer flights.Offer) bookingDraft {
	d := bookingDraft{Passengers: make([]passengerForm, len(offer.Passengers))}
	var adults []int
	for i, p := range offer.Passengers {
		if p.Searched() == flights.PassengerAdult {
			adults = append(adults, i)
		}
	}
	infant := 0
	for i, p := range offer.Passengers {
		if p.Searched() == flights.PassengerInfant {
			if infant < len(adults) {
				d.Passengers[i].Lap = strconv.Itoa(adults[infant])
			}
			infant++
		}
	}
	return d
}

// checkPassengers validates every passenger: first what was typed, then the
// rules in flights.CheckPassengers. Passenger IDs come from the offer, never
// from the form.
func (d bookingDraft) checkPassengers(offer flights.Offer, today time.Time) ([]flights.PassengerDetails, []string) {
	var out []flights.PassengerDetails
	problems := make([][]string, len(d.Passengers)) // by passenger
	for i, f := range d.Passengers {
		op := offer.Passengers[i]
		p, errs := parsePassenger(f, today, op.Searched() != flights.PassengerAdult)
		p.ID = op.ID
		if op.Searched() == flights.PassengerInfant {
			if adult, err := strconv.Atoi(f.Lap); err == nil && adult >= 0 && adult < len(offer.Passengers) {
				p.LapOf = offer.Passengers[adult].ID
			}
		}
		out = append(out, p)
		problems[i] = errs
	}
	for _, p := range flights.CheckPassengers(offer, out) {
		if msg := passengerProblem(p, offer); msg != "" {
			problems[p.Passenger] = append(problems[p.Passenger], msg)
		}
	}

	var all []string
	for i, msgs := range problems {
		for _, msg := range msgs {
			all = append(all, fmt.Sprintf("Passenger %d: %s", i+1, msg))
		}
	}
	return out, all
}

// passengerProblem says what's wrong, or "" if parsePassenger has already
// said it: it reports a missing date of birth or contact itself.
func passengerProblem(p flights.PassengerProblem, offer flights.Offer) string {
	switch p.Reason {
	case flights.ErrNoBirthDate, flights.ErrNoContact:
		return ""
	case flights.ErrNotAdult:
		return "must be 18 or over on the day of the first flight."
	case flights.ErrWrongAge:
		return fmt.Sprintf("this date of birth makes them %d on the day of the first flight, but you searched for a %d-year-old. Search again with the right age.", p.Age, *offer.Passengers[p.Passenger].Age)
	case flights.ErrNotInfant:
		return "this date of birth makes them 2 or over by the last flight, so they'd need their own seat, which this demo doesn't support. Search again with their age."
	case flights.ErrNoLap:
		return "choose whose lap they'll travel on."
	case flights.ErrLapTaken:
		return fmt.Sprintf("Passenger %d already has Passenger %d on their lap. Choose another adult.", p.Adult+1, p.Infant+1)
	}
	return "these details can't be booked."
}

var designatorPattern = regexp.MustCompile(`^[0-9]{1,3}[A-Z]{1,2}$`)

// checkedDraft is a draft measured against a fresh offer and seat maps.
type checkedDraft struct {
	Draft    bookingDraft // only the bags and seats that can be booked
	Quote    flights.Quote
	Problems []string // one for each kind of bag, and each seat, left out
}

// check prices the draft and leaves out the bags and seats that can't be
// booked. mapsDown means the seat maps couldn't be loaded, so no seat can be
// checked and none is kept. It fails only if the offer can't be priced.
func (d bookingDraft) check(offer flights.Offer, maps []flights.SeatMap, mapsDown bool) (checkedDraft, error) {
	var problems []string
	if mapsDown && len(d.Seats) > 0 {
		d.Seats = nil
		problems = append(problems, "Your seats couldn't be checked, so none were added. Book without seats, or try again.")
	}
	q, err := flights.NewQuote(offer, maps, d.Bags, d.Seats)
	if err != nil {
		return checkedDraft{}, err
	}

	l := d.labels(offer)
	for _, b := range q.RejectedBags {
		if p := bagProblem(b); !slices.Contains(problems, p) {
			problems = append(problems, p)
		}
	}
	for _, s := range q.RejectedSeats {
		problems = append(problems, seatProblem(s, l))
	}

	d.Bags, d.Seats = nil, nil
	for _, b := range q.Bags {
		d.Bags = append(d.Bags, flights.BagSelection{ID: b.Option.ID, Quantity: b.Quantity})
	}
	for _, s := range q.Seats {
		d.Seats = append(d.Seats, s.SeatChoice)
	}
	return checkedDraft{Draft: d, Quote: q, Problems: problems}, nil
}

func bagProblem(b flights.RejectedBag) string {
	if errors.Is(b.Reason, flights.ErrCurrencyMismatch) {
		return "Extra bags: a bag you chose is priced in a different currency from the flight, so it can't be added."
	}
	return "Extra bags: that choice of bags can't be added."
}

func seatProblem(s flights.RejectedSeat, l labels) string {
	flight, name := l.flight(s.SegmentID), l.passenger(s.PassengerID)
	switch {
	case !designatorPattern.MatchString(s.Designator):
		return fmt.Sprintf("%s: choose a seat from the map for %s.", flight, name)
	case errors.Is(s.Reason, flights.ErrSeatConflict):
		return fmt.Sprintf("%s: %s and %s can't both have seat %s. Choose another seat for one of them.",
			flight, l.passenger(s.ConflictWith), name, s.Designator)
	case errors.Is(s.Reason, flights.ErrCurrencyMismatch):
		return fmt.Sprintf("%s: seat %s for %s is priced in a different currency from the flight, so it can't be added.", flight, s.Designator, name)
	}
	return fmt.Sprintf("%s: seat %s isn't available for %s. Choose another seat.", flight, s.Designator, name)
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
	Lap                                                              string // an infant's only: the index of their adult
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
	{"lap", func(f *passengerForm) *string { return &f.Lap }},
}

// passengerFields is one passenger's part of the passenger page.
type passengerFields struct {
	Index  int
	Legend string // "Passenger 3 (child, 5)"
	Form   passengerForm
	// For a child or infant: email and phone may be left blank, to use
	// ContactFrom's.
	ContactOptional bool
	ContactFrom     string   // "Passenger 1"
	Laps            []option // an infant's only: the adults to choose from
}

// fields is the passenger page's part for each passenger.
func (d bookingDraft) fields(offer flights.Offer) []passengerFields {
	var adults []option
	for i, p := range offer.Passengers {
		if p.Searched() == flights.PassengerAdult {
			adults = append(adults, option{strconv.Itoa(i), fmt.Sprintf("Passenger %d", i+1)})
		}
	}
	var out []passengerFields
	for i, f := range d.Passengers {
		p := offer.Passengers[i]
		pf := passengerFields{Index: i, Legend: fmt.Sprintf("Passenger %d (%s)", i+1, kindLabel(p)), Form: f}
		if p.Searched() != flights.PassengerAdult {
			pf.ContactOptional = true
			pf.ContactFrom = fmt.Sprintf("Passenger %d", offer.FirstAdult()+1)
		}
		if p.Searched() == flights.PassengerInfant {
			pf.Laps = adults
		}
		out = append(out, pf)
	}
	return out
}

// kindLabel is "adult", "child, 5" or "infant".
func kindLabel(p flights.OfferPassenger) string {
	switch p.Searched() {
	case flights.PassengerChild:
		return fmt.Sprintf("child, %d", *p.Age)
	case flights.PassengerInfant:
		return "infant"
	}
	return "adult"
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

// parsePassenger checks what was typed for one passenger. Anything invalid is
// left blank in the result and reported in problems. With contactOptional,
// email and phone may be blank.
func parsePassenger(f passengerForm, today time.Time, contactOptional bool) (flights.PassengerDetails, []string) {
	var p flights.PassengerDetails
	var problems []string
	bad := func(msg string) { problems = append(problems, msg) }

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
	default:
		p.BornOn = born
	}

	if isOption(genderOptions(), f.Gender) {
		p.Gender = f.Gender
	} else {
		bad("choose a gender.")
	}

	switch {
	case contactOptional && f.Email == "":
	case validEmail(f.Email):
		p.Email = f.Email
	default:
		bad("enter a valid email address.")
	}
	switch {
	case contactOptional && f.PhoneNumber == "":
	case phonePattern.MatchString(f.PhoneNumber):
		p.PhoneNumber = f.PhoneNumber
	default:
		bad("phone number must be in international format, such as +442080160508.")
	}

	return p, problems
}
