// Package flights holds the app's own flight types and the Provider
// interface. Handlers depend only on this package, so the data source
// (fake or Duffel) can be swapped without touching the UI.
package flights

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Provider is a source of flight offers that can also create bookings.
type Provider interface {
	Search(ctx context.Context, req SearchRequest) ([]Offer, error)
	GetOffer(ctx context.Context, offerID string) (Offer, error)
	Book(ctx context.Context, req BookingRequest) (Booking, error)
	// SeatMaps returns one map per flight that has one. No maps is not an
	// error: seats aren't offered on every flight. The offer must come from
	// GetOffer in the same request: its flights and passengers are used to
	// check the maps, and it isn't fetched again.
	SeatMaps(ctx context.Context, offer Offer) ([]SeatMap, error)
}

// ErrOfferNotFound means the offer does not exist or has expired.
var ErrOfferNotFound = errors.New("offer not found")

// ErrUnsupportedOffer means the offer needs something this app doesn't
// collect, such as passport details.
var ErrUnsupportedOffer = errors.New("offer needs details this app doesn't collect")

// ErrOutcomeUnknown means a booking attempt ended without a clear answer
// (a timeout, a dropped connection, or a pending order). The booking may
// exist. Never retry automatically after this.
var ErrOutcomeUnknown = errors.New("booking outcome unknown")

// ErrTimeout means the provider (or the airlines behind it) took too long.
var ErrTimeout = errors.New("timed out")

// ErrInsufficientBalance means the account balance can't pay for the
// booking. Nothing was booked.
var ErrInsufficientBalance = errors.New("insufficient balance")

// Diagnostics is implemented by provider errors that carry details worth
// showing in small print: the provider's error code and request ID.
type Diagnostics interface {
	ErrorCode() string
	RequestID() string
}

// PriceChangedError means the current total (offer plus chosen bags and
// seats) differs from the total the customer saw. Nothing was booked. Offer
// is the fresh offer and Total its fresh total for the same choices.
type PriceChangedError struct {
	Offer Offer
	Total string
}

func (e *PriceChangedError) Error() string {
	return fmt.Sprintf("price changed to %s %s", e.Offer.TotalCurrency, e.Total)
}

// Cabin is one of Duffel's four cabin classes.
type Cabin string

const (
	CabinEconomy        Cabin = "economy"
	CabinPremiumEconomy Cabin = "premium_economy"
	CabinBusiness       Cabin = "business"
	CabinFirst          Cabin = "first"
)

// Cabins lists every valid cabin, in display order.
func Cabins() []Cabin {
	return []Cabin{CabinEconomy, CabinPremiumEconomy, CabinBusiness, CabinFirst}
}

// Label is the cabin's human-readable name.
func (c Cabin) Label() string {
	switch c {
	case CabinEconomy:
		return "Economy"
	case CabinPremiumEconomy:
		return "Premium economy"
	case CabinBusiness:
		return "Business"
	case CabinFirst:
		return "First"
	}
	return string(c)
}

// SearchRequest is a validated search. ReturnDate is zero for a one-way trip.
type SearchRequest struct {
	Origin        string // IATA airport code, upper case
	Destination   string
	DepartureDate time.Time
	ReturnDate    time.Time
	Adults        int
	Cabin         Cabin
	DepartureTime TimeWindow // outbound departure; zero for any time
	ReturnTime    TimeWindow // return departure; zero for any time
}

// Offer is a priced itinerary that can be booked.
type Offer struct {
	ID            string
	Airline       string // the airline selling the offer
	TotalAmount   string // decimal string, e.g. "123.45"; never a float
	TotalCurrency string // ISO 4217, e.g. "USD"
	Cabin         Cabin
	Slices        []Slice
	Passengers    []OfferPassenger
	Bags          []BagOption // extra bags for sale; empty if none
	Price         PriceBreakdown
}

// PriceBreakdown is how the airline splits a price into fare and taxes. It is
// for showing to the traveller only: it never decides what is paid. Any part
// can be missing.
type PriceBreakdown struct {
	BaseAmount   string // fare before tax for all passengers; "" if not given
	BaseCurrency string
	TaxAmount    string // tax for all passengers; "" if not given
	TaxCurrency  string
	// Taxes is the airline's itemisation of TaxAmount. It may list only part
	// of the tax, and each line has its own currency. Empty means no
	// itemisation was given, not that there is no tax.
	Taxes []TaxLine
}

// TaxLine is one tax, fee or charge in the airline's itemisation.
type TaxLine struct {
	Code           string // e.g. "US"
	Name           string // "" if the code isn't classified yet
	Amount         string
	Currency       string
	CarrierImposed bool // charged by the airline, not a government or airport
}

// BagOption is an extra bag that can be added to an offer.
type BagOption struct {
	ID           string // e.g. "ase_..."
	Type         string // "checked" or "carry_on"
	MaxWeightKg  int    // 0 if not given
	Amount       string // price of one bag, decimal string
	Currency     string
	MaxQuantity  int
	PassengerIDs []string // who the bag is for
	SegmentIDs   []string // which flights it covers
}

// BagSelection is how many of one BagOption the customer wants.
type BagSelection struct {
	ID       string
	Quantity int
}

// IncludedBag is baggage already in the fare for one passenger on one flight.
type IncludedBag struct {
	PassengerID string
	Type        string // "checked" or "carry_on"
	Quantity    int
}

// Slice is one direction of travel: outbound or return.
type Slice struct {
	Origin      string
	Destination string
	Duration    time.Duration
	Segments    []Segment
}

// Stops is the number of connections within the slice.
func (s Slice) Stops() int {
	if len(s.Segments) == 0 {
		return 0
	}
	return len(s.Segments) - 1
}

// DepartingAt is when the first segment leaves.
func (s Slice) DepartingAt() time.Time {
	if len(s.Segments) == 0 {
		return time.Time{}
	}
	return s.Segments[0].DepartingAt
}

// ArrivingAt is when the last segment lands.
func (s Slice) ArrivingAt() time.Time {
	if len(s.Segments) == 0 {
		return time.Time{}
	}
	return s.Segments[len(s.Segments)-1].ArrivingAt
}

// Segment is a single flight. Times are local to each airport, as Duffel
// gives them.
type Segment struct {
	ID               string // e.g. "seg_..."; bag options refer to it
	Airline          string // marketing carrier, which sells the flight
	OperatingAirline string // the airline that flies it; may differ
	FlightNumber     string // carrier code plus number, e.g. "ZZ123"
	Origin           string
	Destination      string
	DepartingAt      time.Time
	ArrivingAt       time.Time
	IncludedBags     []IncludedBag
}

// OfferPassenger is a passenger slot on an offer. The ID comes from the
// provider and must be sent back when booking.
type OfferPassenger struct {
	ID string
}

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

// PassengerDetails fills one passenger slot on the offer.
type PassengerDetails struct {
	ID          string // from Offer.Passengers
	Title       string // mr, ms, mrs, miss, dr
	GivenName   string
	FamilyName  string
	BornOn      time.Time
	Gender      string // m or f
	Email       string
	PhoneNumber string // E.164, e.g. +12125550100
}

// Booking is a confirmed order.
type Booking struct {
	ID               string
	BookingReference string
	TotalAmount      string
	TotalCurrency    string
	Slices           []Slice
	Passengers       []BookedPassenger
	Bags             []BookedBag
	Seats            []BookedSeat
	// Price is the order's tax on the flights. Duffel's order base amount
	// includes bags and seats, so BaseAmount is left empty here.
	Price PriceBreakdown
}

// BookedSeat is a seat on a confirmed booking.
type BookedSeat struct {
	PassengerID string
	SegmentID   string
	Designator  string
	Amount      string
	Currency    string
}

// BookedBag is an extra bag on a confirmed booking.
type BookedBag struct {
	Type         string
	MaxWeightKg  int
	Quantity     int
	Amount       string // as the provider reports it for this service
	Currency     string
	PassengerIDs []string
	SegmentIDs   []string
}

// BookedPassenger is a passenger on a confirmed booking.
type BookedPassenger struct {
	ID         string
	Title      string
	GivenName  string
	FamilyName string
}
