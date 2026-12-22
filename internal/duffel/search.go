package duffel

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"duffel_demo/internal/flights"
)

// supplierTimeout is how long Duffel waits for airlines, in milliseconds.
// Duffel accepts 2000 to 60000; it must stay below requestTimeout.
const supplierTimeout = "10000"

// Request body for POST /air/offer_requests (inside "data").

type offerRequestBody struct {
	Slices     []sliceRequest     `json:"slices"`
	Passengers []passengerRequest `json:"passengers"`
	CabinClass string             `json:"cabin_class"`
}

type sliceRequest struct {
	Origin        string `json:"origin"`
	Destination   string `json:"destination"`
	DepartureDate string `json:"departure_date"` // YYYY-MM-DD
	// Local departure time range, e.g. {"from":"00:00","to":"11:59"}. Not
	// every airline honours it, so results are filtered again afterwards.
	DepartureTime *timeRange `json:"departure_time,omitempty"`
}

type timeRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

func newTimeRange(w flights.TimeWindow) *timeRange {
	if w.Any() {
		return nil
	}
	return &timeRange{From: w.From, To: w.To}
}

// passengerRequest is an adult by type, or a child or infant by age. Duffel
// takes one or the other, never both.
type passengerRequest struct {
	Type string `json:"type,omitempty"`
	Age  *int   `json:"age,omitempty"` // a pointer, so that 0 is sent
}

// Response "data" for POST /air/offer_requests. Only the fields the app
// uses are listed; encoding/json ignores the rest.

type offerRequestResponse struct {
	ID     string      `json:"id"`
	Offers []offerJSON `json:"offers"`
}

type offerJSON struct {
	ID            string `json:"id"`
	TotalAmount   string `json:"total_amount"`   // decimal string, e.g. "45.00"
	TotalCurrency string `json:"total_currency"` // e.g. "USD"
	BaseAmount    string `json:"base_amount"`
	BaseCurrency  string `json:"base_currency"`
	TaxAmount     string `json:"tax_amount"` // nullable
	TaxCurrency   string `json:"tax_currency"`
	// The airline's itemised taxes. Only GET /air/offers/{id} returns it.
	TaxBreakdown []taxJSON `json:"tax_breakdown"`
	Owner        struct {
		Name     string `json:"name"`
		IATACode string `json:"iata_code"`
	} `json:"owner"`
	Passengers []struct {
		ID   string `json:"id"`
		Type string `json:"type"` // adult, child or infant_without_seat
		Age  *int   `json:"age"`  // as searched for; null for an adult
	} `json:"passengers"`
	Slices []sliceJSON `json:"slices"`

	AvailableServices                  []serviceJSON `json:"available_services"`
	ExpiresAt                          string        `json:"expires_at"` // UTC, e.g. "2020-01-17T10:42:14.545Z"
	PassengerIdentityDocumentsRequired bool          `json:"passenger_identity_documents_required"`
}

type sliceJSON struct {
	Origin      placeJSON     `json:"origin"`
	Destination placeJSON     `json:"destination"`
	Duration    string        `json:"duration"` // ISO 8601, e.g. "PT7H25M"; may be null
	Segments    []segmentJSON `json:"segments"`
}

type segmentJSON struct {
	ID                           string      `json:"id"`
	DepartingAt                  string      `json:"departing_at"` // local airport time, no offset
	ArrivingAt                   string      `json:"arriving_at"`
	Origin                       placeJSON   `json:"origin"`
	Destination                  placeJSON   `json:"destination"`
	MarketingCarrier             carrierJSON `json:"marketing_carrier"`
	MarketingCarrierFlightNumber string      `json:"marketing_carrier_flight_number"`
	OperatingCarrier             carrierJSON `json:"operating_carrier"`
	Passengers                   []struct {
		PassengerID string `json:"passenger_id"`
		CabinClass  string `json:"cabin_class"`
		Seat        *struct {
			Designator string `json:"designator"` // orders only, e.g. "28C"
		} `json:"seat"`
		// Bags already included in the fare.
		Baggages []struct {
			Type     string `json:"type"` // "checked" or "carry_on"
			Quantity int    `json:"quantity"`
		} `json:"baggages"`
	} `json:"passengers"`
}

// serviceJSON is one entry of an offer's available_services (only returned
// with ?return_available_services=true) or of an order's services.
type serviceJSON struct {
	ID              string   `json:"id"`
	Type            string   `json:"type"` // "baggage" or "seat"
	TotalAmount     string   `json:"total_amount"`
	TotalCurrency   string   `json:"total_currency"`
	MaximumQuantity int      `json:"maximum_quantity"` // offers only
	Quantity        int      `json:"quantity"`         // orders only
	PassengerIDs    []string `json:"passenger_ids"`
	SegmentIDs      []string `json:"segment_ids"`
	Metadata        struct {
		Type            string `json:"type"` // "checked" or "carry_on"
		MaximumWeightKg *int   `json:"maximum_weight_kg"`
		Designator      string `json:"designator"` // seat services, if given
	} `json:"metadata"`
}

type placeJSON struct {
	IATACode string `json:"iata_code"`
}

type carrierJSON struct {
	Name     string `json:"name"`
	IATACode string `json:"iata_code"`
}

// Search creates an offer request and returns its offers. An offer that
// can't be mapped cleanly is left out and logged, rather than shown wrong.
func (c *Client) Search(ctx context.Context, req flights.SearchRequest) ([]flights.Offer, error) {
	body := offerRequestBody{
		Slices: []sliceRequest{{
			Origin:        req.Origin,
			Destination:   req.Destination,
			DepartureDate: req.DepartureDate.Format(time.DateOnly),
			DepartureTime: newTimeRange(req.DepartureTime),
		}},
		CabinClass: string(req.Cabin),
	}
	if !req.ReturnDate.IsZero() {
		body.Slices = append(body.Slices, sliceRequest{
			Origin:        req.Destination,
			Destination:   req.Origin,
			DepartureDate: req.ReturnDate.Format(time.DateOnly),
			DepartureTime: newTimeRange(req.ReturnTime),
		})
	}
	// Adults first, so the offer's passengers start with them.
	for range req.Adults {
		body.Passengers = append(body.Passengers, passengerRequest{Type: "adult"})
	}
	for _, age := range req.Ages {
		body.Passengers = append(body.Passengers, passengerRequest{Age: &age})
	}

	query := url.Values{
		"return_offers":    {"true"},
		"supplier_timeout": {supplierTimeout},
	}
	var resp offerRequestResponse
	if status, err := c.do(ctx, requestTimeout, "POST", "/air/offer_requests", query, body, &resp); err != nil {
		if isTimeout(status, err) {
			return nil, fmt.Errorf("search offers: %w: %w", flights.ErrTimeout, err)
		}
		return nil, fmt.Errorf("search offers: %w", err)
	}

	offers := make([]flights.Offer, 0, len(resp.Offers))
	for _, o := range resp.Offers {
		offer, err := mapOffer(o)
		if err != nil {
			c.log.WarnContext(ctx, "skipping offer", "offer_id", o.ID, "offer_request_id", resp.ID, "err", err)
			continue
		}
		offers = append(offers, offer)
	}
	return offers, nil
}

var (
	idPattern       = regexp.MustCompile(`^[a-z]{3}_[A-Za-z0-9]{1,64}$`)
	offerIDPattern  = regexp.MustCompile(`^off_[A-Za-z0-9]{1,64}$`)
	amountPattern   = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

var passengerTypes = map[string]flights.PassengerType{
	"adult":               flights.PassengerAdult,
	"child":               flights.PassengerChild,
	"infant_without_seat": flights.PassengerInfant,
}

// Duffel's segment times are local to each airport and carry no offset.
const localTimeLayout = "2006-01-02T15:04:05"

// mapOffer turns Duffel's offer JSON into the app's own type.
func mapOffer(o offerJSON) (flights.Offer, error) {
	if !offerIDPattern.MatchString(o.ID) {
		return flights.Offer{}, fmt.Errorf("bad offer id %q", o.ID)
	}
	if !amountPattern.MatchString(o.TotalAmount) || !currencyPattern.MatchString(o.TotalCurrency) {
		return flights.Offer{}, fmt.Errorf("bad price %q %q", o.TotalAmount, o.TotalCurrency)
	}
	if len(o.Slices) == 0 || len(o.Passengers) == 0 {
		return flights.Offer{}, fmt.Errorf("offer has %d slices and %d passengers", len(o.Slices), len(o.Passengers))
	}

	offer := flights.Offer{
		ID:            o.ID,
		Airline:       o.Owner.Name,
		TotalAmount:   o.TotalAmount,
		TotalCurrency: o.TotalCurrency,
	}
	for _, p := range o.Passengers {
		if !idPattern.MatchString(p.ID) {
			return flights.Offer{}, fmt.Errorf("bad passenger id %q", p.ID)
		}
		t, ok := passengerTypes[p.Type]
		if !ok {
			return flights.Offer{}, fmt.Errorf("passenger %s has unknown type %q", p.ID, p.Type)
		}
		if p.Age != nil && (*p.Age < 0 || *p.Age > 17) {
			return flights.Offer{}, fmt.Errorf("passenger %s has age %d", p.ID, *p.Age)
		}
		offer.Passengers = append(offer.Passengers, flights.OfferPassenger{ID: p.ID, Type: t, Age: p.Age})
	}
	for i, s := range o.Slices {
		slice, err := mapSlice(s)
		if err != nil {
			return flights.Offer{}, fmt.Errorf("slice %d: %w", i, err)
		}
		offer.Slices = append(offer.Slices, slice)
	}

	// Fare and taxes, for display. Malformed tax lines are dropped, not
	// fatal: they never affect what is paid.
	offer.Price, _ = mapPrice(o.BaseAmount, o.BaseCurrency, o.TaxAmount, o.TaxCurrency, o.TaxBreakdown)

	// The cabin booked, from the first segment. Mixed-cabin trips show the first.
	if ps := o.Slices[0].Segments[0].Passengers; len(ps) > 0 {
		offer.Cabin = flights.Cabin(ps[0].CabinClass)
	}
	return offer, nil
}

func mapSlice(s sliceJSON) (flights.Slice, error) {
	if len(s.Segments) == 0 {
		return flights.Slice{}, fmt.Errorf("no segments")
	}
	slice := flights.Slice{
		Origin:      s.Origin.IATACode,
		Destination: s.Destination.IATACode,
	}
	if s.Duration != "" {
		d, err := parseISODuration(s.Duration)
		if err != nil {
			return flights.Slice{}, err
		}
		slice.Duration = d
	}
	for i, seg := range s.Segments {
		dep, err := time.Parse(localTimeLayout, seg.DepartingAt)
		if err != nil {
			return flights.Slice{}, fmt.Errorf("segment %d departing_at: %w", i, err)
		}
		arr, err := time.Parse(localTimeLayout, seg.ArrivingAt)
		if err != nil {
			return flights.Slice{}, fmt.Errorf("segment %d arriving_at: %w", i, err)
		}
		var included []flights.IncludedBag
		for _, p := range seg.Passengers {
			for _, b := range p.Baggages {
				if b.Quantity > 0 {
					included = append(included, flights.IncludedBag{PassengerID: p.PassengerID, Type: b.Type, Quantity: b.Quantity})
				}
			}
		}
		slice.Segments = append(slice.Segments, flights.Segment{
			ID:               seg.ID,
			IncludedBags:     included,
			Airline:          seg.MarketingCarrier.Name,
			OperatingAirline: seg.OperatingCarrier.Name,
			FlightNumber:     seg.MarketingCarrier.IATACode + seg.MarketingCarrierFlightNumber,
			Origin:           seg.Origin.IATACode,
			Destination:      seg.Destination.IATACode,
			DepartingAt:      dep,
			ArrivingAt:       arr,
		})
	}
	return slice, nil
}

var isoDurationPattern = regexp.MustCompile(`^P(?:([0-9]+)D)?(?:T(?:([0-9]+)H)?(?:([0-9]+)M)?(?:([0-9]+)S)?)?$`)

// parseISODuration reads the ISO 8601 durations Duffel uses, such as
// "PT02H26M" or "P1DT2H". Years, months and weeks aren't used for flights.
func parseISODuration(s string) (time.Duration, error) {
	m := isoDurationPattern.FindStringSubmatch(s)
	if m == nil || s == "P" || s == "PT" {
		return 0, fmt.Errorf("bad duration %q", s)
	}
	units := []time.Duration{24 * time.Hour, time.Hour, time.Minute, time.Second}
	var total time.Duration
	for i, unit := range units {
		if m[i+1] == "" {
			continue
		}
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return 0, fmt.Errorf("bad duration %q: %w", s, err)
		}
		total += time.Duration(n) * unit
	}
	return total, nil
}

var serviceIDPattern = regexp.MustCompile(`^ase_[A-Za-z0-9]{1,64}$`)

// mapBags picks the extra bags out of an offer's available_services. A bag
// that doesn't make sense (bad price, or for a passenger or flight not on
// the offer) is left out, with the reason in skipped, so it can't be booked.
// Other service types are ignored here.
func mapBags(services []serviceJSON, offer flights.Offer) (bags []flights.BagOption, skipped []string) {
	passengers := make(map[string]bool)
	for _, p := range offer.Passengers {
		passengers[p.ID] = true
	}
	segments := make(map[string]bool)
	for _, sl := range offer.Slices {
		for _, seg := range sl.Segments {
			segments[seg.ID] = true
		}
	}
	allKnown := func(ids []string, known map[string]bool) bool {
		for _, id := range ids {
			if !known[id] {
				return false
			}
		}
		return len(ids) > 0
	}

	for _, s := range services {
		if s.Type != "baggage" {
			continue
		}
		switch {
		case !serviceIDPattern.MatchString(s.ID):
			skipped = append(skipped, fmt.Sprintf("bad service id %q", s.ID))
		case !amountPattern.MatchString(s.TotalAmount) || !currencyPattern.MatchString(s.TotalCurrency):
			skipped = append(skipped, fmt.Sprintf("%s: bad price %q %q", s.ID, s.TotalAmount, s.TotalCurrency))
		case s.MaximumQuantity < 1:
			skipped = append(skipped, fmt.Sprintf("%s: maximum_quantity %d", s.ID, s.MaximumQuantity))
		case !allKnown(s.PassengerIDs, passengers):
			skipped = append(skipped, fmt.Sprintf("%s: passenger_ids not on the offer", s.ID))
		case !allKnown(s.SegmentIDs, segments):
			skipped = append(skipped, fmt.Sprintf("%s: segment_ids not on the offer", s.ID))
		default:
			bag := flights.BagOption{
				ID:           s.ID,
				Type:         s.Metadata.Type,
				Amount:       s.TotalAmount,
				Currency:     s.TotalCurrency,
				MaxQuantity:  s.MaximumQuantity,
				PassengerIDs: s.PassengerIDs,
				SegmentIDs:   s.SegmentIDs,
			}
			if s.Metadata.MaximumWeightKg != nil {
				bag.MaxWeightKg = *s.Metadata.MaximumWeightKg
			}
			bags = append(bags, bag)
		}
	}
	return bags, skipped
}
