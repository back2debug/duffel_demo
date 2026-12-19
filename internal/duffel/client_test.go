package duffel

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"duffel_demo/internal/flights"
)

const testToken = "duffel_test_unit"

// redirectTransport sends every request to the test server instead of
// api.duffel.com, after checking it was addressed to Duffel's fixed host.
type redirectTransport struct {
	t      *testing.T
	target *url.URL
}

func (rt redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.Host != "api.duffel.com" {
		rt.t.Errorf("request to %s://%s, want https://api.duffel.com", req.URL.Scheme, req.URL.Host)
	}
	req = req.Clone(req.Context())
	req.URL.Scheme = rt.target.Scheme
	req.URL.Host = rt.target.Host
	return http.DefaultTransport.RoundTrip(req)
}

func newTestClient(t *testing.T, h http.HandlerFunc) (*Client, *bytes.Buffer) {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	target, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	httpClient := NewHTTPClient()
	httpClient.Transport = redirectTransport{t: t, target: target}

	var logs bytes.Buffer
	c, err := New(testToken, httpClient, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return c, &logs
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var searchReq = flights.SearchRequest{
	Origin:        "LHR",
	Destination:   "JFK",
	DepartureDate: time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC),
	ReturnDate:    time.Date(2027, 4, 8, 0, 0, 0, 0, time.UTC),
	Adults:        2,
	Cabin:         flights.CabinEconomy,
}

func TestNewRejectsNonTestTokens(t *testing.T) {
	tests := []struct {
		token string
		ok    bool
	}{
		{"duffel_test_abc123", true},
		{"duffel_live_abc123", false},
		{"abc123", false},
		{"", false},
		{"duffel_test_abc 123", false},
		{"duffel_test_abc\n123", false},
	}
	for _, tt := range tests {
		_, err := New(tt.token, NewHTTPClient(), slog.New(slog.DiscardHandler))
		if (err == nil) != tt.ok {
			t.Errorf("New(%q) error = %v, want ok=%v", tt.token, err, tt.ok)
		}
		if err != nil && tt.token != "" && strings.Contains(err.Error(), tt.token) {
			t.Errorf("error message contains the token: %v", err)
		}
	}
}

// TestSearchRequest checks the exact request Duffel receives.
func TestSearchRequest(t *testing.T) {
	amOnly := searchReq
	amOnly.DepartureTime = flights.TimeWindows()[0] // AM
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/air/offer_requests" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		if got := r.URL.Query(); got.Get("return_offers") != "true" || got.Get("supplier_timeout") != "10000" {
			t.Errorf("query = %v", got)
		}
		want := map[string]string{
			"Authorization":  "Bearer " + testToken,
			"Duffel-Version": "v2",
			"Accept":         "application/json",
			"Content-Type":   "application/json",
			// Added by Go's transport, not by our code.
			"Accept-Encoding": "gzip",
		}
		for k, v := range want {
			if got := r.Header.Get(k); got != v {
				t.Errorf("header %s = %q, want %q", k, got, v)
			}
		}

		var body struct {
			Data offerRequestBody `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		wantBody := offerRequestBody{
			Slices: []sliceRequest{
				// The outbound asks for AM; the return, any time, sends none.
				{Origin: "LHR", Destination: "JFK", DepartureDate: "2027-04-01", DepartureTime: &timeRange{From: "00:00", To: "11:59"}},
				{Origin: "JFK", Destination: "LHR", DepartureDate: "2027-04-08"},
			},
			Passengers: []passengerRequest{{Type: "adult"}, {Type: "adult"}},
			CabinClass: "economy",
		}
		gotJSON, _ := json.Marshal(body.Data)
		wantJSON, _ := json.Marshal(wantBody)
		if !bytes.Equal(gotJSON, wantJSON) {
			t.Errorf("body\n got %s\nwant %s", gotJSON, wantJSON)
		}

		w.Header().Set("X-Request-Id", "req_search_1")
		w.WriteHeader(http.StatusCreated)
		w.Write(readFixture(t, "offer_request.json"))
	})

	if _, err := c.Search(context.Background(), amOnly); err != nil {
		t.Fatal(err)
	}
}

func TestSearchMapsOffers(t *testing.T) {
	c, logs := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", "req_search_2")
		w.WriteHeader(http.StatusCreated)
		w.Write(readFixture(t, "offer_request.json"))
	})

	offers, err := c.Search(context.Background(), searchReq)
	if err != nil {
		t.Fatal(err)
	}
	if len(offers) != 2 {
		t.Fatalf("got %d offers, want 2", len(offers))
	}

	direct := offers[0]
	if direct.ID != "off_0000AT1testDirectOffer" || direct.Airline != "Duffel Airways" ||
		direct.TotalAmount != "524.10" || direct.TotalCurrency != "USD" || direct.Cabin != flights.CabinEconomy {
		t.Errorf("direct offer = %+v", direct)
	}
	if len(direct.Passengers) != 2 || direct.Passengers[1].ID != "pas_0000AT1testPassengerB" {
		t.Errorf("passengers = %+v", direct.Passengers)
	}
	s := direct.Slices[0]
	if s.Origin != "LHR" || s.Destination != "JFK" || s.Duration != 7*time.Hour+45*time.Minute || s.Stops() != 0 {
		t.Errorf("slice = %+v", s)
	}
	seg := s.Segments[0]
	wantDep := time.Date(2027, 4, 1, 9, 15, 0, 0, time.UTC)
	if seg.FlightNumber != "ZZ0101" || !seg.DepartingAt.Equal(wantDep) {
		t.Errorf("segment = %+v", seg)
	}

	connect := offers[1].Slices[0]
	if connect.Stops() != 1 || connect.Duration != 25*time.Hour+5*time.Minute {
		t.Errorf("connecting slice = %+v", connect)
	}
	if connect.Segments[0].OperatingAirline != "Partner Test Air" {
		t.Errorf("operating airline = %q", connect.Segments[0].OperatingAirline)
	}

	if !strings.Contains(logs.String(), "request_id=req_search_2") || !strings.Contains(logs.String(), "status=201") {
		t.Errorf("log lacks request id or status: %s", logs)
	}
	if strings.Contains(logs.String(), testToken) {
		t.Error("log contains the token")
	}
}

func TestParseISODuration(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"PT7H45M", 7*time.Hour + 45*time.Minute, true},
		{"PT02H26M", 2*time.Hour + 26*time.Minute, true},
		{"PT45M", 45 * time.Minute, true},
		{"PT1H", time.Hour, true},
		{"P1DT2H", 26 * time.Hour, true},
		{"P1D", 24 * time.Hour, true},
		{"PT30S", 30 * time.Second, true},
		{"", 0, false},
		{"P", 0, false},
		{"PT", 0, false},
		{"7H45M", 0, false},
		{"PT7.5H", 0, false},
		{"P1Y", 0, false},
	}
	for _, tt := range tests {
		got, err := parseISODuration(tt.in)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("parseISODuration(%q) = %v, %v; want %v ok=%v", tt.in, got, err, tt.want, tt.ok)
		}
	}
}

// Error text is logged, so it keeps codes and field pointers but never
// Duffel's free-text messages. source is an object for validation errors
// and a string for airline errors.
func TestAPIErrorTextLeavesOutMessages(t *testing.T) {
	var e APIError
	e.Status, e.ReqID = 422, "req_1"
	if err := json.Unmarshal([]byte(`[
		{"code":"validation_type","message":"bob@example.com is invalid","source":{"field":"email","pointer":"/passengers/0/email"}},
		{"code":"offer_no_longer_available","message":"Please select another offer","source":"duffel_airways"}]`), &e.Errors); err != nil {
		t.Fatal(err)
	}
	want := "duffel status 422; validation_type at /passengers/0/email; offer_no_longer_available (request_id req_1)"
	if got := e.Error(); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
