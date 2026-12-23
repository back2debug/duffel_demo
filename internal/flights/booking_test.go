package flights

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
)

// memProvider holds one offer and its seat maps. onOrder, if set, runs when
// an order is placed and decides its result, so a test can also change the
// offer or maps at that moment.
type memProvider struct {
	offer    Offer
	maps     []SeatMap
	offerErr error
	mapsErr  error
	onOrder  func(p *memProvider) error
	mapCalls int
	orders   []OrderRequest
}

func (p *memProvider) Search(context.Context, SearchRequest) ([]Offer, error) {
	return []Offer{p.offer}, nil
}

func (p *memProvider) GetOffer(context.Context, string) (Offer, error) { return p.offer, p.offerErr }

func (p *memProvider) SeatMaps(context.Context, Offer) ([]SeatMap, error) {
	p.mapCalls++
	return p.maps, p.mapsErr
}

func (p *memProvider) PlaceOrder(_ context.Context, req OrderRequest) (Booking, error) {
	p.orders = append(p.orders, req)
	if p.onOrder != nil {
		if err := p.onOrder(p); err != nil {
			return Booking{}, err
		}
	}
	return Booking{ID: "ord_1", TotalAmount: req.Amount}, nil
}

// newBooking is a request that succeeds: one bag, and seat 1A for the first
// of two passengers.
func newBooking() (*memProvider, BookingRequest) {
	offer := bagOffer()
	offer.ID = "off_1"
	offer.Passengers = []OfferPassenger{{ID: "pas_a", Type: PassengerAdult}, {ID: "pas_b", Type: PassengerAdult}}
	offer.Slices = []Slice{{Segments: []Segment{{ID: "seg_1", DepartingAt: day(2027, 4, 1)}}}}
	adult := func(id string) PassengerDetails {
		return PassengerDetails{ID: id, BornOn: day(1990, 1, 1), Email: "test@example.com", PhoneNumber: "+442080160508"}
	}
	return &memProvider{offer: offer, maps: []SeatMap{testSeatMap()}}, BookingRequest{
		OfferID:          "off_1",
		Passengers:       []PassengerDetails{adult("pas_a"), adult("pas_b")},
		Bags:             []BagSelection{{"ase_a", 1}},
		Seats:            []SeatChoice{{"pas_a", "seg_1", "1A"}},
		ExpectedAmount:   "494.4", // 454.40 + 20.00 bag + 20.00 seat
		ExpectedCurrency: "USD",
	}
}

func TestBookPlacesCheckedOrder(t *testing.T) {
	p, req := newBooking()
	booking, err := Book(context.Background(), p, req)
	if err != nil {
		t.Fatal(err)
	}
	if booking.ID != "ord_1" || len(p.orders) != 1 {
		t.Fatalf("booking %+v, %d orders", booking, len(p.orders))
	}
	want := OrderRequest{
		Offer: p.offer, Passengers: req.Passengers, Bags: req.Bags,
		Seats: []OrderSeat{{
			SeatChoice: req.Seats[0],
			Service:    SeatService{ID: "ase_1a", PassengerID: "pas_a", Amount: "20.00", Currency: "USD"},
		}},
		Amount: "494.40", // from the provider's prices, not the request's "494.4"
	}
	if !reflect.DeepEqual(p.orders[0], want) {
		t.Errorf("order\n got %+v\nwant %+v", p.orders[0], want)
	}
}

func TestBookWithoutSeatsSkipsMaps(t *testing.T) {
	p, req := newBooking()
	p.mapsErr = errors.New("maps down")
	req.Seats, req.ExpectedAmount = nil, "474.40"
	if _, err := Book(context.Background(), p, req); err != nil {
		t.Fatal(err)
	}
	if p.mapCalls != 0 {
		t.Errorf("fetched seat maps %d times", p.mapCalls)
	}
}

func isPriceChange(total string) func(error) bool {
	return func(err error) bool {
		var r *RefusedError
		return errors.As(err, &r) && r.Quote.Rejected() == nil && r.Quote.Total == total && len(r.Quote.SeatMaps) == 1
	}
}

// isRefused means a choice was rejected for reason, with a fresh quote.
func isRefused(reason error) func(error) bool {
	return func(err error) bool {
		var r *RefusedError
		return errors.As(err, &r) && errors.Is(err, reason) && r.Quote.Offer.ID == "off_1"
	}
}

func is(target error) func(error) bool {
	return func(err error) bool { return errors.Is(err, target) }
}

func anyError(err error) bool { return err != nil }

// Every check that fails must stop the booking before an order is placed.
func TestBookRefusesBeforeOrdering(t *testing.T) {
	broken := errors.New("provider down")
	tests := []struct {
		name   string
		change func(p *memProvider, req *BookingRequest)
		want   func(error) bool
	}{
		{"total moved", func(p *memProvider, _ *BookingRequest) { p.offer.TotalAmount = "460.00" }, isPriceChange("500.00")},
		{"total moved, no seats", func(p *memProvider, r *BookingRequest) { p.offer.TotalAmount, r.Seats = "460.00", nil }, isPriceChange("480.00")},
		{"seat taken", func(p *memProvider, _ *BookingRequest) { p.maps = nil }, isRefused(ErrSeatUnavailable)},
		{"bag gone", func(p *memProvider, _ *BookingRequest) { p.offer.Bags = nil }, isRefused(ErrBagUnavailable)},
		{"offer gone", func(p *memProvider, _ *BookingRequest) { p.offerErr = ErrOfferNotFound }, is(ErrOfferNotFound)},
		{"seat maps fail", func(p *memProvider, _ *BookingRequest) { p.mapsErr = broken }, isRefused(ErrSeatUnchecked)},
		{"bag in another currency", func(_ *memProvider, r *BookingRequest) { r.Bags = []BagSelection{{"ase_gbp", 1}} }, isRefused(ErrCurrencyMismatch)},
		{"too few passengers", func(_ *memProvider, r *BookingRequest) { r.Passengers = r.Passengers[:1] }, anyError},
		{"passengers swapped", func(_ *memProvider, r *BookingRequest) {
			r.Passengers[0], r.Passengers[1] = r.Passengers[1], r.Passengers[0]
		}, anyError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, req := newBooking()
			tt.change(p, &req)
			if _, err := Book(context.Background(), p, req); !tt.want(err) {
				t.Errorf("err = %v", err)
			}
			if len(p.orders) != 0 {
				t.Errorf("placed %d orders, want none", len(p.orders))
			}
		})
	}
}

// When the provider refuses on price, Book finds out why. It never orders
// again, and other failures are passed on without another look.
func TestBookOrderFails(t *testing.T) {
	refusal := fmt.Errorf("refused: %w", ErrOrderPriceChanged)
	tests := []struct {
		name    string
		onOrder func(p *memProvider) error
		want    func(error) bool
	}{
		{"total moved", func(p *memProvider) error { p.offer.TotalAmount = "460.00"; return refusal }, isPriceChange("500.00")},
		{"seat lost", func(p *memProvider) error { p.maps = nil; return refusal }, isRefused(ErrSeatUnavailable)},
		{"offer gone", func(p *memProvider) error { p.offerErr = ErrOfferNotFound; return refusal }, is(ErrOfferNotFound)},
		{"total looks the same", func(*memProvider) error { return refusal }, is(refusal)},
		{"second look fails", func(p *memProvider) error { p.offerErr = errors.New("network"); return refusal }, is(refusal)},
		{"outcome unknown", func(p *memProvider) error { p.offer.TotalAmount = "460.00"; return ErrOutcomeUnknown }, is(ErrOutcomeUnknown)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, req := newBooking()
			p.onOrder = tt.onOrder
			if _, err := Book(context.Background(), p, req); !tt.want(err) {
				t.Errorf("err = %v", err)
			}
			if len(p.orders) != 1 {
				t.Errorf("placed %d orders, want exactly 1", len(p.orders))
			}
		})
	}
}

// TestLapInfantsOnly: an offer that prices a baby as a child, with their own
// seat, is dropped. An older child priced as an adult is fine.
func TestLapInfantsOnly(t *testing.T) {
	one, sixteen := 1, 16
	offer := func(id string, ps ...OfferPassenger) Offer { return Offer{ID: id, Passengers: ps} }
	adult := OfferPassenger{Type: PassengerAdult}
	got := lapInfantsOnly([]Offer{
		offer("lap", adult, OfferPassenger{Type: PassengerInfant, Age: &one}),
		offer("own seat", adult, OfferPassenger{Type: PassengerChild, Age: &one}),
		offer("teen as adult", adult, OfferPassenger{Type: PassengerAdult, Age: &sixteen}),
	})
	var ids []string
	for _, o := range got {
		ids = append(ids, o.ID)
	}
	if !reflect.DeepEqual(ids, []string{"lap", "teen as adult"}) {
		t.Errorf("kept %v", ids)
	}
}
