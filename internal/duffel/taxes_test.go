package duffel

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"duffel_demo/internal/flights"
)

func TestOfferPriceBreakdown(t *testing.T) {
	tests := []struct {
		fixture, id string
		now         time.Time // before the offer expires
		base, tax   string
		lines       []flights.TaxLine
	}{
		// Recorded 2026-12-19. Duffel's test mode labels these UK taxes on a
		// US-only flight; the app shows what the airline sends.
		{"offer_mia_jfk.json", "off_035HUpHYByjpeAPA7m6AOO", time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC), "157.05", "28.27", []flights.TaxLine{
			{Code: "GB", Name: "UK Air Passenger Duty", Amount: "14.13", Currency: "USD"},
			{Code: "UB", Name: "UK airport passenger service charge", Amount: "8.48", Currency: "USD"},
			{Code: "YQ", Name: "Airline fuel and insurance surcharge", Amount: "5.66", Currency: "USD", CarrierImposed: true},
		}},
		// The price-changed route: total is 42.24 but fare + tax is 32.24.
		{"route_lhr_stn_price_changed_offer.json", "off_035H0crxVkRHKS6Tk64tE0", time.Date(2026, 12, 18, 20, 0, 0, 0, time.UTC), "27.32", "4.92", nil},
	}
	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) { w.Write(readFixture(t, tt.fixture)) })
			c.now = func() time.Time { return tt.now }
			o, err := c.GetOffer(context.Background(), tt.id)
			if err != nil {
				t.Fatal(err)
			}
			p := o.Price
			if p.BaseAmount != tt.base || p.BaseCurrency != "USD" || p.TaxAmount != tt.tax || p.TaxCurrency != "USD" {
				t.Errorf("price = %+v", p)
			}
			if tt.lines == nil {
				if len(p.Taxes) == 0 {
					t.Error("no tax lines")
				}
				return
			}
			if len(p.Taxes) != len(tt.lines) {
				t.Fatalf("got %d lines, want %d", len(p.Taxes), len(tt.lines))
			}
			for i := range tt.lines {
				if p.Taxes[i] != tt.lines[i] {
					t.Errorf("line %d = %+v, want %+v", i, p.Taxes[i], tt.lines[i])
				}
			}
		})
	}
}

func TestMapPrice(t *testing.T) {
	line := func(code, name, amount, currency string) taxJSON {
		return taxJSON{Code: code, Name: name, Amount: amount, Currency: currency}
	}
	tests := []struct {
		name     string
		in       taxJSON
		keep     bool
		wantName string
	}{
		{"good", line("US", "US Transportation Tax", "11.58", "USD"), true, "US Transportation Tax"},
		{"no name (unclassified code)", line("ZZ", "", "1.00", "USD"), true, ""},
		{"own currency", line("GB", "UK Air Passenger Duty", "26.00", "GBP"), true, "UK Air Passenger Duty"},
		{"odd code", line("U<S", "Tax", "1.00", "USD"), false, ""},
		{"float amount", line("US", "Tax", "1e3", "USD"), false, ""},
		{"bidi override", line("US", "Tax \u202Eevil", "1.00", "USD"), true, "Tax evil"},
		{"long name", line("US", strings.Repeat("a", 200), "1.00", "USD"), true, strings.Repeat("a", 79) + "…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, dropped := mapPrice("10.00", "USD", "1.00", "USD", []taxJSON{tt.in})
			if (len(p.Taxes) == 1) != tt.keep || (dropped == 1) == tt.keep {
				t.Fatalf("kept %d, dropped %d; want kept %v", len(p.Taxes), dropped, tt.keep)
			}
			if tt.keep && p.Taxes[0].Name != tt.wantName {
				t.Errorf("name = %q, want %q", p.Taxes[0].Name, tt.wantName)
			}
		})
	}
}
