package flights

import (
	"context"
	"errors"
	"fmt"
)

// BookingRequest asks to book one offer for the given passengers.
type BookingRequest struct {
	OfferID    string
	Passengers []PassengerDetails
	Bags       []BagSelection // extra bags; quantities above zero only
	Seats      []SeatChoice   // at most one per passenger per flight
	// The total the customer agreed to, bags and seats included. Book
	// refuses if the current total is different.
	ExpectedAmount   string
	ExpectedCurrency string
}

// OrderRequest is a fully checked booking, ready for a provider to place.
// Only Book should build one.
type OrderRequest struct {
	Offer      Offer // just fetched
	Passengers []PassengerDetails
	Bags       []BagSelection
	Seats      []OrderSeat
	Amount     string // exactly what to pay, in Offer.TotalCurrency
}

// OrderSeat is a chosen seat and the service that books it.
type OrderSeat struct {
	SeatChoice
	Service SeatService
}

// ErrOrderPriceChanged means the provider refused an order because its price
// had changed. Nothing was booked.
var ErrOrderPriceChanged = errors.New("order refused: price changed")

// PriceChangedError means the current total (offer plus chosen bags and
// seats) differs from the total the customer saw. Nothing was booked.
type PriceChangedError struct {
	Total    string // the current total for the same choices
	Currency string
}

func (e *PriceChangedError) Error() string {
	return fmt.Sprintf("price changed to %s %s", e.Currency, e.Total)
}

// Book books an offer. It fetches the offer (and seat maps, if seats were
// chosen) once more, checks the seats, the passengers and that the total is
// still the one the customer agreed to, then has p place the order.
//
// It places at most one order and never retries. After ErrOutcomeUnknown the
// order may exist, so the caller must not try again blindly.
func Book(ctx context.Context, p Provider, req BookingRequest) (Booking, error) {
	order, err := prepareOrder(ctx, p, req)
	if err != nil {
		return Booking{}, fmt.Errorf("book: %w", err)
	}
	booking, err := p.PlaceOrder(ctx, order)
	if errors.Is(err, ErrOrderPriceChanged) {
		err = explainRefusal(ctx, p, req, err)
	}
	if err != nil {
		return Booking{}, fmt.Errorf("book: %w", err)
	}
	return booking, nil
}

// prepareOrder checks req against the provider's current offer and seat maps.
func prepareOrder(ctx context.Context, p Provider, req BookingRequest) (OrderRequest, error) {
	offer, err := p.GetOffer(ctx, req.OfferID)
	if err != nil {
		return OrderRequest{}, fmt.Errorf("refresh offer: %w", err)
	}
	var services []SeatService
	if len(req.Seats) > 0 {
		maps, err := p.SeatMaps(ctx, offer)
		if err != nil {
			return OrderRequest{}, fmt.Errorf("refresh seat maps: %w", err)
		}
		if services, err = ResolveSeats(maps, req.Seats); err != nil {
			return OrderRequest{}, fmt.Errorf("check seats: %w", err)
		}
	}

	// This is also where a bag or seat in another currency stops the booking.
	if err := CheckPrice(offer, req.Bags, services, req.ExpectedAmount, req.ExpectedCurrency); err != nil {
		return OrderRequest{}, err
	}
	// Pay the provider's current prices, never the amount from the request.
	total, err := Total(offer, req.Bags, services)
	if err != nil {
		return OrderRequest{}, err
	}

	if len(req.Passengers) != len(offer.Passengers) {
		return OrderRequest{}, fmt.Errorf("got %d passengers, offer has %d", len(req.Passengers), len(offer.Passengers))
	}
	for i, pd := range req.Passengers {
		if pd.ID != offer.Passengers[i].ID {
			return OrderRequest{}, fmt.Errorf("passenger %d id doesn't match the offer", i)
		}
	}

	order := OrderRequest{Offer: offer, Passengers: req.Passengers, Bags: req.Bags, Amount: total}
	for i, c := range req.Seats {
		order.Seats = append(order.Seats, OrderSeat{SeatChoice: c, Service: services[i]})
	}
	return order, nil
}

// explainRefusal checks everything again after the provider refused an order
// on price. If that shows what the customer should know (a new total, a lost
// seat, an offer that's gone), it returns that. Otherwise, including when the
// check itself fails, it returns the refusal.
func explainRefusal(ctx context.Context, p Provider, req BookingRequest, refusal error) error {
	_, err := prepareOrder(ctx, p, req)
	var changed *PriceChangedError
	if errors.As(err, &changed) || errors.Is(err, ErrSeatUnavailable) || errors.Is(err, ErrOfferNotFound) ||
		errors.Is(err, ErrUnsupportedOffer) || errors.Is(err, ErrCurrencyMismatch) {
		return err
	}
	return refusal
}
