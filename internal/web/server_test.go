package web

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"duffel_demo/internal/fake"
)

func newTestSite(t *testing.T) (*httptest.Server, *bytes.Buffer) {
	t.Helper()
	now := func() time.Time { return time.Date(2027, 3, 10, 12, 0, 0, 0, time.UTC) }
	var logs bytes.Buffer
	site, err := New(fake.New(now), slog.New(slog.NewTextHandler(&logs, nil)), now, true)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(site.Handler())
	t.Cleanup(ts.Close)
	return ts, &logs
}

func get(t *testing.T, ts *httptest.Server, path string) (*http.Response, string) {
	t.Helper()
	resp, err := ts.Client().Get(ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	return resp, readBody(t, resp)
}

func postForm(t *testing.T, ts *httptest.Server, form url.Values) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/book", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp, readBody(t, resp)
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var (
	offerLink   = regexp.MustCompile(`href="/offers/(off_[A-Za-z0-9]+)[?"]`)
	searchQuery = "/search?origin=lhr&destination=JFK&departure_date=2027-04-01&return_date=2027-04-08&adults=2&cabin=economy"
)

// bookingForm fills in the form on an offer page: its hidden fields as the
// page set them, plus valid details for n passengers. It asks to book; set
// "action" for another step.
func bookingForm(t *testing.T, offerPage string, n int) url.Values {
	t.Helper()
	v := url.Values{}
	for _, m := range anyHidden.FindAllStringSubmatch(offerPage, -1) {
		v.Set(m[1], m[2])
	}
	v.Set("action", "book")
	for _, f := range []string{"offer_id", "form_token", "shown_amount", "shown_currency"} {
		if v.Get(f) == "" {
			t.Fatalf("offer page has no %s field", f)
		}
	}
	for i := range n {
		p := "p" + string(rune('0'+i)) + "_"
		v.Set(p+"title", "ms")
		v.Set(p+"given_name", "Test")
		v.Set(p+"family_name", "Traveler")
		v.Set(p+"born_on", "1990-01-01")
		v.Set(p+"gender", "f")
		v.Set(p+"email", "test@example.com")
		v.Set(p+"phone_number", "+442080160508")
	}
	return v
}

// TestBookingFlow walks search → offer → book → confirmation, then checks a
// second submit of the same form is refused.
func TestBookingFlow(t *testing.T) {
	ts, logs := newTestSite(t)

	resp, body := get(t, ts, searchQuery)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("search status %d", resp.StatusCode)
	}
	m := offerLink.FindStringSubmatch(body)
	if m == nil {
		t.Fatal("no offer link on results page")
	}
	offerID := m[1]

	resp, body = get(t, ts, "/offers/"+offerID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("offer status %d", resp.StatusCode)
	}
	if !strings.Contains(body, `name="p1_given_name"`) || strings.Contains(body, `name="p2_given_name"`) {
		t.Fatal("offer page should have fields for exactly two passengers")
	}

	// Invalid details: form comes back with problems and the same token.
	good := bookingForm(t, body, 2)
	bad := bookingForm(t, body, 2)
	bad.Set("p1_email", "nope")
	resp, body = postForm(t, ts, bad)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Passenger 2: enter a valid email") {
		t.Fatalf("invalid form: status %d, body lacks problem", resp.StatusCode)
	}

	resp, body = postForm(t, ts, good)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Booking confirmed") || !strings.Contains(body, "ord_fake") {
		t.Fatalf("booking: status %d, body %s", resp.StatusCode, body)
	}

	resp, _ = postForm(t, ts, good)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("second submit status %d, want 409", resp.StatusCode)
	}

	if strings.Contains(logs.String(), "Traveler") || strings.Contains(logs.String(), "example.com") {
		t.Error("logs contain passenger details")
	}
}

func TestPagesAndHeaders(t *testing.T) {
	ts, _ := newTestSite(t)
	tests := []struct {
		path   string
		status int
		want   string
	}{
		{"/", http.StatusOK, "Fake data"},
		{"/static/style.css", http.StatusOK, "box-sizing"},
		{searchQuery, http.StatusOK, "Select"},
		{"/search?origin=LH&destination=JFK&departure_date=2027-04-01&adults=1&cabin=economy", http.StatusBadRequest, "three-letter"},
		{"/offers/off_doesnotexist", http.StatusNotFound, "no longer available"},
		{"/offers/not-an-offer", http.StatusNotFound, "isn&#39;t valid"},
		{"/nowhere", http.StatusNotFound, "Page not found"},
		{"/static/", http.StatusNotFound, "Page not found"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			resp, body := get(t, ts, tt.path)
			if resp.StatusCode != tt.status {
				t.Errorf("status %d, want %d", resp.StatusCode, tt.status)
			}
			if !strings.Contains(body, tt.want) {
				t.Errorf("body lacks %q", tt.want)
			}
			for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy"} {
				if resp.Header.Get(h) == "" {
					t.Errorf("missing header %s", h)
				}
			}
			if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "connect-src 'self'") {
				t.Error("CSP lacks connect-src 'self'")
			}
		})
	}
}

func TestBookNeedsKnownAction(t *testing.T) {
	ts, _ := newTestSite(t)
	page, _ := openOffer(t, ts)
	form := bookingForm(t, page, 2)
	form.Del("action")
	resp, body := postForm(t, ts, form)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Form not accepted") {
		t.Fatalf("no action: status %d, want 400", resp.StatusCode)
	}
	// Refusing it didn't use up the form.
	form.Set("action", "book")
	if resp, _ := postForm(t, ts, form); resp.StatusCode != http.StatusOK {
		t.Errorf("same form with an action: status %d, want 200", resp.StatusCode)
	}
}

func TestCrossOriginPostRejected(t *testing.T) {
	ts, _ := newTestSite(t)
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/book", strings.NewReader("offer_id=off_x"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body := readBody(t, resp)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "another website") {
		t.Fatalf("status %d, want 403", resp.StatusCode)
	}
}

func TestOversizedFormRejected(t *testing.T) {
	ts, _ := newTestSite(t)
	resp, _ := postForm(t, ts, url.Values{"offer_id": {"off_x"}, "junk": {strings.Repeat("a", maxFormBytes)}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", resp.StatusCode)
	}
}

// TestPriceChangeAsksAgain: if the price the form showed isn't the current
// price, nothing is booked and the form comes back with the new price.
func TestPriceChangeAsksAgain(t *testing.T) {
	ts, _ := newTestSite(t)
	_, body := get(t, ts, searchQuery)
	offerID := offerLink.FindStringSubmatch(body)[1]
	_, body = get(t, ts, "/offers/"+offerID)

	stale := bookingForm(t, body, 2)
	realPrice := stale.Get("shown_currency") + " " + stale.Get("shown_amount")
	stale.Set("shown_amount", "1.00")
	resp, body := postForm(t, ts, stale)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("status %d, want 409", resp.StatusCode)
	}
	if !strings.Contains(body, "total for your choices is "+realPrice+", not the USD 1.00 shown before") || strings.Contains(body, "Booking confirmed") {
		t.Fatal("page doesn't show the new price")
	}
	// The details typed in are kept.
	if !strings.Contains(body, `name="p0_given_name" value="Test"`) {
		t.Error("passenger details were lost")
	}

	// Submitting the refreshed form books at the real price.
	resp, body = postForm(t, ts, bookingForm(t, body, 2))
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Total paid "+realPrice) {
		t.Fatalf("rebook: status %d", resp.StatusCode)
	}
}
