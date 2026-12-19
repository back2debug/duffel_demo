package web

import (
	"fmt"
	"math/big"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"duffel_demo/internal/flights"
)

var designatorPattern = regexp.MustCompile(`^[0-9]{1,3}[A-Z]{1,2}$`)

// seatPage is the step between the passenger form and booking.
type seatPage struct {
	Offer      offerView
	Hidden     []hiddenField // everything from the passenger page, carried along
	Flights    []seatFlightView
	Summary    []summaryLine
	ShownTotal string
	Total      string
	Currency   string
	Problems   []string
	Notice     string
}

type hiddenField struct{ Name, Value string }

// seatFlightView is one flight: either a seat picker per passenger, or a
// note that seats can't be chosen.
type seatFlightView struct {
	Title       string // "LHR → JFK (ZZ9766)"
	HasMap      bool
	Pickers     []seatPickerView
	Disclosures []disclosureView
}

// seatPickerView is one radio group: one passenger's seat on one flight.
type seatPickerView struct {
	Field  string // "seat_<segment>_p<index>"
	Legend string // "Seat for Passenger 1 (Test Traveler)"
	Skip   bool   // the "No seat" option is selected
	Cabins []cabinView
}

type cabinView struct {
	Label string // "Economy", or "Economy, upper deck"
	Rows  [][][]cellView
}

// cellView is one element of a row. Kind decides how it's drawn.
type cellView struct {
	Kind       string // seat, exit_row, lavatory, galley, bassinet, blank
	Designator string
	Available  bool // this passenger can pick it
	Checked    bool
	Price      string // "20.00" or "Free"
	Notes      string // footnote numbers, e.g. "1"
}

type disclosureView struct {
	N    int
	Text string
}

// seatField names the radio group for passenger i on a segment.
func seatField(segmentID string, i int) string {
	return fmt.Sprintf("seat_%s_p%d", segmentID, i)
}

// parseSeatChoices reads one seat (or none) per passenger per flight that
// has a map, and checks them against the maps: the seat must be free for
// that passenger, and no two passengers may share a seat on one flight.
// Only the offer's own passengers and the maps' own segments are read.
func parseSeatChoices(form url.Values, offer flights.Offer, maps []flights.SeatMap, l labels) ([]flights.SeatChoice, []string) {
	var choices []flights.SeatChoice
	var problems []string
	for _, m := range maps {
		flight := l.segments[m.SegmentID]
		who := map[string]string{} // designator → passenger label, on this flight
		for i, p := range offer.Passengers {
			d := strings.TrimSpace(form.Get(seatField(m.SegmentID, i)))
			if d == "" {
				continue // skipped
			}
			name := l.passengers[p.ID]
			if !designatorPattern.MatchString(d) {
				problems = append(problems, fmt.Sprintf("%s: choose a seat from the map for %s.", flight, name))
				continue
			}
			if other, dup := who[d]; dup {
				problems = append(problems, fmt.Sprintf("%s: %s and %s can't both have seat %s. Choose another seat for one of them.", flight, other, name, d))
				continue
			}
			c := flights.SeatChoice{PassengerID: p.ID, SegmentID: m.SegmentID, Designator: d}
			if _, err := flights.ResolveSeats([]flights.SeatMap{m}, []flights.SeatChoice{c}); err != nil {
				problems = append(problems, fmt.Sprintf("%s: seat %s isn't available for %s. Choose another seat.", flight, d, name))
				continue
			}
			who[d] = name
			choices = append(choices, c)
		}
	}
	return choices, problems
}

// newSeatFlights builds a picker per passenger for every flight with a map,
// and a "no seat map" entry for every flight without one.
func newSeatFlights(offer flights.Offer, maps []flights.SeatMap, chosen []flights.SeatChoice, l labels) []seatFlightView {
	bySegment := map[string]flights.SeatMap{}
	for _, m := range maps {
		bySegment[m.SegmentID] = m
	}
	pick := map[[2]string]string{} // segment, passenger → designator
	for _, c := range chosen {
		pick[[2]string{c.SegmentID, c.PassengerID}] = c.Designator
	}

	var out []seatFlightView
	for _, segID := range l.order {
		v := seatFlightView{Title: l.segments[segID]}
		m, ok := bySegment[segID]
		if !ok {
			out = append(out, v)
			continue
		}
		v.HasMap = true
		notes := footnotes(m)
		for text, n := range notes {
			v.Disclosures = append(v.Disclosures, disclosureView{N: n, Text: text})
		}
		sortDisclosures(v.Disclosures)
		for i, p := range offer.Passengers {
			current := pick[[2]string{segID, p.ID}]
			picker := seatPickerView{
				Field:  seatField(segID, i),
				Legend: "Seat for " + l.passengers[p.ID],
				Skip:   true,
			}
			for _, cab := range m.Cabins {
				cv := cabinView{Label: cabinLabel(cab)}
				for _, row := range cab.Rows {
					var rv [][]cellView
					for _, sec := range row.Sections {
						var cells []cellView
						for _, e := range sec.Elements {
							c := newCell(e, p.ID, notes)
							if c.Available && c.Designator == current {
								c.Checked = true
								picker.Skip = false
							}
							cells = append(cells, c)
						}
						rv = append(rv, cells)
					}
					cv.Rows = append(cv.Rows, rv)
				}
				picker.Cabins = append(picker.Cabins, cv)
			}
			v.Pickers = append(v.Pickers, picker)
		}
		out = append(out, v)
	}
	return out
}

func newCell(e flights.SeatElement, passengerID string, notes map[string]int) cellView {
	switch e.Type {
	case "seat":
		c := cellView{Kind: "seat", Designator: e.Designator}
		var ns []string
		for _, d := range e.Disclosures {
			ns = append(ns, fmt.Sprint(notes[d]))
		}
		c.Notes = strings.Join(ns, ",")
		if svc, ok := e.ServiceFor(passengerID); ok && e.Designator != "" {
			c.Available = true
			c.Price = seatPrice(svc.Amount)
		}
		return c
	case "exit_row", "lavatory", "galley", "bassinet":
		return cellView{Kind: e.Type}
	default:
		// "empty", and any type this app doesn't know: a blank space.
		return cellView{Kind: "blank"}
	}
}

func seatPrice(amount string) string {
	if r, ok := new(big.Rat).SetString(amount); ok && r.Sign() == 0 {
		return "Free"
	}
	return amount
}

func cabinLabel(c flights.SeatCabin) string {
	label := flights.Cabin(c.CabinClass).Label()
	if c.Deck > 0 {
		label += ", upper deck"
	}
	return label
}

// footnotes numbers the map's distinct disclosures in the order they appear.
func footnotes(m flights.SeatMap) map[string]int {
	notes := map[string]int{}
	for _, c := range m.Cabins {
		for _, r := range c.Rows {
			for _, s := range r.Sections {
				for _, e := range s.Elements {
					for _, d := range e.Disclosures {
						if _, ok := notes[d]; !ok {
							notes[d] = len(notes) + 1
						}
					}
				}
			}
		}
	}
	return notes
}

func sortDisclosures(ds []disclosureView) {
	sort.Slice(ds, func(i, j int) bool { return ds[i].N < ds[j].N })
}

// seatSummaryLines lists each chosen seat and its price.
func seatSummaryLines(seats []flights.SeatChoice, services []flights.SeatService, l labels) []summaryLine {
	var lines []summaryLine
	for i, c := range seats {
		lines = append(lines, summaryLine{
			Label: fmt.Sprintf("Seat %s for %s, %s", c.Designator, l.passengers[c.PassengerID], l.segments[c.SegmentID]),
			Price: formatMoney(services[i].Amount, services[i].Currency),
		})
	}
	return lines
}

// carriedFields are the passenger page's inputs, repeated as hidden fields
// on the seat page. They're validated again when the booking is made.
func carriedFields(offer flights.Offer, forms []passengerForm, bags []flights.BagSelection, token string) []hiddenField {
	h := []hiddenField{{"offer_id", offer.ID}, {"form_token", token}}
	for i, f := range forms {
		p := fmt.Sprintf("p%d_", i)
		h = append(h,
			hiddenField{p + "title", f.Title}, hiddenField{p + "given_name", f.GivenName},
			hiddenField{p + "family_name", f.FamilyName}, hiddenField{p + "born_on", f.BornOn},
			hiddenField{p + "gender", f.Gender}, hiddenField{p + "email", f.Email},
			hiddenField{p + "phone_number", f.PhoneNumber})
	}
	for _, b := range bags {
		h = append(h, hiddenField{bagFieldName(b.ID), fmt.Sprint(b.Quantity)})
	}
	return h
}

func passengerNames(forms []passengerForm) []string {
	names := make([]string, len(forms))
	for i, f := range forms {
		if f.GivenName != "" || f.FamilyName != "" {
			names[i] = fmt.Sprintf("Passenger %d (%s %s)", i+1, f.GivenName, f.FamilyName)
		}
	}
	return names
}

func bookedSeatLines(b flights.Booking) []string {
	ids := make([]string, len(b.Passengers))
	names := make([]string, len(b.Passengers))
	for i, p := range b.Passengers {
		ids[i], names[i] = p.ID, p.GivenName+" "+p.FamilyName
	}
	l := newLabels(ids, names, b.Slices)
	var lines []string
	for _, s := range b.Seats {
		lines = append(lines, fmt.Sprintf("Seat %s for %s, %s: %s", s.Designator,
			l.join([]string{s.PassengerID}, l.passengers), l.join([]string{s.SegmentID}, l.segments), formatMoney(s.Amount, s.Currency)))
	}
	return lines
}
