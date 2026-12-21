package web

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"duffel_demo/internal/fake"
	"duffel_demo/internal/flights"
)

var bagSelect = regexp.MustCompile(`<select name="(bag_ase_fake[0-9a-f]+)"`)

// openOffer searches LHR to JFK for two adults (fake data) and returns the
// first offer's passenger page and its bag field names.
func openOffer(t *testing.T, ts *httptest.Server) (page string, bagFields []string) {
	t.Helper()
	_, body := get(t, ts, "/search?origin=LHR&destination=JFK&departure_date=2027-04-01&adults=2&cabin=economy")
	id := offerLink.FindStringSubmatch(body)[1]
	_, page = get(t, ts, "/offers/"+id)
	for _, m := range bagSelect.FindAllStringSubmatch(page, -1) {
		bagFields = append(bagFields, m[1])
	}
	return page, bagFields
}

func TestUpdateTotalWithBag(t *testing.T) {
	ts, _ := newTestSite(t)
	page, fields := openOffer(t, ts)
	form := bookingForm(t, page, 2)
	flightPrice := form.Get("shown_amount")
	form.Set(fields[0], "1")

	// Update total: nothing booked, the new total and the Book button match.
	form.Set("action", "review")
	resp, page := postForm(t, ts, form)
	if resp.StatusCode != http.StatusOK || strings.Contains(page, "Booking confirmed") {
		t.Fatalf("review: status %d", resp.StatusCode)
	}
	total := addUSD(t, flightPrice, "35.00")
	if !strings.Contains(page, `<td>Total</td><td class="price">USD `+total+`</td>`) || !strings.Contains(page, "1 × checked bag, up to 23 kg for Passenger 1") {
		t.Fatalf("review page doesn't show the new total %s", total)
	}
	if !strings.Contains(page, `<option value="1" selected>1</option>`) {
		t.Error("chosen quantity not kept")
	}
}

// noBags removes the fake's bag options, like Duffel's BTS to ABV route.
type noBags struct{ *fake.Provider }

func (p noBags) GetOffer(ctx context.Context, id string) (flights.Offer, error) {
	o, err := p.Provider.GetOffer(ctx, id)
	o.Bags = nil
	return o, err
}

func TestNoExtraBagsStillBooks(t *testing.T) {
	now := func() time.Time { return testToday.Add(12 * time.Hour) }
	p := noBags{fake.New(now)}
	site, err := New(p, slog.New(slog.DiscardHandler), now, false)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(site.Handler())
	defer ts.Close()

	page, fields := openOffer(t, ts)
	if len(fields) != 0 || !strings.Contains(page, "No extra bags are available for this flight") || strings.Contains(page, "Update total") {
		t.Fatal("page should say no extra bags and offer no bag controls")
	}
	resp, page := postForm(t, ts, bookingForm(t, page, 2))
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "Booking confirmed") || !strings.Contains(page, "None added.") {
		t.Fatalf("booking without bags: status %d", resp.StatusCode)
	}
}

// poundBags prices the fake's bags in another currency.
type poundBags struct{ *fake.Provider }

func (p poundBags) GetOffer(ctx context.Context, id string) (flights.Offer, error) {
	o, err := p.Provider.GetOffer(ctx, id)
	o.Bags = append([]flights.BagOption(nil), o.Bags...)
	for i := range o.Bags {
		o.Bags[i].Currency = "GBP"
	}
	return o, err
}

// A bag that can't be priced is reported as a bag, leaves the chosen seat
// alone, and doesn't use up the form.
func TestBagInAnotherCurrencyKeepsSeat(t *testing.T) {
	now := func() time.Time { return testToday.Add(12 * time.Hour) }
	site, err := New(poundBags{fake.New(now)}, slog.New(slog.DiscardHandler), now, false)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(site.Handler())
	defer ts.Close()

	_, body := get(t, ts, twoAdultsQS)
	_, offerPage := get(t, ts, "/offers/"+allOffers.FindStringSubmatch(body)[1])
	form := bookingForm(t, offerPage, 2)
	form.Set("action", "seats")
	_, page := postForm(t, ts, form)
	g := groups(page)[0]
	seat := map[string]string{g: freeSeats(page)[g][0]}

	withBag := seatForm(page, "book", seat)
	withBag.Set(bagSelect.FindStringSubmatch(offerPage)[1], "1")
	resp, page := postForm(t, ts, withBag)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(page, "<h1>Choose seats</h1>") {
		t.Fatalf("status %d, want the seat page again", resp.StatusCode)
	}
	if !strings.Contains(page, "a bag you chose is priced in a different currency") || strings.Contains(page, "seat you chose is priced") {
		t.Error("the bag, and only the bag, should be named as the problem")
	}
	if !strings.Contains(page, "<td>Seat "+seat[g]+" for Passenger 1") {
		t.Error("the seat was lost")
	}

	resp, page = postForm(t, ts, seatForm(page, "book", seat))
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "Booking confirmed") {
		t.Errorf("booking without the bag: status %d", resp.StatusCode)
	}
}

// addUSD adds two decimal strings with the app's own exact maths.
func addUSD(t *testing.T, a, b string) string {
	t.Helper()
	q, err := flights.NewQuote(flights.Offer{TotalAmount: a, TotalCurrency: "USD",
		Bags: []flights.BagOption{{ID: "x", Amount: b, Currency: "USD", MaxQuantity: 1}}}, nil, []flights.BagSelection{{ID: "x", Quantity: 1}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return q.Total
}
