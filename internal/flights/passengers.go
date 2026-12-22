package flights

import (
	"errors"
	"fmt"
	"time"
)

// Reasons a passenger can't be booked as entered.
var (
	// ErrNoBirthDate means the date of birth is missing.
	ErrNoBirthDate = errors.New("no date of birth")
	// ErrNoContact means an adult has no email or no phone number.
	ErrNoContact = errors.New("adult has no email or phone number")
	// ErrNotAdult means someone searched for as an adult is under 18 on the
	// day of the first flight.
	ErrNotAdult = errors.New("under 18 on the first flight")
	// ErrWrongAge means a child isn't the age searched for on the day of the
	// first flight.
	ErrWrongAge = errors.New("not the age searched for on the first flight")
	// ErrNotInfant means an infant is 2 or over by the day of the last flight.
	ErrNotInfant = errors.New("2 or over by the last flight")
	// ErrNoLap means an infant isn't on an adult's lap.
	ErrNoLap = errors.New("infant isn't on an adult's lap")
	// ErrLapTaken means the infant's adult already has another infant.
	ErrLapTaken = errors.New("adult already has an infant on their lap")
)

// PassengerProblem is one rule a passenger breaks. Passengers are given by
// their position on the offer, from 0.
type PassengerProblem struct {
	Passenger int
	Reason    error
	Age       int // for ErrWrongAge: their age on the day of the first flight
	Adult     int // for ErrLapTaken: the adult chosen
	Infant    int // for ErrLapTaken: the infant already on that adult's lap
}

// CheckPassengers returns every rule the passengers break, in passenger
// order. There must be one for each of the offer's passengers, in the same
// order. A child's or infant's email and phone may be blank: Book uses the
// first adult's.
func CheckPassengers(offer Offer, passengers []PassengerDetails) []PassengerProblem {
	first, last := travelDates(offer)
	index := map[string]int{}
	for i, p := range offer.Passengers {
		index[p.ID] = i
	}
	onLap := map[int]int{} // adult → infant

	var problems []PassengerProblem
	for i, p := range passengers {
		add := func(pr PassengerProblem) {
			pr.Passenger = i
			problems = append(problems, pr)
		}
		op := offer.Passengers[i]
		kind := op.Searched()

		switch {
		case p.BornOn.IsZero():
			add(PassengerProblem{Reason: ErrNoBirthDate})
		case kind == PassengerAdult && yearsOld(p.BornOn, first) < 18:
			add(PassengerProblem{Reason: ErrNotAdult})
		case kind == PassengerChild && yearsOld(p.BornOn, first) != *op.Age:
			add(PassengerProblem{Reason: ErrWrongAge, Age: yearsOld(p.BornOn, first)})
		case kind == PassengerInfant && yearsOld(p.BornOn, last) >= 2:
			add(PassengerProblem{Reason: ErrNotInfant})
		}

		if kind == PassengerAdult && (p.Email == "" || p.PhoneNumber == "") {
			add(PassengerProblem{Reason: ErrNoContact})
		}

		if kind == PassengerInfant {
			adult, ok := index[p.LapOf]
			other, taken := onLap[adult]
			switch {
			case !ok || offer.Passengers[adult].Searched() != PassengerAdult:
				add(PassengerProblem{Reason: ErrNoLap})
			case taken:
				add(PassengerProblem{Reason: ErrLapTaken, Adult: adult, Infant: other})
			default:
				onLap[adult] = i
			}
		}
	}
	return problems
}

// passengerError is nil if there are no problems. Otherwise it wraps every
// problem's reason.
func passengerError(problems []PassengerProblem) error {
	var errs []error
	for _, p := range problems {
		errs = append(errs, fmt.Errorf("passenger %d: %w", p.Passenger, p.Reason))
	}
	return errors.Join(errs...)
}

// withContacts returns a copy of passengers in which a child or infant with
// no email or phone has the first adult's.
func withContacts(offer Offer, passengers []PassengerDetails) []PassengerDetails {
	out := append([]PassengerDetails(nil), passengers...)
	from := passengers[offer.FirstAdult()]
	for i := range out {
		if offer.Passengers[i].Searched() == PassengerAdult {
			continue
		}
		if out[i].Email == "" {
			out[i].Email = from.Email
		}
		if out[i].PhoneNumber == "" {
			out[i].PhoneNumber = from.PhoneNumber
		}
	}
	return out
}

// FirstAdult is the position of the offer's first adult, whose email and
// phone are used for a child or infant without their own.
func (o Offer) FirstAdult() int {
	for i, p := range o.Passengers {
		if p.Searched() == PassengerAdult {
			return i
		}
	}
	return 0
}

// TakesSeat reports whether the passenger can have a seat. Infants can't:
// they travel on a lap.
func (p OfferPassenger) TakesSeat() bool { return p.Searched() != PassengerInfant }

// travelDates is when the offer's first and last flights leave.
func travelDates(o Offer) (first, last time.Time) {
	if len(o.Slices) == 0 {
		return first, last
	}
	first = o.Slices[0].DepartingAt()
	if segs := o.Slices[len(o.Slices)-1].Segments; len(segs) > 0 {
		last = segs[len(segs)-1].DepartingAt
	}
	return first, last
}

// yearsOld is someone's age on a day. Someone born on 29 February turns a
// year older on 1 March in other years.
func yearsOld(born, on time.Time) int {
	n := on.Year() - born.Year()
	if on.Month() < born.Month() || on.Month() == born.Month() && on.Day() < born.Day() {
		n--
	}
	return n
}
