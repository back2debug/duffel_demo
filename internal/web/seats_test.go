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
	takenSeat   = regexp.MustCompile(`seat-taken" title="([0-9A-Z]+): taken"`)
	allOffers   = regexp.MustCompile(`href="/offers/(off_[A-Za-z0-9]+)[?"]`)
	bookAndPay  = regexp.MustCompile(`Book and pay USD ([0-9.]+)`)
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

func TestSeatPageLayout(t *testing.T) {
	ts, _ := newTestSite(t)
	page := openSeatPage(t, ts, 0, nil)

	if g := groups(page); len(g) != 2 {
		t.Fatalf("got %d radio groups, want one per passenger (2)", len(g))
	}
	for _, want := range []string{
		"<legend>Seat for Passenger 1 (Test Traveler)</legend>",
		"<legend>Seat for Passenger 2 (Second Traveler)</legend>",
		">EXIT<", ">WC<", ">G<", ">B<", // facilities drawn
		"Must be willing and able to help in an emergency", // disclosure listed
		"<sup>1</sup>",                // and marked on the seat
		`<span class="p">Free</span>`, // middle seats cost 0.00
		"Book and pay USD ",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("seat page lacks %q", want)
		}
	}
	if strings.Count(page, `value="" checked> No seat (skip)`) != 2 {
		t.Error(`"No seat" should be selected for both passengers at first`)
	}
	if len(takenSeat.FindAllString(page, -1)) == 0 {
		t.Error("no taken seats drawn")
	}
	for _, m := range takenSeat.FindAllStringSubmatch(page, -1) {
		if strings.Contains(page, `value="`+m[1]+`"`) {
			t.Errorf("taken seat %s can be chosen", m[1])
		}
	}
	// The fake's "closet" element isn't a Duffel type: drawn as a blank.
	if strings.Contains(page, "closet") || !strings.Contains(page, `<span class="cell"></span>`) {
		t.Error("unknown element type not drawn as a blank")
	}
}

func TestSeatPageConnectingFlight(t *testing.T) {
	ts, _ := newTestSite(t)
	page := openSeatPage(t, ts, 1, nil)
	if !strings.Contains(page, "<h2>LHR → AMS (DM200)</h2>") || !strings.Contains(page, "<h2>AMS → JFK (DM201)</h2>") {
		t.Fatal("each flight should have its own section")
	}
	if strings.Count(page, "Seat selection isn't available for this flight") != 1 {
		t.Error("the second flight should say it has no seat map")
	}
	if len(groups(page)) != 2 {
		t.Error("the first flight should have a picker per passenger")
	}
}

// TestTwoSeatsAndBag is the phase's "done when": two adults, two seats and
// one bag, and the confirmation shows the right seats, bag and total.
func TestTwoSeatsAndBag(t *testing.T) {
	ts, _ := newTestSite(t)
	page := openSeatPage(t, ts, 0, nil)
	// Go back to add a bag: the passenger page keeps the details.
	resp, back := postForm(t, ts, seatForm(page, "back", nil))
	if resp.StatusCode != http.StatusOK || !strings.Contains(back, `name="p1_given_name" value="Second"`) {
		t.Fatalf("back: status %d", resp.StatusCode)
	}
	bagField := bagSelect.FindStringSubmatch(back)[1]
	form := bookingForm(t, back, 2)
	form.Set("p1_given_name", "Second")
	form.Set(bagField, "1")
	form.Set("action", "seats")
	_, page = postForm(t, ts, form)

	free := freeSeats(page)
	g := groups(page)
	seat1, seat2 := free[g[0]][0], free[g[1]][1] // different seats
	choose := map[string]string{g[0]: seat1, g[1]: seat2}

	resp, reviewed := postForm(t, ts, seatForm(page, "seat_review", choose))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("seat review: status %d", resp.StatusCode)
	}
	for _, want := range []string{"Seat " + seat1 + " for Passenger 1 (Test Traveler)", "Seat " + seat2 + " for Passenger 2 (Second Traveler)", "1 × checked bag"} {
		if !strings.Contains(reviewed, want) {
			t.Errorf("summary lacks %q", want)
		}
	}
	total := bookAndPay.FindStringSubmatch(reviewed)[1]

	resp, done := postForm(t, ts, seatForm(reviewed, "book", choose))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("book: status %d", resp.StatusCode)
	}
	for _, want := range []string{
		"Booking confirmed",
		"Seat " + seat1 + " for Test Traveler, LHR → JFK (FK100)",
		"Seat " + seat2 + " for Second Traveler, LHR → JFK (FK100)",
		"1 × Checked bag, up to 23 kg for Test Traveler",
		"Total paid USD " + total,
	} {
		if !strings.Contains(done, want) {
			t.Errorf("confirmation lacks %q", want)
		}
	}
}

func TestSameSeatTwiceRejected(t *testing.T) {
	ts, _ := newTestSite(t)
	page := openSeatPage(t, ts, 0, nil)
	g := groups(page)
	seat := freeSeats(page)[g[0]][0]
	resp, body := postForm(t, ts, seatForm(page, "book", map[string]string{g[0]: seat, g[1]: seat}))
	if resp.StatusCode != http.StatusBadRequest || strings.Contains(body, "Booking confirmed") {
		t.Fatalf("status %d, want 400 and no booking", resp.StatusCode)
	}
	if !strings.Contains(body, "Passenger 1 (Test Traveler) and Passenger 2 (Second Traveler) can&#39;t both have seat "+seat) {
		t.Error("no clear message about the shared seat")
	}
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
