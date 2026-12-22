package web

import (
	"fmt"
	"strings"

	"duffel_demo/internal/flights"
)

// labels gives passengers and flights names to show in place of their IDs.
// Build one with offerLabels, bookingDraft.labels or bookingLabels.
type labels struct {
	passengers map[string]string // pas_... → "Passenger 1" or a name
	flights    map[string]string // seg_... → "LHR → JFK (ZZ0101)"
	order      []string          // segment IDs in travel order
}

// offerLabels names the passengers "Passenger 1", "Passenger 3 (child, 5)",
// "Passenger 4 (infant)" and so on.
func offerLabels(o flights.Offer) labels {
	l := flightLabels(o.Slices)
	for i, p := range o.Passengers {
		l.passengers[p.ID] = fmt.Sprintf("Passenger %d", i+1)
		if p.Searched() != flights.PassengerAdult {
			l.passengers[p.ID] += " (" + kindLabel(p) + ")"
		}
	}
	return l
}

// labels uses the names typed so far: "Passenger 1 (Ann Smith)".
func (d bookingDraft) labels(offer flights.Offer) labels {
	l := offerLabels(offer)
	for i, f := range d.Passengers {
		if f.GivenName != "" || f.FamilyName != "" {
			l.passengers[offer.Passengers[i].ID] = fmt.Sprintf("Passenger %d (%s %s)", i+1, f.GivenName, f.FamilyName)
		}
	}
	return l
}

// bookingLabels names the passengers as booked: "Ann Smith".
func bookingLabels(b flights.Booking) labels {
	l := flightLabels(b.Slices)
	for _, p := range b.Passengers {
		l.passengers[p.ID] = p.GivenName + " " + p.FamilyName
	}
	return l
}

func flightLabels(slices []flights.Slice) labels {
	l := labels{passengers: map[string]string{}, flights: map[string]string{}}
	for _, sl := range slices {
		for _, seg := range sl.Segments {
			l.flights[seg.ID] = fmt.Sprintf("%s → %s (%s)", seg.Origin, seg.Destination, seg.FlightNumber)
			l.order = append(l.order, seg.ID)
		}
	}
	return l
}

// passenger names one or more passengers by ID.
func (l labels) passenger(ids ...string) string { return joinNames(l.passengers, ids) }

// flight names one or more flights by segment ID.
func (l labels) flight(ids ...string) string { return joinNames(l.flights, ids) }

// joinNames lists the names for ids, with "unknown" for an ID it doesn't have.
func joinNames(names map[string]string, ids []string) string {
	out := make([]string, len(ids))
	for i, id := range ids {
		name, ok := names[id]
		if !ok {
			name = "unknown"
		}
		out[i] = name
	}
	return strings.Join(out, ", ")
}
