package flights

import (
	"errors"
	"fmt"
)

// ErrSeatUnavailable means a chosen seat is taken, gone, or not offered to
// that passenger any more.
var ErrSeatUnavailable = errors.New("seat not available")

// SeatMap is the seat layout of one flight (segment). Its nesting follows
// Duffel's: map > cabins > rows > sections > elements.
type SeatMap struct {
	SegmentID string
	Cabins    []SeatCabin
}

// SeatCabin is one cabin, such as economy on the main deck.
type SeatCabin struct {
	CabinClass string
	Deck       int // 0 is the main deck
	Rows       []SeatRow
}

// SeatRow is one row across the plane. Its sections are separated by aisles.
type SeatRow struct {
	Sections []SeatSection
}

// SeatSection is a block of elements between aisles (or the wall).
type SeatSection struct {
	Elements []SeatElement
}

// SeatElement is a seat or something else in the row. Type is "seat",
// "exit_row", "lavatory", "galley", "bassinet" or "empty"; other types may
// appear and should be drawn as a blank space.
type SeatElement struct {
	Type        string
	Designator  string   // seats only, e.g. "28A"
	Disclosures []string // seats only, e.g. "Passenger must be an adult"
	// One service per passenger who may book the seat. Empty means taken.
	Services []SeatService
}

// SeatService is the price of one seat for one passenger.
type SeatService struct {
	ID          string // service ID to put in the order, e.g. "ase_..."
	PassengerID string
	Amount      string // decimal string
	Currency    string
}

// ServiceFor returns the seat's service for passengerID, if it has one.
func (e SeatElement) ServiceFor(passengerID string) (SeatService, bool) {
	for _, s := range e.Services {
		if s.PassengerID == passengerID {
			return s, true
		}
	}
	return SeatService{}, false
}

// SeatChoice is the seat one passenger wants on one flight.
type SeatChoice struct {
	PassengerID string
	SegmentID   string
	Designator  string
}

// ResolveSeats finds the service for each choice in maps (which should be
// freshly fetched), so the seat can be priced and booked. It fails if a seat
// is taken or not offered to that passenger, if a passenger has two seats on
// one flight, or if two passengers chose the same seat.
func ResolveSeats(maps []SeatMap, choices []SeatChoice) ([]SeatService, error) {
	type key struct{ segment, who string }
	bySegment := make(map[string]SeatMap, len(maps))
	for _, m := range maps {
		bySegment[m.SegmentID] = m
	}
	seatTaken := map[key]bool{}       // segment + designator
	passengerSeated := map[key]bool{} // segment + passenger

	var services []SeatService
	for _, c := range choices {
		if passengerSeated[key{c.SegmentID, c.PassengerID}] {
			return nil, fmt.Errorf("passenger %s has two seats on segment %s", c.PassengerID, c.SegmentID)
		}
		if seatTaken[key{c.SegmentID, c.Designator}] {
			return nil, fmt.Errorf("seat %s chosen twice on segment %s", c.Designator, c.SegmentID)
		}
		m, ok := bySegment[c.SegmentID]
		if !ok {
			return nil, fmt.Errorf("no seat map for segment %s: %w", c.SegmentID, ErrSeatUnavailable)
		}
		el, ok := m.find(c.Designator)
		if !ok {
			return nil, fmt.Errorf("seat %s not on the map: %w", c.Designator, ErrSeatUnavailable)
		}
		svc, ok := el.ServiceFor(c.PassengerID)
		if !ok {
			return nil, fmt.Errorf("seat %s not available to passenger %s: %w", c.Designator, c.PassengerID, ErrSeatUnavailable)
		}
		passengerSeated[key{c.SegmentID, c.PassengerID}] = true
		seatTaken[key{c.SegmentID, c.Designator}] = true
		services = append(services, svc)
	}
	return services, nil
}

func (m SeatMap) find(designator string) (SeatElement, bool) {
	for _, c := range m.Cabins {
		for _, r := range c.Rows {
			for _, s := range r.Sections {
				for _, e := range s.Elements {
					if e.Type == "seat" && e.Designator == designator {
						return e, true
					}
				}
			}
		}
	}
	return SeatElement{}, false
}
