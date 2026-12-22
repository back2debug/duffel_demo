// Package fake is a flights.Provider that returns made-up data and never
// touches the network. Offers live in memory for a short time so that the
// offer and booking pages can look them up again.
package fake

import (
	"context"
	"crypto/rand"
	"fmt"
	"hash/fnv"
	"strings"
	"sync"
	"time"

	"duffel_demo/internal/flights"
)

const offerTTL = 30 * time.Minute

type storedOffer struct {
	offer     flights.Offer
	seatMaps  []flights.SeatMap
	expiresAt time.Time
}

// Provider is the fake flights provider. Use New to create one.
type Provider struct {
	now func() time.Time

	mu     sync.Mutex
	offers map[string]storedOffer
}

// New returns a fake provider. now is the clock used for offer expiry.
func New(now func() time.Time) *Provider {
	return &Provider{now: now, offers: make(map[string]storedOffer)}
}

type airline struct {
	name string
	code string
}

type flightPlan struct {
	airline airline
	depart  time.Duration // time after midnight
	via     string        // connecting airport, empty for direct
}

// The same three flights are offered on every route.
func plans(origin, destination string) []flightPlan {
	hub := "AMS"
	if origin == hub || destination == hub {
		hub = "CDG"
	}
	return []flightPlan{
		{airline{"Fakeline Air", "FK"}, 8*time.Hour + 15*time.Minute, ""},
		{airline{"Demo Airways", "DM"}, 13*time.Hour + 40*time.Minute, hub},
		{airline{"Sample Jet", "SJ"}, 19*time.Hour + 5*time.Minute, ""},
	}
}

// Search builds three offers for the route. Round trips pair each outbound
// flight with the return flight of the same airline.
func (p *Provider) Search(ctx context.Context, req flights.SearchRequest) ([]flights.Offer, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("fake search: %w", err)
	}

	outbound := plans(req.Origin, req.Destination)
	var offers []flights.Offer
	for i, plan := range outbound {
		slices := []flights.Slice{buildSlice(plan, req.Origin, req.Destination, req.DepartureDate)}
		if !req.ReturnDate.IsZero() {
			back := plans(req.Destination, req.Origin)[i]
			slices = append(slices, buildSlice(back, req.Destination, req.Origin, req.ReturnDate))
		}

		passengers := fakePassengers(req)
		addIncludedBags(slices, passengers, req.Cabin)

		total, taxed := fareFor(passengers, fareMinorUnits(req.Origin, req.Destination, req.Cabin, len(slices), i))
		offers = append(offers, flights.Offer{
			ID:            newID("off_fake"),
			Airline:       plan.airline.name,
			Price:         fakePrice(total, taxed, slices),
			TotalAmount:   formatMinorUnits(total),
			TotalCurrency: "USD",
			Cabin:         req.Cabin,
			Slices:        slices,
			Passengers:    passengers,
			Bags:          extraBags(slices, passengers),
		})
	}

	now := p.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, s := range p.offers {
		if now.After(s.expiresAt) {
			delete(p.offers, id)
		}
	}
	for i, o := range offers {
		p.offers[o.ID] = storedOffer{offer: o, seatMaps: seatMapsFor(o, i), expiresAt: now.Add(offerTTL)}
	}
	return offers, nil
}

// GetOffer returns an offer from an earlier search, or
// flights.ErrOfferNotFound if it is unknown or expired.
func (p *Provider) GetOffer(ctx context.Context, offerID string) (flights.Offer, error) {
	s, err := p.stored(ctx, offerID)
	if err != nil {
		return flights.Offer{}, fmt.Errorf("fake get offer: %w", err)
	}
	return s.offer, nil
}

// SeatMaps returns the offer's seat maps. Fakeline Air has a map for every
// flight, Demo Airways for its first flight only, Sample Jet for none.
func (p *Provider) SeatMaps(ctx context.Context, offer flights.Offer) ([]flights.SeatMap, error) {
	s, err := p.stored(ctx, offer.ID)
	if err != nil {
		return nil, fmt.Errorf("fake seat maps: %w", err)
	}
	return s.seatMaps, nil
}

func (p *Provider) stored(ctx context.Context, offerID string) (storedOffer, error) {
	if err := ctx.Err(); err != nil {
		return storedOffer{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.offers[offerID]
	if !ok || p.now().After(s.expiresAt) {
		return storedOffer{}, fmt.Errorf("offer %q: %w", offerID, flights.ErrOfferNotFound)
	}
	return s, nil
}

// PlaceOrder confirms the booking, unless the offer has expired.
func (p *Provider) PlaceOrder(ctx context.Context, req flights.OrderRequest) (flights.Booking, error) {
	offer := req.Offer
	if _, err := p.stored(ctx, offer.ID); err != nil {
		return flights.Booking{}, fmt.Errorf("fake place order: %w", err)
	}
	var bookedSeats []flights.BookedSeat
	for _, s := range req.Seats {
		bookedSeats = append(bookedSeats, flights.BookedSeat{
			PassengerID: s.PassengerID, SegmentID: s.SegmentID, Designator: s.Designator,
			Amount: s.Service.Amount, Currency: s.Service.Currency,
		})
	}
	var bags []flights.BookedBag
	for _, sel := range req.Bags {
		for _, opt := range offer.Bags {
			if opt.ID == sel.ID {
				bags = append(bags, flights.BookedBag{
					Type: opt.Type, MaxWeightKg: opt.MaxWeightKg, Quantity: sel.Quantity,
					Amount: opt.Amount, Currency: opt.Currency,
					PassengerIDs: opt.PassengerIDs, SegmentIDs: opt.SegmentIDs,
				})
			}
		}
	}
	booked := make([]flights.BookedPassenger, len(req.Passengers))
	for i, pd := range req.Passengers {
		booked[i] = flights.BookedPassenger{ID: pd.ID, Title: pd.Title, GivenName: pd.GivenName, FamilyName: pd.FamilyName}
	}

	return flights.Booking{
		ID:               newID("ord_fake"),
		BookingReference: strings.ToUpper(randomHex(3)),
		TotalAmount:      req.Amount,
		TotalCurrency:    offer.TotalCurrency,
		Slices:           offer.Slices,
		Passengers:       booked,
		Bags:             bags,
		Seats:            bookedSeats,
		Price:            flights.PriceBreakdown{TaxAmount: offer.Price.TaxAmount, TaxCurrency: offer.Price.TaxCurrency, Taxes: offer.Price.Taxes},
	}, nil
}

// fakePassengers lists the adults, then each child and infant in the
// order searched for.
func fakePassengers(req flights.SearchRequest) []flights.OfferPassenger {
	var out []flights.OfferPassenger
	for range req.Adults {
		out = append(out, flights.OfferPassenger{ID: newID("pas_fake"), Type: flights.PassengerAdult})
	}
	for _, age := range req.Ages {
		p := flights.OfferPassenger{ID: newID("pas_fake"), Type: flights.PassengerChild, Age: &age}
		if age < 2 {
			p.Type = flights.PassengerInfant
		}
		out = append(out, p)
	}
	return out
}

// fareFor adds up the fares: a child pays 75% of an adult's fare and an
// infant 10%, each rounded down to a cent. taxed counts the passengers who
// pay taxes: everyone but infants.
func fareFor(passengers []flights.OfferPassenger, perAdult int64) (total int64, taxed int) {
	for _, p := range passengers {
		switch p.Type {
		case flights.PassengerChild:
			total += perAdult * 3 / 4
			taxed++
		case flights.PassengerInfant:
			total += perAdult / 10
		default:
			total += perAdult
			taxed++
		}
	}
	return total, taxed
}

// seatMapsFor builds the fake seat maps for the option-th offer of a search.
func seatMapsFor(o flights.Offer, option int) []flights.SeatMap {
	var maps []flights.SeatMap
	for _, sl := range o.Slices {
		for j, seg := range sl.Segments {
			switch {
			case option == 2: // Sample Jet: no seat selection
				continue
			case option == 1 && j > 0: // Demo Airways: first flight of each direction only
				continue
			}
			maps = append(maps, fakeSeatMap(seg.ID, o.Passengers))
		}
	}
	return maps
}

// fakeSeatMap is a small single-aisle cabin: rows 1 to 10, seats A-C and
// D-F, an exit row before row 6, and a galley, lavatory and bassinet at the
// front. About a third of the seats are taken.
func fakeSeatMap(segmentID string, passengers []flights.OfferPassenger) flights.SeatMap {
	el := func(t string) flights.SeatElement { return flights.SeatElement{Type: t} }
	front := flights.SeatRow{Sections: []flights.SeatSection{
		{Elements: []flights.SeatElement{el("galley"), el("bassinet"), el("empty")}},
		// "closet" isn't one of Duffel's types: the page must draw it blank.
		{Elements: []flights.SeatElement{el("empty"), el("closet"), el("lavatory")}},
	}}
	exit := flights.SeatRow{Sections: []flights.SeatSection{
		{Elements: []flights.SeatElement{el("exit_row"), el("empty"), el("empty")}},
		{Elements: []flights.SeatElement{el("empty"), el("empty"), el("exit_row")}},
	}}
	rows := []flights.SeatRow{front}
	for n := 1; n <= 10; n++ {
		if n == 6 {
			rows = append(rows, exit)
		}
		var row flights.SeatRow
		for _, letters := range []string{"ABC", "DEF"} {
			var sec flights.SeatSection
			for _, l := range letters {
				sec.Elements = append(sec.Elements, fakeSeat(segmentID, fmt.Sprintf("%d%c", n, l), n == 6, passengers))
			}
			row.Sections = append(row.Sections, sec)
		}
		rows = append(rows, row)
	}
	return flights.SeatMap{SegmentID: segmentID, Cabins: []flights.SeatCabin{{CabinClass: "economy", Rows: rows}}}
}

func fakeSeat(segmentID, designator string, exitRow bool, passengers []flights.OfferPassenger) flights.SeatElement {
	seat := flights.SeatElement{Type: "seat", Designator: designator, Disclosures: []string{}}
	if routeHash(segmentID, designator)%3 == 0 {
		return seat // taken: no services
	}
	price := "0.00"
	switch designator[len(designator)-1] {
	case 'A', 'F':
		price = "15.00"
	case 'C', 'D':
		price = "12.00"
	}
	if exitRow {
		price = "30.00"
		seat.Disclosures = []string{"Must be willing and able to help in an emergency"}
	}
	for _, p := range passengers {
		if p.Type == flights.PassengerInfant {
			continue // on a lap: no seat
		}
		seat.Services = append(seat.Services, flights.SeatService{ID: newID("ase_fake"), PassengerID: p.ID, Amount: price, Currency: "USD"})
	}
	return seat
}

// addIncludedBags gives every passenger a carry-on on every flight, plus a
// checked bag in business and first.
func addIncludedBags(slices []flights.Slice, passengers []flights.OfferPassenger, cabin flights.Cabin) {
	for i := range slices {
		for j := range slices[i].Segments {
			var inc []flights.IncludedBag
			for _, p := range passengers {
				inc = append(inc, flights.IncludedBag{PassengerID: p.ID, Type: "carry_on", Quantity: 1})
				if cabin == flights.CabinBusiness || cabin == flights.CabinFirst {
					inc = append(inc, flights.IncludedBag{PassengerID: p.ID, Type: "checked", Quantity: 1})
				}
			}
			slices[i].Segments[j].IncludedBags = inc
		}
	}
}

// extraBags offers each passenger up to two checked bags (23 kg, $35.00
// each) per direction of travel.
func extraBags(slices []flights.Slice, passengers []flights.OfferPassenger) []flights.BagOption {
	var bags []flights.BagOption
	for _, sl := range slices {
		var segIDs []string
		for _, seg := range sl.Segments {
			segIDs = append(segIDs, seg.ID)
		}
		for _, p := range passengers {
			bags = append(bags, flights.BagOption{
				ID: newID("ase_fake"), Type: "checked", MaxWeightKg: 23,
				Amount: "35.00", Currency: "USD", MaxQuantity: 2,
				PassengerIDs: []string{p.ID}, SegmentIDs: segIDs,
			})
		}
	}
	return bags
}

func buildSlice(plan flightPlan, origin, destination string, date time.Time) flights.Slice {
	total := flightTime(origin, destination)
	depart := date.Add(plan.depart)

	if plan.via == "" {
		return flights.Slice{
			Origin:      origin,
			Destination: destination,
			Duration:    total,
			Segments: []flights.Segment{
				segment(plan.airline, 100, origin, destination, depart, total),
			},
		}
	}

	// A connection: two legs of roughly half the flight time plus a layover.
	leg := (total/2 + 30*time.Minute).Round(5 * time.Minute)
	layover := 1*time.Hour + 10*time.Minute
	first := segment(plan.airline, 200, origin, plan.via, depart, leg)
	second := segment(plan.airline, 201, plan.via, destination, first.ArrivingAt.Add(layover), leg)
	return flights.Slice{
		Origin:      origin,
		Destination: destination,
		Duration:    second.ArrivingAt.Sub(depart),
		Segments:    []flights.Segment{first, second},
	}
}

func segment(a airline, number int, origin, destination string, depart time.Time, d time.Duration) flights.Segment {
	return flights.Segment{
		ID:           newID("seg_fake"),
		Airline:      a.name,
		FlightNumber: fmt.Sprintf("%s%d", a.code, number),
		Origin:       origin,
		Destination:  destination,
		DepartingAt:  depart,
		ArrivingAt:   depart.Add(d),
	}
}

// routeHash gives the same number for a route in either direction.
func routeHash(a, b string) uint32 {
	if a > b {
		a, b = b, a
	}
	h := fnv.New32a()
	h.Write([]byte(a + b))
	return h.Sum32()
}

// flightTime is a stable made-up direct flight time between 1h and 12h.
func flightTime(origin, destination string) time.Duration {
	minutes := 60 + int(routeHash(origin, destination)%132)*5
	return time.Duration(minutes) * time.Minute
}

// fareMinorUnits is the price per adult in cents. Money is kept in whole
// minor units so no floats are involved.
func fareMinorUnits(origin, destination string, cabin flights.Cabin, slices, option int) int64 {
	base := int64(4000 + routeHash(origin, destination)%30000) // $40.00 to $339.99
	base += int64(option) * 1750
	multiplier := map[flights.Cabin]int64{
		flights.CabinEconomy:        1,
		flights.CabinPremiumEconomy: 2,
		flights.CabinBusiness:       4,
		flights.CabinFirst:          7,
	}[cabin]
	return base * multiplier * int64(slices)
}

// fakePrice splits a fake total into fare and taxes. The names are generic
// because the fake doesn't know which country an airport is in. Per taxed
// passenger, per flight: a security fee, an airport charge and a fuel
// surcharge; then a government tax of 10% of the fare. Fare plus taxes is
// exactly the total, and so are the lines. If the fees would come to more
// than the total, it gives no breakdown.
func fakePrice(total int64, taxed int, slices []flights.Slice) flights.PriceBreakdown {
	flightsFlown := 0
	for _, sl := range slices {
		flightsFlown += len(sl.Segments)
	}
	per := int64(taxed * flightsFlown)
	security, airport, fuel := 560*per, 450*per, 1200*per
	rest := total - security - airport - fuel
	if rest <= 0 {
		return flights.PriceBreakdown{}
	}
	base := rest * 10 / 11 // rest = base + 10% of base
	government := rest - base
	tax := security + airport + fuel + government
	return flights.PriceBreakdown{
		BaseAmount: formatMinorUnits(base), BaseCurrency: "USD",
		TaxAmount: formatMinorUnits(tax), TaxCurrency: "USD",
		Taxes: []flights.TaxLine{
			{Code: "XG", Name: "Government passenger tax", Amount: formatMinorUnits(government), Currency: "USD"},
			{Code: "XS", Name: "Security fee", Amount: formatMinorUnits(security), Currency: "USD"},
			{Code: "XA", Name: "Airport passenger charge", Amount: formatMinorUnits(airport), Currency: "USD"},
			{Code: "YQ", Name: "Airline fuel surcharge", Amount: formatMinorUnits(fuel), Currency: "USD", CarrierImposed: true},
		},
	}
}

// formatMinorUnits turns 12345 into "123.45".
func formatMinorUnits(v int64) string {
	return fmt.Sprintf("%d.%02d", v/100, v%100)
}

func newID(prefix string) string {
	return prefix + randomHex(10)
}

func randomHex(n int) string {
	b := make([]byte, n)
	// crypto/rand.Read never returns an error and never fails to fill b.
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x", b)
}
