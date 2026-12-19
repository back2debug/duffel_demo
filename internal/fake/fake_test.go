package fake

import (
	"context"
	"math/big"
	"testing"
	"time"

	"duffel_demo/internal/flights"
)

// The fake's fare and taxes add up to the total, and the lines to the tax,
// for every option, cabin and trip type.
func TestFakePriceAddsUp(t *testing.T) {
	p := New(func() time.Time { return time.Date(2027, 3, 10, 12, 0, 0, 0, time.UTC) })
	for _, cabin := range []flights.Cabin{"economy", "business"} {
		for _, ret := range []bool{false, true} {
			req := flights.SearchRequest{Origin: "LHR", Destination: "JFK", DepartureDate: time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC), Adults: 3, Cabin: cabin}
			if ret {
				req.ReturnDate = req.DepartureDate.AddDate(0, 0, 7)
			}
			offers, err := p.Search(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range offers {
				pr := o.Price
				if pr.BaseAmount == "" || pr.TaxAmount == "" || len(pr.Taxes) != 4 {
					t.Fatalf("%s: price %+v", o.Airline, pr)
				}
				if sum(t, pr.BaseAmount, pr.TaxAmount) != sum(t, o.TotalAmount) {
					t.Errorf("%s: %s + %s != %s", o.Airline, pr.BaseAmount, pr.TaxAmount, o.TotalAmount)
				}
				var parts []string
				for _, l := range pr.Taxes {
					parts = append(parts, l.Amount)
				}
				if sum(t, parts...) != sum(t, pr.TaxAmount) {
					t.Errorf("%s: tax lines %v != %s", o.Airline, parts, pr.TaxAmount)
				}
			}
		}
	}
}

func sum(t *testing.T, amounts ...string) string {
	t.Helper()
	total := new(big.Rat)
	for _, a := range amounts {
		r, ok := new(big.Rat).SetString(a)
		if !ok {
			t.Fatalf("bad amount %q", a)
		}
		total.Add(total, r)
	}
	return total.FloatString(2)
}
