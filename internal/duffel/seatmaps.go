package duffel

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"

	"duffel_demo/internal/flights"
)

// Response "data" for GET /air/seat_maps: a list, one map per segment.
// Nesting: seat map > cabins > rows > sections > elements.

type seatMapJSON struct {
	ID        string `json:"id"`
	SegmentID string `json:"segment_id"`
	Cabins    []struct {
		CabinClass string `json:"cabin_class"`
		Deck       int    `json:"deck"`
		Rows       []struct {
			Sections []struct {
				Elements []seatElementJSON `json:"elements"`
			} `json:"sections"`
		} `json:"rows"`
	} `json:"cabins"`
}

type seatElementJSON struct {
	Type        string   `json:"type"` // seat, exit_row, lavatory, galley, bassinet, empty, ...
	Designator  string   `json:"designator"`
	Disclosures []string `json:"disclosures"`
	// Empty for a taken seat. One entry per passenger who may book it.
	AvailableServices []struct {
		ID            string `json:"id"`
		PassengerID   string `json:"passenger_id"`
		TotalAmount   string `json:"total_amount"`
		TotalCurrency string `json:"total_currency"`
	} `json:"available_services"`
}

var designatorPattern = regexp.MustCompile(`^[0-9]{1,3}[A-Z]{1,2}$`)

// SeatMaps fetches the seat maps for an offer just returned by GetOffer: one
// per flight that has one. An empty list means no seats can be chosen.
func (c *Client) SeatMaps(ctx context.Context, offer flights.Offer) ([]flights.SeatMap, error) {
	if !offerIDPattern.MatchString(offer.ID) {
		return nil, fmt.Errorf("seat maps: bad offer id: %w", flights.ErrOfferNotFound)
	}
	maps, err := c.seatMaps(ctx, offer)
	if err != nil {
		return nil, fmt.Errorf("seat maps: %w", err)
	}
	return maps, nil
}

// seatMaps fetches and maps the seat maps for an already-fetched offer.
func (c *Client) seatMaps(ctx context.Context, offer flights.Offer) ([]flights.SeatMap, error) {
	var raw []seatMapJSON
	query := url.Values{"offer_id": {offer.ID}} // Encode escapes the ID
	if _, err := c.do(ctx, requestTimeout, "GET", "/air/seat_maps", query, nil, &raw); err != nil {
		// Only Duffel's own codes mean the offer is gone. Any other failure
		// (a 404 included) just means no seat maps: booking can go ahead.
		var apiErr *APIError
		if errors.As(err, &apiErr) && (apiErr.hasCode("offer_expired") || apiErr.hasCode("offer_no_longer_available")) {
			return nil, fmt.Errorf("%w: %w", flights.ErrOfferNotFound, err)
		}
		return nil, err
	}
	maps, dropped := mapSeatMaps(raw, offer)
	for _, reason := range dropped {
		c.log.WarnContext(ctx, "seat map data left out", "offer_id", offer.ID, "reason", reason)
	}
	return maps, nil
}

// mapSeatMaps converts Duffel's seat maps. Anything that doesn't make sense
// is made unbookable rather than shown wrong, and reported in dropped:
//   - a map for a segment that isn't on the offer is left out
//   - a seat with a bad designator keeps its place but loses its services
//   - a service with a bad id or price, or for a passenger not on the
//     offer, is removed (so that passenger can't pick the seat)
//
// Unknown element types are kept as they are; the page draws them blank.
func mapSeatMaps(raw []seatMapJSON, offer flights.Offer) (maps []flights.SeatMap, dropped []string) {
	segments := map[string]bool{}
	for _, sl := range offer.Slices {
		for _, seg := range sl.Segments {
			segments[seg.ID] = true
		}
	}
	passengers := map[string]bool{}
	for _, p := range offer.Passengers {
		passengers[p.ID] = true
	}

	for _, m := range raw {
		if !segments[m.SegmentID] {
			dropped = append(dropped, fmt.Sprintf("seat map %s for unknown segment %q", m.ID, m.SegmentID))
			continue
		}
		sm := flights.SeatMap{SegmentID: m.SegmentID}
		for _, cab := range m.Cabins {
			cabin := flights.SeatCabin{CabinClass: cab.CabinClass, Deck: cab.Deck}
			for _, row := range cab.Rows {
				var r flights.SeatRow
				for _, sec := range row.Sections {
					var s flights.SeatSection
					for _, e := range sec.Elements {
						el := flights.SeatElement{Type: e.Type}
						if e.Type == "seat" {
							el.Designator = e.Designator
							el.Disclosures = e.Disclosures
							if !designatorPattern.MatchString(e.Designator) {
								dropped = append(dropped, fmt.Sprintf("seat with bad designator %q", e.Designator))
								el.Designator = ""
							} else {
								for _, svc := range e.AvailableServices {
									switch {
									case !serviceIDPattern.MatchString(svc.ID):
										dropped = append(dropped, fmt.Sprintf("seat %s: bad service id %q", e.Designator, svc.ID))
									case !amountPattern.MatchString(svc.TotalAmount) || !currencyPattern.MatchString(svc.TotalCurrency):
										dropped = append(dropped, fmt.Sprintf("seat %s: bad price %q %q", e.Designator, svc.TotalAmount, svc.TotalCurrency))
									case !passengers[svc.PassengerID]:
										dropped = append(dropped, fmt.Sprintf("seat %s: unknown passenger %q", e.Designator, svc.PassengerID))
									default:
										el.Services = append(el.Services, flights.SeatService{
											ID: svc.ID, PassengerID: svc.PassengerID, Amount: svc.TotalAmount, Currency: svc.TotalCurrency,
										})
									}
								}
							}
						}
						s.Elements = append(s.Elements, el)
					}
					r.Sections = append(r.Sections, s)
				}
				cabin.Rows = append(cabin.Rows, r)
			}
			sm.Cabins = append(sm.Cabins, cabin)
		}
		maps = append(maps, sm)
	}
	return maps, dropped
}
