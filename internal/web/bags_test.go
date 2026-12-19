package web

import (
	"context"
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

func TestBookWithExtraBag(t *testing.T) {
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

	form = bookingForm(t, page, 2)
	form.Set(fields[0], "1")
	form.Set("action", "book")
	resp, page = postForm(t, ts, form)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("book: status %d", resp.StatusCode)
	}
	for _, want := range []string{"Booking confirmed", "1 × Checked bag, up to 23 kg for Test Traveler, LHR → JFK (FK100): USD 35.00", "Total paid USD " + total} {
		if !strings.Contains(page, want) {
			t.Errorf("confirmation lacks %q", want)
		}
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

func TestParseBagSelectionIgnoresUnknownFields(t *testing.T) {
	offer := flights.Offer{Bags: []flights.BagOption{{ID: "ase_a", MaxQuantity: 2}}}
	form := url.Values{"bag_ase_a": {"2"}, "bag_ase_injected": {"5"}}
	sel, problems := parseBagSelection(form, offer)
	if problems != nil || len(sel) != 1 || sel[0] != (flights.BagSelection{ID: "ase_a", Quantity: 2}) {
		t.Fatalf("sel %+v, problems %v", sel, problems)
	}
	for _, bad := range []string{"-1", "3", "x", "1.5"} {
		if _, problems := parseBagSelection(url.Values{"bag_ase_a": {bad}}, offer); problems == nil {
			t.Errorf("quantity %q accepted", bad)
		}
	}
}

// addUSD adds two decimal strings with the app's own exact maths.
func addUSD(t *testing.T, a, b string) string {
	t.Helper()
	sum, err := flights.Total(flights.Offer{TotalAmount: a, TotalCurrency: "USD",
		Bags: []flights.BagOption{{ID: "x", Amount: b, Currency: "USD", MaxQuantity: 1}}}, []flights.BagSelection{{ID: "x", Quantity: 1}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return sum
}
