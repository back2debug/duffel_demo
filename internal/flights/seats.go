package flights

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
