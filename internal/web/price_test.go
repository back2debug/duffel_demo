package web

import (
	"strings"
	"testing"

	"duffel_demo/internal/flights"
)

func lineTexts(lines []summaryLine) []string {
	var out []string
	for _, l := range lines {
		if l.Note != "" {
			out = append(out, "note")
			continue
		}
		out = append(out, l.Label+" "+l.Price)
	}
	return out
}

func TestFareLines(t *testing.T) {
	lines := []flights.TaxLine{
		{Code: "XG", Name: "Government tax", Amount: "20.00", Currency: "USD"},
		{Code: "YQ", Name: "Fuel surcharge", Amount: "5.00", Currency: "USD", CarrierImposed: true},
		{Code: "ZZ", Amount: "1.00", Currency: "USD"},                              // unclassified: no name
		{Code: "GB", Name: "Air Passenger Duty", Amount: "13.00", Currency: "GBP"}, // own currency
	}
	tests := []struct {
		name  string
		price flights.PriceBreakdown
		want  []string
	}{
		{"complete", flights.PriceBreakdown{BaseAmount: "100.00", BaseCurrency: "USD", TaxAmount: "26.00", TaxCurrency: "USD", Taxes: lines},
			[]string{"Fare USD 100.00", "Taxes and fees USD 26.00",
				"Government tax (XG) USD 20.00", "Fuel surcharge (YQ), charged by the airline USD 5.00", "Tax (ZZ) USD 1.00", "Air Passenger Duty (GB) GBP 13.00", "note"}},
		// Duffel's test price change raises the total but not fare or tax.
		{"doesn't add up", flights.PriceBreakdown{BaseAmount: "90.00", BaseCurrency: "USD", TaxAmount: "26.00", TaxCurrency: "USD"},
			[]string{"Includes taxes and fees USD 26.00"}},
		{"no fare", flights.PriceBreakdown{TaxAmount: "26.00", TaxCurrency: "USD"},
			[]string{"Includes taxes and fees USD 26.00"}},
		{"fare in another currency", flights.PriceBreakdown{BaseAmount: "100.00", BaseCurrency: "EUR", TaxAmount: "26.00", TaxCurrency: "USD"},
			[]string{"Includes taxes and fees USD 26.00"}},
		{"tax in another currency", flights.PriceBreakdown{BaseAmount: "100.00", BaseCurrency: "USD", TaxAmount: "26.00", TaxCurrency: "EUR", Taxes: lines}, nil},
		{"no tax given", flights.PriceBreakdown{BaseAmount: "126.00", BaseCurrency: "USD", Taxes: lines}, nil},
		{"nothing", flights.PriceBreakdown{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := lineTexts(fareLines(tt.price, "126.00", "USD"))
			if strings.Join(got, " | ") != strings.Join(tt.want, " | ") {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

// The fake shows the split, and the confirmation repeats the tax.
func TestPagesShowFareAndTaxes(t *testing.T) {
	ts, _ := newTestSite(t)
	_, body := get(t, ts, searchQuery)
	_, page := get(t, ts, "/offers/"+offerLink.FindStringSubmatch(body)[1])
	for _, want := range []string{`<tr class="level1"><td>Fare</td>`, `<tr class="level1"><td>Taxes and fees</td>`,
		"Government passenger tax (XG)", "Airline fuel surcharge (YQ), charged by the airline", taxNote} {
		if !strings.Contains(page, want) {
			t.Errorf("passenger page lacks %q", want)
		}
	}
	form := bookingForm(t, page, 2)
	form.Set("action", "seats")
	_, seats := postForm(t, ts, form)
	if !strings.Contains(seats, "Government passenger tax (XG)") {
		t.Error("seat page lacks the tax lines")
	}
	resp, done := postForm(t, ts, seatForm(seats, "book", nil))
	if resp.StatusCode != 200 || !strings.Contains(done, "Total includes taxes and fees on the flights") || !strings.Contains(done, "Security fee (XS)") {
		t.Errorf("confirmation (status %d) lacks the taxes", resp.StatusCode)
	}
	if !strings.Contains(page, `placeholder="+12125550100"`) {
		t.Error("phone example should be a US number")
	}
}
