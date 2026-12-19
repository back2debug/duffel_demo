package web

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"duffel_demo/internal/flights"
)

// bagView is one extra bag option as the passenger page shows it.
type bagView struct {
	Field      string // form field name: "bag_" + service ID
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

func bagFieldName(id string) string { return "bag_" + id }

// parseBagSelection reads a quantity for each of the offer's bags. Only the
// offer's own bags are read; anything else in the form is ignored. An empty
// or missing field means none.
func parseBagSelection(form url.Values, offer flights.Offer) ([]flights.BagSelection, []string) {
	var sel []flights.BagSelection
	var problems []string
	for _, b := range offer.Bags {
		raw := strings.TrimSpace(form.Get(bagFieldName(b.ID)))
		if raw == "" || raw == "0" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > b.MaxQuantity {
			problems = append(problems, fmt.Sprintf("Extra bags: choose from 0 to %d for each bag.", b.MaxQuantity))
			continue
		}
		sel = append(sel, flights.BagSelection{ID: b.ID, Quantity: n})
	}
	return sel, problems
}

// labels maps the offer's passenger and segment IDs to names for display.
type labels struct {
	passengers map[string]string // pas_... → "Passenger 1" or a name
	segments   map[string]string // seg_... → "LHR → JFK (ZZ0101)"
	order      []string          // segment IDs in travel order
}

func newLabels(passengerIDs []string, names []string, slices []flights.Slice) labels {
	l := labels{passengers: map[string]string{}, segments: map[string]string{}}
	for i, id := range passengerIDs {
		name := fmt.Sprintf("Passenger %d", i+1)
		if i < len(names) && names[i] != "" {
			name = names[i]
		}
		l.passengers[id] = name
	}
	for _, sl := range slices {
		for _, seg := range sl.Segments {
			l.segments[seg.ID] = fmt.Sprintf("%s → %s (%s)", seg.Origin, seg.Destination, seg.FlightNumber)
			l.order = append(l.order, seg.ID)
		}
	}
	return l
}

func offerLabels(o flights.Offer) labels {
	ids := make([]string, len(o.Passengers))
	for i, p := range o.Passengers {
		ids[i] = p.ID
	}
	return newLabels(ids, nil, o.Slices)
}

// join lists the labels for ids, in a stable order, or "unknown" when an ID
// isn't known.
func (l labels) join(ids []string, names map[string]string) string {
	var out []string
	for _, id := range ids {
		if n, ok := names[id]; ok {
			out = append(out, n)
		} else {
			out = append(out, "unknown")
		}
	}
	return strings.Join(out, ", ")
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
			Field:    bagFieldName(b.ID),
			Label:    bagLabel(b.Type, b.MaxWeightKg),
			For:      l.join(b.PassengerIDs, l.passengers),
			Flights:  l.join(b.SegmentIDs, l.segments),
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
			perFlight = append(perFlight, includedView{Flight: l.segments[seg.ID], Lines: includedLines(seg, o, l)})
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
		lines = append(lines, l.passengers[p.ID]+": "+desc)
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
// airline gives them), each chosen bag and the total.
func newSummary(o flights.Offer, sel []flights.BagSelection, total string) []summaryLine {
	l := offerLabels(o)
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
	for _, s := range sel {
		for _, b := range o.Bags {
			if b.ID != s.ID {
				continue
			}
			// Price × quantity with the same exact maths as the total.
			line, err := flights.Total(flights.Offer{TotalAmount: "0", TotalCurrency: b.Currency, Bags: []flights.BagOption{b}}, []flights.BagSelection{s}, nil)
			if err != nil {
				line = "?"
			}
			lines = append(lines, summaryLine{
				Label: fmt.Sprintf("%d × %s for %s, %s", s.Quantity, strings.ToLower(bagLabel(b.Type, b.MaxWeightKg)),
					l.join(b.PassengerIDs, l.passengers), l.join(b.SegmentIDs, l.segments)),
				Price: formatMoney(line, b.Currency),
			})
		}
	}
	lines = append(lines, summaryLine{Label: "Total", Price: formatMoney(total, o.TotalCurrency)})
	return lines
}

func newBookedBagViews(b flights.Booking) []bookedBagView {
	ids := make([]string, len(b.Passengers))
	names := make([]string, len(b.Passengers))
	for i, p := range b.Passengers {
		ids[i], names[i] = p.ID, p.GivenName+" "+p.FamilyName
	}
	l := newLabels(ids, names, b.Slices)
	var views []bookedBagView
	for _, bag := range b.Bags {
		views = append(views, bookedBagView{
			Label:    bagLabel(bag.Type, bag.MaxWeightKg),
			Quantity: bag.Quantity,
			For:      l.join(bag.PassengerIDs, l.passengers),
			Flights:  l.join(bag.SegmentIDs, l.segments),
			Price:    formatMoney(bag.Amount, bag.Currency),
		})
	}
	return views
}
