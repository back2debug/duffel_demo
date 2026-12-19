package duffel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"duffel_demo/internal/flights"
)

// Request body for POST /air/orders (inside "data").

type orderBody struct {
	Type           string           `json:"type"` // "instant": book and pay now
	SelectedOffers []string         `json:"selected_offers"`
	Services       []orderService   `json:"services,omitempty"` // extra bags and seats
	Payments       []paymentJSON    `json:"payments"`
	Passengers     []orderPassenger `json:"passengers"`
}

type orderService struct {
	ID       string `json:"id"` // an available_services id, "ase_..."
	Quantity int    `json:"quantity"`
}

type paymentJSON struct {
	Type     string `json:"type"` // "balance": pay from the Duffel account balance
	Currency string `json:"currency"`
	Amount   string `json:"amount"`
}

type orderPassenger struct {
	ID          string `json:"id"` // from the offer, never made up
	Title       string `json:"title"`
	GivenName   string `json:"given_name"`
	FamilyName  string `json:"family_name"`
	BornOn      string `json:"born_on"` // YYYY-MM-DD
	Gender      string `json:"gender"`
	Email       string `json:"email"`
	PhoneNumber string `json:"phone_number"`
}

// Response "data" for POST /air/orders.

type orderJSON struct {
	ID               string    `json:"id"`
	BookingReference string    `json:"booking_reference"`
	TotalAmount      string    `json:"total_amount"`
	TotalCurrency    string    `json:"total_currency"`
	TaxAmount        string    `json:"tax_amount"` // flights only; nullable
	TaxCurrency      string    `json:"tax_currency"`
	TaxBreakdown     []taxJSON `json:"tax_breakdown"`
	Passengers       []struct {
		ID         string `json:"id"`
		Title      string `json:"title"`
		GivenName  string `json:"given_name"`
		FamilyName string `json:"family_name"`
	} `json:"passengers"`
	Slices   []sliceJSON   `json:"slices"`
	Services []serviceJSON `json:"services"` // booked bags and seats; bags aren't in baggages[]
}

// GetOffer fetches the offer again from Duffel, so its price is current.
func (c *Client) GetOffer(ctx context.Context, offerID string) (flights.Offer, error) {
	offer, err := c.getOffer(ctx, offerID)
	if err != nil {
		return flights.Offer{}, fmt.Errorf("get offer: %w", err)
	}
	return offer, nil
}

func (c *Client) getOffer(ctx context.Context, offerID string) (flights.Offer, error) {
	if !offerIDPattern.MatchString(offerID) {
		return flights.Offer{}, fmt.Errorf("bad offer id: %w", flights.ErrOfferNotFound)
	}

	var o offerJSON
	// PathEscape keeps the ID inside one path segment, whatever it contains.
	// return_available_services adds the extra bags for sale.
	query := url.Values{"return_available_services": {"true"}}
	_, err := c.do(ctx, requestTimeout, "GET", "/air/offers/"+url.PathEscape(offerID), query, nil, &o)
	if err != nil {
		if offerGone(err) {
			return flights.Offer{}, fmt.Errorf("%w: %w", flights.ErrOfferNotFound, err)
		}
		return flights.Offer{}, err
	}

	// Duffel recommends checking expires_at before booking.
	expires, err := time.Parse(time.RFC3339Nano, o.ExpiresAt)
	if err != nil {
		return flights.Offer{}, fmt.Errorf("offer expires_at %q: %w", o.ExpiresAt, err)
	}
	if !c.now().Before(expires) {
		return flights.Offer{}, fmt.Errorf("offer expired at %s: %w", o.ExpiresAt, flights.ErrOfferNotFound)
	}
	if o.PassengerIdentityDocumentsRequired {
		return flights.Offer{}, fmt.Errorf("offer needs passport details: %w", flights.ErrUnsupportedOffer)
	}

	offer, err := mapOffer(o)
	if err != nil {
		return flights.Offer{}, fmt.Errorf("map offer: %w", err)
	}
	var skipped []string
	offer.Bags, skipped = mapBags(o.AvailableServices, offer)
	for _, reason := range skipped {
		c.log.WarnContext(ctx, "skipping bag option", "offer_id", offer.ID, "reason", reason)
	}
	return offer, nil
}

// offerGone reports whether Duffel says the offer can't be booked any more.
func offerGone(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.Status == http.StatusNotFound ||
		apiErr.hasCode("offer_expired") || apiErr.hasCode("offer_no_longer_available")
}

// Book fetches the offer (and seat maps, if seats were chosen) once more,
// checks the total is still the one the customer saw, then creates an
// instant order paid from the Duffel balance.
//
// It never retries. If the outcome can't be known (timeout, dropped
// connection, 202 Accepted, or a 5xx other than 503) the error wraps
// flights.ErrOutcomeUnknown: the order may exist, so the caller must not try
// again blindly.
func (c *Client) Book(ctx context.Context, req flights.BookingRequest) (flights.Booking, error) {
	offer, seats, err := c.quote(ctx, req)
	if err != nil {
		return flights.Booking{}, fmt.Errorf("book: %w", err)
	}
	// The total from Duffel's prices now, for the bags and seats chosen. This
	// is also where a bag or seat in another currency stops the booking.
	if err := flights.CheckPrice(offer, req.Bags, seats, req.ExpectedAmount, req.ExpectedCurrency); err != nil {
		return flights.Booking{}, fmt.Errorf("book: %w", err)
	}
	total, err := flights.Total(offer, req.Bags, seats)
	if err != nil {
		return flights.Booking{}, fmt.Errorf("book: %w", err)
	}
	if len(req.Passengers) != len(offer.Passengers) {
		return flights.Booking{}, fmt.Errorf("book: got %d passengers, offer has %d", len(req.Passengers), len(offer.Passengers))
	}

	body := orderBody{
		Type:           "instant",
		SelectedOffers: []string{offer.ID},
		// Pay exactly what Duffel's current prices add up to.
		Payments: []paymentJSON{{Type: "balance", Currency: offer.TotalCurrency, Amount: total}},
	}
	for _, b := range req.Bags {
		body.Services = append(body.Services, orderService{ID: b.ID, Quantity: b.Quantity})
	}
	for _, s := range seats {
		body.Services = append(body.Services, orderService{ID: s.ID, Quantity: 1}) // a seat is always 1
	}
	for i, p := range req.Passengers {
		if p.ID != offer.Passengers[i].ID {
			return flights.Booking{}, fmt.Errorf("book: passenger %d id doesn't match the offer", i)
		}
		body.Passengers = append(body.Passengers, orderPassenger{
			ID:          p.ID,
			Title:       p.Title,
			GivenName:   p.GivenName,
			FamilyName:  p.FamilyName,
			BornOn:      p.BornOn.Format(time.DateOnly),
			Gender:      p.Gender,
			Email:       p.Email,
			PhoneNumber: p.PhoneNumber,
		})
	}

	var o orderJSON
	status, err := c.do(ctx, orderTimeout, "POST", "/air/orders", nil, body, &o)
	if err != nil {
		return flights.Booking{}, c.orderError(ctx, req, status, err)
	}
	if status == http.StatusAccepted {
		return flights.Booking{}, fmt.Errorf("create order: 202 Accepted, order still pending: %w", flights.ErrOutcomeUnknown)
	}

	booking, err := mapOrder(o)
	if err != nil {
		// Duffel said yes, but the reply doesn't make sense: the order exists.
		return flights.Booking{}, fmt.Errorf("create order: %w: %w", flights.ErrOutcomeUnknown, err)
	}
	return booking, nil
}

// quote fetches the offer, and the seat maps if seats were chosen, and
// finds each chosen seat's service. Everything comes fresh from Duffel, so a
// seat that has been taken since the customer saw it is caught here.
func (c *Client) quote(ctx context.Context, req flights.BookingRequest) (flights.Offer, []flights.SeatService, error) {
	offer, err := c.getOffer(ctx, req.OfferID)
	if err != nil {
		return flights.Offer{}, nil, fmt.Errorf("refresh offer: %w", err)
	}
	if len(req.Seats) == 0 {
		return offer, nil, nil
	}
	maps, err := c.seatMaps(ctx, offer)
	if err != nil {
		return flights.Offer{}, nil, fmt.Errorf("refresh seat maps: %w", err)
	}
	seats, err := flights.ResolveSeats(maps, req.Seats)
	if err != nil {
		return flights.Offer{}, nil, fmt.Errorf("check seats: %w", err)
	}
	return offer, seats, nil
}

// orderError explains a failed POST /air/orders. Only the first case can
// hide a real booking; every other case means Duffel made no order.
func (c *Client) orderError(ctx context.Context, req flights.BookingRequest, status int, err error) error {
	if outcomeUnknown(status, err) {
		return fmt.Errorf("create order: %w: %w", flights.ErrOutcomeUnknown, err)
	}
	var apiErr *APIError
	errors.As(err, &apiErr) // outcomeUnknown is false, so this is an *APIError
	switch {
	case apiErr.hasCode("insufficient_balance"):
		return fmt.Errorf("create order: %w: %w", flights.ErrInsufficientBalance, err)
	case apiErr.hasCode("price_changed"):
		// Duffel asks us to fetch the offer again. If its price really moved,
		// show the customer the new one; that's not a booking failure.
		fresh, seats, ferr := c.quote(ctx, req)
		if ferr == nil {
			if perr := flights.CheckPrice(fresh, req.Bags, seats, req.ExpectedAmount, req.ExpectedCurrency); perr != nil {
				return fmt.Errorf("create order: %w", perr)
			}
		}
		return fmt.Errorf("create order: %w", err)
	case offerGone(err):
		return fmt.Errorf("create order: %w: %w", flights.ErrOfferNotFound, err)
	}
	return fmt.Errorf("create order: %w", err)
}

// outcomeUnknown reports whether a failed order call might still have
// created an order. Only a 4xx or a 503 means Duffel definitely made none.
func outcomeUnknown(status int, err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		// No usable response: a timeout, a dropped connection, a body we
		// couldn't read, or a 2xx we couldn't decode.
		return true
	}
	if status == http.StatusServiceUnavailable {
		return false
	}
	return status >= 500
}

func mapOrder(o orderJSON) (flights.Booking, error) {
	if !idPattern.MatchString(o.ID) || o.BookingReference == "" {
		return flights.Booking{}, fmt.Errorf("order id %q, booking reference %q", o.ID, o.BookingReference)
	}
	b := flights.Booking{
		ID:               o.ID,
		BookingReference: o.BookingReference,
		TotalAmount:      o.TotalAmount,
		TotalCurrency:    o.TotalCurrency,
	}
	// The order's base_amount includes bags and seats, so only the tax is kept.
	b.Price, _ = mapPrice("", "", o.TaxAmount, o.TaxCurrency, o.TaxBreakdown)
	for _, p := range o.Passengers {
		b.Passengers = append(b.Passengers, flights.BookedPassenger{ID: p.ID, Title: p.Title, GivenName: p.GivenName, FamilyName: p.FamilyName})
	}
	for _, s := range o.Services {
		if s.Type != "baggage" {
			continue
		}
		bag := flights.BookedBag{
			Type:         s.Metadata.Type,
			Quantity:     s.Quantity,
			Amount:       s.TotalAmount,
			Currency:     s.TotalCurrency,
			PassengerIDs: s.PassengerIDs,
			SegmentIDs:   s.SegmentIDs,
		}
		if s.Metadata.MaximumWeightKg != nil {
			bag.MaxWeightKg = *s.Metadata.MaximumWeightKg
		}
		b.Bags = append(b.Bags, bag)
	}
	// Seat designators are on each segment's passengers; prices on services.
	designators := map[[2]string]string{} // segment, passenger → "28C"
	for _, sl := range o.Slices {
		for _, seg := range sl.Segments {
			for _, p := range seg.Passengers {
				if p.Seat != nil {
					designators[[2]string{seg.ID, p.PassengerID}] = p.Seat.Designator
				}
			}
		}
	}
	for _, s := range o.Services {
		if s.Type != "seat" || len(s.PassengerIDs) != 1 || len(s.SegmentIDs) != 1 {
			continue
		}
		seat := flights.BookedSeat{
			PassengerID: s.PassengerIDs[0],
			SegmentID:   s.SegmentIDs[0],
			Designator:  s.Metadata.Designator,
			Amount:      s.TotalAmount,
			Currency:    s.TotalCurrency,
		}
		if d := designators[[2]string{seat.SegmentID, seat.PassengerID}]; d != "" {
			seat.Designator = d
		}
		b.Seats = append(b.Seats, seat)
	}
	for i, s := range o.Slices {
		slice, err := mapSlice(s)
		if err != nil {
			return flights.Booking{}, fmt.Errorf("order slice %d: %w", i, err)
		}
		b.Slices = append(b.Slices, slice)
	}
	return b, nil
}
