package flights

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// Reasons a quote rejects a bag or seat.
var (
	// ErrBagUnavailable means the bag isn't on the offer, or not in that
	// quantity.
	ErrBagUnavailable = errors.New("bag not available")
	// ErrSeatUnavailable means the seat is taken, gone, or not offered to
	// that passenger any more.
	ErrSeatUnavailable = errors.New("seat not available")
	// ErrSeatUnchecked means the seat maps couldn't be loaded, so nobody knows
	// whether the seat is free.
	ErrSeatUnchecked = errors.New("seat couldn't be checked")
	// ErrSeatConflict means the seat clashes with one accepted before it: the
	// same seat for two passengers, or two seats for one passenger.
	ErrSeatConflict = errors.New("seat clashes with another choice")
	// ErrCurrencyMismatch means a bag or seat is priced in a different
	// currency from the offer, so the two can't be added up or paid together.
	ErrCurrencyMismatch = errors.New("bag or seat priced in a different currency from the offer")
)

// Quote is the current price of an offer with chosen bags and seats, line by
// line. Total is the offer's price plus every line in Bags and Seats.
// Choices that can't be booked are left out of all three and listed as
// rejected. Amounts are exact decimal strings in Currency.
type Quote struct {
	Offer       Offer // what was quoted
	SeatMaps    []SeatMap
	SeatMapsErr error // why QuoteOffer couldn't load the seat maps, if it couldn't

	Bags          []QuotedBag
	Seats         []OrderSeat
	Total         string
	Currency      string
	RejectedBags  []RejectedBag
	RejectedSeats []RejectedSeat
}

// QuotedBag is an accepted bag choice.
type QuotedBag struct {
	Option   BagOption
	Quantity int
	Amount   string // for the whole quantity
}

// RejectedBag is a bag choice that can't be booked, and why.
type RejectedBag struct {
	BagSelection
	Reason error
}

// RejectedSeat is a seat choice that can't be booked, and why.
type RejectedSeat struct {
	SeatChoice
	Reason       error
	ConflictWith string // for ErrSeatConflict: the passenger ID of the seat accepted first
}

// QuoteOffer loads the seat maps for a freshly fetched offer and quotes the
// chosen bags and seats. If the maps can't be loaded it still quotes, with
// every seat rejected as ErrSeatUnchecked, because booking can go ahead
// without seats. It fails if the offer is gone or its price is unreadable.
func QuoteOffer(ctx context.Context, p Provider, offer Offer, bags []BagSelection, seats []SeatChoice) (Quote, error) {
	maps, mapsErr := p.SeatMaps(ctx, offer)
	if errors.Is(mapsErr, ErrOfferNotFound) {
		return Quote{}, fmt.Errorf("load seat maps: %w", mapsErr)
	}
	if mapsErr != nil {
		maps = nil
	}
	q, err := NewQuote(offer, maps, bags, seats)
	if err != nil {
		return Quote{}, err
	}
	if mapsErr != nil {
		q.SeatMapsErr = mapsErr
		for i := range q.RejectedSeats {
			q.RejectedSeats[i].Reason = fmt.Errorf("%w: %w", ErrSeatUnchecked, mapsErr)
		}
	}
	return q, nil
}

// NewQuote checks the chosen bags and seats against the offer and its seat
// maps, and prices the ones that can be booked. Both should be freshly
// fetched; maps can be nil if there are no seats. It fails only if the
// offer's own price is unreadable.
func NewQuote(offer Offer, maps []SeatMap, bags []BagSelection, seats []SeatChoice) (Quote, error) {
	sum := newDecimal()
	if !sum.add(offer.TotalAmount, 1) {
		return Quote{}, fmt.Errorf("offer amount %q is not a decimal", offer.TotalAmount)
	}
	q := Quote{Offer: offer, SeatMaps: maps, Currency: offer.TotalCurrency}

	options := make(map[string]BagOption, len(offer.Bags))
	for _, b := range offer.Bags {
		options[b.ID] = b
	}
	for _, sel := range bags {
		opt, ok := options[sel.ID]
		line := newDecimal()
		var reason error
		switch {
		case !ok || sel.Quantity < 1 || sel.Quantity > opt.MaxQuantity:
			reason = ErrBagUnavailable
		case opt.Currency != offer.TotalCurrency:
			reason = ErrCurrencyMismatch
		case !line.add(opt.Amount, sel.Quantity):
			reason = ErrBagUnavailable // unreadable price
		}
		if reason != nil {
			q.RejectedBags = append(q.RejectedBags, RejectedBag{sel, reason})
			continue
		}
		delete(options, sel.ID) // each option can be chosen once
		sum.add(opt.Amount, sel.Quantity)
		q.Bags = append(q.Bags, QuotedBag{Option: opt, Quantity: sel.Quantity, Amount: line.String()})
	}

	noSeat := map[string]bool{} // passengers who travel on a lap
	for _, p := range offer.Passengers {
		noSeat[p.ID] = !p.TakesSeat()
	}
	type key struct{ segment, what string }
	seatedIn := map[key]string{} // segment, designator → passenger
	seated := map[key]bool{}     // segment, passenger
	for _, c := range seats {
		svc, ok := findSeat(maps, c)
		other, taken := seatedIn[key{c.SegmentID, c.Designator}]
		if !taken && seated[key{c.SegmentID, c.PassengerID}] {
			other, taken = c.PassengerID, true
		}
		var reason error
		switch {
		case !ok || noSeat[c.PassengerID]:
			reason = ErrSeatUnavailable
		case taken:
			reason = ErrSeatConflict
		case svc.Currency != offer.TotalCurrency:
			reason = ErrCurrencyMismatch
		case !sum.add(svc.Amount, 1):
			reason = ErrSeatUnavailable // unreadable price
		}
		if reason != nil {
			r := RejectedSeat{SeatChoice: c, Reason: reason}
			if reason == ErrSeatConflict {
				r.ConflictWith = other
			}
			q.RejectedSeats = append(q.RejectedSeats, r)
			continue
		}
		seatedIn[key{c.SegmentID, c.Designator}] = c.PassengerID
		seated[key{c.SegmentID, c.PassengerID}] = true
		q.Seats = append(q.Seats, OrderSeat{SeatChoice: c, Service: svc})
	}

	q.Total = sum.String()
	return q, nil
}

// Rejected is nil if every choice was accepted. Otherwise it wraps every
// rejected choice's reason.
func (q Quote) Rejected() error {
	var errs []error
	for _, b := range q.RejectedBags {
		errs = append(errs, fmt.Errorf("bag %q, quantity %d: %w", b.ID, b.Quantity, b.Reason))
	}
	for _, s := range q.RejectedSeats {
		errs = append(errs, fmt.Errorf("seat %q for %s on %s: %w", s.Designator, s.PassengerID, s.SegmentID, s.Reason))
	}
	return errors.Join(errs...)
}

// Matches reports whether the total is exactly amount in currency. "10.5"
// equals "10.50"; an unreadable amount never matches.
func (q Quote) Matches(amount, currency string) bool {
	want, ok := new(big.Rat).SetString(amount)
	got, gotOK := new(big.Rat).SetString(q.Total)
	return ok && gotOK && want.Cmp(got) == 0 && currency == q.Currency
}

// findSeat finds the service that books a seat for its passenger.
func findSeat(maps []SeatMap, c SeatChoice) (SeatService, bool) {
	for _, m := range maps {
		if m.SegmentID != c.SegmentID {
			continue
		}
		for _, cabin := range m.Cabins {
			for _, row := range cabin.Rows {
				for _, section := range row.Sections {
					for _, e := range section.Elements {
						if e.Type == "seat" && e.Designator == c.Designator {
							return e.ServiceFor(c.PassengerID)
						}
					}
				}
			}
		}
	}
	return SeatService{}, false
}

// decimal is an exact running sum. It never uses floats, and keeps as many
// decimal places as the amounts added to it.
type decimal struct {
	sum    *big.Rat
	places int
}

func newDecimal() *decimal { return &decimal{sum: new(big.Rat)} }

// add adds amount × quantity. It returns false, adding nothing, if amount
// isn't a decimal.
func (d *decimal) add(amount string, quantity int) bool {
	r, ok := new(big.Rat).SetString(amount)
	if !ok {
		return false
	}
	d.sum.Add(d.sum, r.Mul(r, big.NewRat(int64(quantity), 1)))
	if i := strings.IndexByte(amount, '.'); i >= 0 {
		d.places = max(d.places, len(amount)-i-1)
	}
	return true
}

func (d *decimal) String() string { return d.sum.FloatString(d.places) }
