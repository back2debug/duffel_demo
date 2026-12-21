package web

import (
	"fmt"
	"sort"
	"strings"

	"duffel_demo/internal/flights"
)

// bagView is one extra bag option as the passenger page shows it.
type bagView struct {
	Field      string // form field name
	Label      string // "Checked bag, up to 23 kg"
	For        string // "Passenger 1"
	Flights    string // "LHR → JFK (ZZ0101)"
	Price      string // price of one bag
	Quantities []int  // 0 to MaxQuantity
	Selected   int
}

// includedView is the fare's included baggage for one flight, or for all
// flights when every flight is the same.
type includedView struct {
	Flight string // "LHR → JFK (ZZ0101)", or "Every flight"
	Lines  []string
}

// summaryLine is one row of the price summary above the Book button.
type summaryLine struct {
	Label, Price string
	Level        int    // 0 a main line; 1 and 2 are indented parts of the line above
	Note         string // set instead of Label and Price for a small note
}

// bookedBagView is an extra bag on the confirmation page.
type bookedBagView struct {
	Label, For, Flights, Price string
	Quantity                   int
}

func bagLabel(bagType string, maxKg int) string {
	label := "Bag"
	switch bagType {
	case "checked":
		label = "Checked bag"
	case "carry_on":
		label = "Carry-on bag"
	}
	if maxKg > 0 {
		label += fmt.Sprintf(", up to %d kg", maxKg)
	}
	return label
}

func newBagViews(o flights.Offer, sel []flights.BagSelection) []bagView {
	l := offerLabels(o)
	chosen := map[string]int{}
	for _, s := range sel {
		chosen[s.ID] = s.Quantity
	}
	var views []bagView
	for _, b := range o.Bags {
		v := bagView{
			Field:    bagField(b.ID),
			Label:    bagLabel(b.Type, b.MaxWeightKg),
			For:      l.passenger(b.PassengerIDs...),
			Flights:  l.flight(b.SegmentIDs...),
			Price:    formatMoney(b.Amount, b.Currency),
			Selected: chosen[b.ID],
		}
		for q := 0; q <= b.MaxQuantity; q++ {
			v.Quantities = append(v.Quantities, q)
		}
		views = append(views, v)
	}
	return views
}

// newIncludedViews describes the baggage already in the fare. When every
// flight includes the same, it says so once.
func newIncludedViews(o flights.Offer) []includedView {
	l := offerLabels(o)
	var perFlight []includedView
	for _, sl := range o.Slices {
		for _, seg := range sl.Segments {
			perFlight = append(perFlight, includedView{Flight: l.flight(seg.ID), Lines: includedLines(seg, o, l)})
		}
	}
	if len(perFlight) == 0 {
		return nil
	}
	same := true
	for _, v := range perFlight[1:] {
		if strings.Join(v.Lines, "\n") != strings.Join(perFlight[0].Lines, "\n") {
			same = false
		}
	}
	if same && len(perFlight) > 1 {
		return []includedView{{Flight: "Every flight", Lines: perFlight[0].Lines}}
	}
	return perFlight
}

func includedLines(seg flights.Segment, o flights.Offer, l labels) []string {
	var lines []string
	for _, p := range o.Passengers {
		counts := map[string]int{}
		for _, b := range seg.IncludedBags {
			if b.PassengerID == p.ID {
				counts[b.Type] += b.Quantity
			}
		}
		types := make([]string, 0, len(counts))
		for t := range counts {
			types = append(types, t)
		}
		sort.Strings(types) // "carry_on" before "checked"
		var parts []string
		for _, t := range types {
			parts = append(parts, countBags(counts[t], t))
		}
		desc := "no bags"
		if len(parts) > 0 {
			desc = strings.Join(parts, " and ")
		}
		lines = append(lines, l.passenger(p.ID)+": "+desc)
	}
	return lines
}

func countBags(n int, bagType string) string {
	name := "bag"
	switch bagType {
	case "checked":
		name = "checked bag"
	case "carry_on":
		name = "carry-on bag"
	}
	if n != 1 {
		name += "s"
	}
	return fmt.Sprintf("%d %s", n, name)
}

// newSummary lists the flight price (split into fare and taxes when the
// airline gives them), each bag and seat in the quote, and the total.
func newSummary(o flights.Offer, q flights.Quote, l labels) []summaryLine {
	n := len(o.Passengers)
	adults := "adults"
	if n == 1 {
		adults = "adult"
	}
	lines := []summaryLine{{
		Label: fmt.Sprintf("Flights for %d %s", n, adults),
		Price: formatMoney(o.TotalAmount, o.TotalCurrency),
	}}
	lines = append(lines, fareLines(o.Price, o.TotalAmount, o.TotalCurrency)...)
	for _, b := range q.Bags {
		lines = append(lines, summaryLine{
			Label: fmt.Sprintf("%d × %s for %s, %s", b.Quantity, strings.ToLower(bagLabel(b.Option.Type, b.Option.MaxWeightKg)),
				l.passenger(b.Option.PassengerIDs...), l.flight(b.Option.SegmentIDs...)),
			Price: formatMoney(b.Amount, q.Currency),
		})
	}
	for _, s := range q.Seats {
		lines = append(lines, summaryLine{
			Label: fmt.Sprintf("Seat %s for %s, %s", s.Designator, l.passenger(s.PassengerID), l.flight(s.SegmentID)),
			Price: formatMoney(s.Service.Amount, q.Currency),
		})
	}
	return append(lines, summaryLine{Label: "Total", Price: formatMoney(q.Total, q.Currency)})
}

func newBookedBagViews(b flights.Booking) []bookedBagView {
	l := bookingLabels(b)
	var views []bookedBagView
	for _, bag := range b.Bags {
		views = append(views, bookedBagView{
			Label:    bagLabel(bag.Type, bag.MaxWeightKg),
			Quantity: bag.Quantity,
			For:      l.passenger(bag.PassengerIDs...),
			Flights:  l.flight(bag.SegmentIDs...),
			Price:    formatMoney(bag.Amount, bag.Currency),
		})
	}
	return views
}
