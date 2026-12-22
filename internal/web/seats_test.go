package web

import (
	"context"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"duffel_demo/internal/fake"
	"duffel_demo/internal/flights"
)

var (
	anyHidden   = regexp.MustCompile(`<input type="hidden" name="([A-Za-z0-9_]+)" value="([^"]*)">`)
	freeSeat    = regexp.MustCompile(`<input type="radio" name="(seat_[A-Za-z0-9_]+_p\d)" value="([0-9]+[A-Z]+)"`)
	allOffers   = regexp.MustCompile(`href="/offers/(off_[A-Za-z0-9]+)[?"]`)
	twoAdultsQS = "/search?origin=LHR&destination=JFK&departure_date=2027-04-01&adults=2&cabin=economy"
)

// openSeatPage opens the n-th fake offer (0 Fakeline Air, direct, with maps;
// 1 Demo Airways, connecting, map for the first flight only; 2 Sample Jet,
// no maps), fills in two passengers, and goes on to the seat page.
func openSeatPage(t *testing.T, ts *httptest.Server, n int, change func(url.Values)) string {
	t.Helper()
	_, body := get(t, ts, twoAdultsQS)
	ids := allOffers.FindAllStringSubmatch(body, -1)
	_, page := get(t, ts, "/offers/"+ids[n][1])
	form := bookingForm(t, page, 2)
	form.Set("p1_given_name", "Second")
	if change != nil {
		change(form)
	}
	form.Set("action", "seats")
	resp, page := postForm(t, ts, form)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "<h1>Choose seats</h1>") {
		t.Fatalf("seat page: status %d", resp.StatusCode)
	}
	return page
}

// seatForm is the seat page's hidden fields, plus chosen seats.
func seatForm(page string, action string, seats map[string]string) url.Values {
	v := url.Values{}
	for _, m := range anyHidden.FindAllStringSubmatch(page, -1) {
		v.Set(m[1], html.UnescapeString(m[2]))
	}
	for field, d := range seats {
		v.Set(field, d)
	}
	v.Set("action", action)
	return v
}

// freeSeats lists the free seats per radio group, in page order.
func freeSeats(page string) map[string][]string {
	out := map[string][]string{}
	for _, m := range freeSeat.FindAllStringSubmatch(page, -1) {
		out[m[1]] = append(out[m[1]], m[2])
	}
	return out
}

func groups(page string) []string {
	var g []string
	seen := map[string]bool{}
	for _, m := range freeSeat.FindAllStringSubmatch(page, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			g = append(g, m[1])
		}
	}
	return g
}

// Going back to change a bag keeps the seats already chosen.
func TestSeatsSurviveGoingBack(t *testing.T) {
	ts, _ := newTestSite(t)
	page := openSeatPage(t, ts, 0, nil)
	g := groups(page)[1]
	seat := freeSeats(page)[g][0]

	_, back := postForm(t, ts, seatForm(page, "back", map[string]string{g: seat}))
	if !strings.Contains(back, "Your seat choices are kept.") {
		t.Fatal("passenger page doesn't mention the seats")
	}
	form := bookingForm(t, back, 2)
	form.Set("action", "review") // and through another submit of this page
	_, back = postForm(t, ts, form)
	form = bookingForm(t, back, 2)
	form.Set("action", "seats")
	_, page = postForm(t, ts, form)
	if !strings.Contains(page, `name="`+g+`" value="`+seat+`" checked`) || !strings.Contains(page, "Seat "+seat+" for Passenger 2") {
		t.Errorf("seat %s isn't selected and priced on the seat page", seat)
	}
}

// brokenSeatMaps fails seat maps the way an airline outage would.
type brokenSeatMaps struct{ *fake.Provider }

func (brokenSeatMaps) SeatMaps(context.Context, flights.Offer) ([]flights.SeatMap, error) {
	return nil, errors.New("seat maps: duffel status 502")
}

func TestSeatMapsUnavailableStillBooks(t *testing.T) {
	now := func() time.Time { return testToday.Add(12 * time.Hour) }
	site, err := New(brokenSeatMaps{fake.New(now)}, slog.New(slog.DiscardHandler), now, false)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(site.Handler())
	defer ts.Close()

	page := openSeatPage(t, ts, 0, nil)
	if !strings.Contains(page, "Seat maps couldn&#39;t be loaded just now") {
		t.Fatal("no notice that seat maps failed")
	}
	resp, body := postForm(t, ts, seatForm(page, "book", nil))
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Booking confirmed") {
		t.Fatalf("status %d, want a booking without seats", resp.StatusCode)
	}
}

// seatLostOnOrder refuses the order on price, and from then on has no free
// seats.
type seatLostOnOrder struct {
	*fake.Provider
	refused bool
}

func (p *seatLostOnOrder) PlaceOrder(context.Context, flights.OrderRequest) (flights.Booking, error) {
	p.refused = true
	return flights.Booking{}, flights.ErrOrderPriceChanged
}

func (p *seatLostOnOrder) SeatMaps(ctx context.Context, offer flights.Offer) ([]flights.SeatMap, error) {
	maps, err := p.Provider.SeatMaps(ctx, offer)
	if err != nil || !p.refused {
		return maps, err
	}
	var full []flights.SeatMap
	for _, m := range maps {
		full = append(full, flights.SeatMap{SegmentID: m.SegmentID}) // same flight, nothing to pick
	}
	return full, nil
}

func TestSeatLostWhenOrderRefusedAsksAgain(t *testing.T) {
	now := func() time.Time { return testToday.Add(12 * time.Hour) }
	site, err := New(&seatLostOnOrder{Provider: fake.New(now)}, slog.New(slog.DiscardHandler), now, false)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(site.Handler())
	defer ts.Close()

	page := openSeatPage(t, ts, 0, nil)
	g := groups(page)[0]
	choice := map[string]string{g: freeSeats(page)[g][0]}
	_, page = postForm(t, ts, seatForm(page, "seat_review", choice))
	resp, body := postForm(t, ts, seatForm(page, "book", choice))
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "<h1>Choose seats</h1>") ||
		!strings.Contains(body, "A seat you chose is no longer available. Nothing has been booked.") {
		t.Fatalf("status %d, want the seat page again with the reason", resp.StatusCode)
	}
}
