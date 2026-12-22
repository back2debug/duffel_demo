package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"duffel_demo/internal/webhook"
)

// canary is a made-up token. If it shows up anywhere the browser or the
// logs can see, the key has leaked.
const canary = "duffel_test_canary"

// lockedBuffer collects log output from concurrent handlers.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// toFakeDuffel sends requests meant for https://api.duffel.com to the fake.
type toFakeDuffel struct{ target *url.URL }

func (t toFakeDuffel) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = t.target.Scheme, t.target.Host
	return http.DefaultTransport.RoundTrip(req)
}

const fixtureOfferID = "off_0000AT1testDirectOffer"

// fakeDuffel imitates the Duffel calls the app makes, using saved
// responses. A search from origin "ERR" fails, and so does an order for
// family name "Broke", so the error pages get checked too.
type fakeDuffel struct {
	mu       sync.Mutex
	sawToken bool
	offerReq []byte
	offer    []byte
	seatMaps []byte
	order    []byte
}

func newFakeDuffel(t *testing.T) *fakeDuffel {
	read := func(name string) []byte {
		b, err := os.ReadFile("internal/duffel/testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	// The real LHR to JFK seat map, moved onto offer.json's flight and
	// passengers.
	seatMaps := read("seat_maps_lhr_jfk.json")
	for from, to := range map[string]string{
		"seg_0000BDaSTIU7uuOnvq5L60": "seg_0000AT1testSegment1",
		"pas_0000BDaSTIMKNuA1XeR6wO": "pas_0000AT1testPassengerA",
		"pas_0000BDaSTIMKNuA1XeR6wP": "pas_0000AT1testPassengerB",
	} {
		seatMaps = bytes.ReplaceAll(seatMaps, []byte(from), []byte(to))
	}
	return &fakeDuffel{offerReq: read("offer_request.json"), offer: read("offer.json"), seatMaps: seatMaps, order: read("order.json")}
}

func (f *fakeDuffel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") == "Bearer "+canary {
		f.sawToken = true
	}
	w.Header().Set("Content-Type", "application/json")
	// A misbehaving server that echoes the token back, in a header on every
	// response and in the search body. The API details panel must still
	// never show it.
	w.Header().Set("X-Echo", r.Header.Get("Authorization"))
	fail := func(status int, code, requestID string) {
		w.Header().Set("X-Request-Id", requestID)
		w.WriteHeader(status)
		io.WriteString(w, `{"errors":[{"type":"api_error","code":"`+code+`","title":"Failed","message":"Failed on purpose"}],"meta":{"status":`+strconv.Itoa(status)+`,"request_id":"`+requestID+`"}}`)
	}

	switch {
	case r.Method == "POST" && r.URL.Path == "/air/offer_requests":
		if body, _ := io.ReadAll(r.Body); bytes.Contains(body, []byte(`"origin":"ERR"`)) {
			fail(502, "airline_internal", "req_search_error")
			return
		}
		w.Header().Set("X-Request-Id", "req_search_ok")
		w.WriteHeader(http.StatusCreated)
		echo, _ := json.Marshal(r.Header.Get("Authorization"))
		w.Write(bytes.Replace(f.offerReq, []byte(`"data": {`), []byte(`"data": {"echo": `+string(echo)+`, "client_key": "ck_secret_canary", `), 1))

	case r.Method == "GET" && r.URL.Path == "/air/offers/"+fixtureOfferID:
		w.Header().Set("X-Request-Id", "req_offer_ok")
		w.Write(f.offer)

	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/air/offers/"):
		fail(404, "not_found", "req_offer_missing")

	case r.Method == "GET" && r.URL.Path == "/air/seat_maps":
		if r.URL.Query().Get("offer_id") != fixtureOfferID {
			io.WriteString(w, `{"data":[]}`)
			return
		}
		w.Header().Set("X-Request-Id", "req_seat_maps")
		w.Write(f.seatMaps)

	case r.Method == "POST" && r.URL.Path == "/air/orders":
		if body, _ := io.ReadAll(r.Body); bytes.Contains(body, []byte(`"family_name":"Broke"`)) {
			fail(422, "insufficient_balance", "req_order_broke")
			return
		}
		w.Header().Set("X-Request-Id", "req_order_ok")
		w.WriteHeader(http.StatusCreated)
		w.Write(f.order)

	default:
		fail(404, "not_found", "req_unknown_path")
	}
}

type testApp struct {
	t   *testing.T
	srv *httptest.Server
}

type response struct {
	status int
	header http.Header
	body   string
}

func (a testApp) do(method, path, body, fetchSite string) response {
	a.t.Helper()
	req, err := http.NewRequest(method, a.srv.URL+path, strings.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	if method == "POST" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if fetchSite != "" {
		req.Header.Set("Sec-Fetch-Site", fetchSite)
	}
	resp, err := a.srv.Client().Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		a.t.Fatal(err)
	}
	return response{resp.StatusCode, resp.Header, string(b)}
}

var hiddenField = regexp.MustCompile(`<input type="hidden" name="([A-Za-z0-9_]+)" value="([^"]*)">`)

// bookingForm opens the offer page and fills in its form for two adults.
func (a testApp) bookingForm(familyName string) url.Values {
	a.t.Helper()
	page := a.do("GET", "/offers/"+fixtureOfferID, "", "")
	if page.status != http.StatusOK {
		a.t.Fatalf("offer page status %d", page.status)
	}
	v := url.Values{"action": {"book"}}
	for _, m := range hiddenField.FindAllStringSubmatch(page.body, -1) {
		v.Set(m[1], m[2])
	}
	for _, p := range []string{"p0_", "p1_"} {
		v.Set(p+"title", "ms")
		v.Set(p+"given_name", "Test")
		v.Set(p+"family_name", familyName)
		v.Set(p+"born_on", "1990-01-01")
		v.Set(p+"gender", "f")
		v.Set(p+"email", "test@example.com")
		v.Set(p+"phone_number", "+442080160508")
	}
	return v
}

// TestTokenNeverLeaks starts the app with a canary token and a fake Duffel,
// requests every page and error page, and checks the token appears in no
// response body, header or log line.
func TestTokenNeverLeaks(t *testing.T) {
	duffel := newFakeDuffel(t)
	duffelServer := httptest.NewServer(duffel)
	defer duffelServer.Close()
	target, err := url.Parse(duffelServer.URL)
	if err != nil {
		t.Fatal(err)
	}

	var logs lockedBuffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	now := func() time.Time { return time.Date(2027, 3, 10, 12, 0, 0, 0, time.UTC) }
	handler, err := newApp(canary, &http.Client{Timeout: 5 * time.Second, Transport: toFakeDuffel{target}}, logger, now, true)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()
	app := testApp{t: t, srv: srv}

	search := "/search?origin=LHR&destination=JFK&departure_date=2027-04-01&adults=2&cabin=economy"
	var responses []response
	check := func(name string, r response, wantStatus int, wantText string) {
		t.Helper()
		responses = append(responses, r)
		if r.status != wantStatus {
			t.Errorf("%s: status %d, want %d", name, r.status, wantStatus)
		}
		if !strings.Contains(r.body, wantText) {
			t.Errorf("%s: page lacks %q", name, wantText)
		}
	}

	check("home", app.do("GET", "/", "", ""), 200, "Search flights")
	check("stylesheet", app.do("GET", "/static/style.css", "", ""), 200, "box-sizing")
	results := app.do("GET", search, "", "")
	check("search results", results, 200, "USD 524.10")
	for _, want := range []string{"POST https://api.duffel.com/air/offer_requests", "Authorization: Bearer (token not shown)", "X-Echo: Bearer (token removed)", `&#34;echo&#34;: &#34;Bearer (token removed)&#34;`, `&#34;client_key&#34;: &#34;(removed)&#34;`} {
		if !strings.Contains(results.body, want) {
			t.Errorf("API details lack %q", want)
		}
	}
	if strings.Contains(results.body, "ck_secret_canary") {
		t.Error("API details show a client key")
	}
	check("search invalid", app.do("GET", "/search?origin=L1&destination=JFK", "", ""), 400, "three-letter")
	check("search Duffel error", app.do("GET", "/search?origin=ERR&destination=JFK&departure_date=2027-04-01&adults=1&cabin=economy", "", ""), 502, "Request ID: req_search_error")
	check("offer page", app.do("GET", "/offers/"+fixtureOfferID, "", ""), 200, "Passenger 2")
	check("offer gone", app.do("GET", "/offers/off_0000AT1missing", "", ""), 404, "Request ID: req_offer_missing")
	check("offer bad id", app.do("GET", "/offers/nope", "", ""), 404, "isn&#39;t valid")
	check("not found", app.do("GET", "/nowhere", "", ""), 404, "Page not found")

	good := app.bookingForm("Traveler")
	check("book cross-site", app.do("POST", "/book", good.Encode(), "cross-site"), 403, "another website")
	check("book bad form", app.do("POST", "/book", "offer_id=bad", "same-origin"), 400, "missing its offer")
	invalid := app.bookingForm("Traveler")
	invalid.Set("p0_email", "nope")
	check("book invalid details", app.do("POST", "/book", invalid.Encode(), "same-origin"), 400, "valid email")

	seats := app.bookingForm("Traveler")
	seats.Set("action", "seats")
	check("seat page", app.do("POST", "/book", seats.Encode(), "same-origin"), 200, "Duffel API details: 2 calls for this page")

	check("book confirmed", app.do("POST", "/book", good.Encode(), "same-origin"), 200, "FAKE01")
	check("book form reused", app.do("POST", "/book", good.Encode(), "same-origin"), 409, "already submitted")
	check("book failed", app.do("POST", "/book", app.bookingForm("Broke").Encode(), "same-origin"), 402, "Error code: insufficient_balance")

	for _, r := range responses {
		if strings.Contains(r.body, canary) {
			t.Errorf("a response body contains the token")
		}
		for name, values := range r.header {
			for _, v := range values {
				if strings.Contains(v, canary) {
					t.Errorf("response header %s contains the token", name)
				}
			}
		}
	}

	duffel.mu.Lock()
	if !duffel.sawToken {
		t.Error("fake Duffel never received the token, so the test proves nothing")
	}
	duffel.mu.Unlock()

	for i, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, canary) {
			t.Errorf("log line %d contains the token", i+1)
		}
		// Duffel's error messages are free text and stay out of the logs too.
		for _, private := range []string{"Traveler", "test@example.com", "+442080160508", "1990-01-01", "Failed on purpose"} {
			if strings.Contains(line, private) {
				t.Errorf("log line %d contains passenger detail %q", i+1, private)
			}
		}
	}
	for _, id := range []string{"req_search_ok", "req_offer_ok", "req_order_ok", "req_order_broke"} {
		if !strings.Contains(logs.String(), "request_id="+id) {
			t.Errorf("logs lack Duffel request ID %s", id)
		}
	}
}

func TestRefusesLiveToken(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	_, err := newApp("duffel_live_secret123", &http.Client{}, logger, time.Now, false)
	if err == nil {
		t.Fatal("app started with a live token")
	}
	if strings.Contains(err.Error(), "secret123") || strings.Contains(logs.String(), "secret123") {
		t.Error("the rejected token was printed")
	}
}

func TestNoTokenUsesFakeData(t *testing.T) {
	handler, err := newApp("", &http.Client{}, slog.New(slog.DiscardHandler), time.Now, false)
	if err != nil {
		t.Fatal(err)
	}
	app := httptest.NewServer(handler)
	defer app.Close()
	resp, err := app.Client().Get(app.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Contains(body, []byte("Fake data")) {
		t.Error("no fake data banner without a token")
	}
}

func TestWebhookRoute(t *testing.T) {
	site, err := newApp("", &http.Client{}, slog.New(slog.DiscardHandler), time.Now, false)
	if err != nil {
		t.Fatal(err)
	}
	handler := withWebhooks(site, webhook.New("secret", io.Discard, slog.New(slog.DiscardHandler)))
	for _, tt := range []struct {
		method, path string
		want         int
	}{
		{"POST", "/webhooks/duffel", 400}, // reaches the receiver, which wants a signature
		{"GET", "/webhooks/duffel", 404},
		{"GET", "/", 200},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
		if rec.Code != tt.want {
			t.Errorf("%s %s: status %d, want %d", tt.method, tt.path, rec.Code, tt.want)
		}
	}
}
