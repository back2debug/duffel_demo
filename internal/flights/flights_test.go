package flights

import (
	"errors"
	"testing"
)

func bagOffer() Offer {
	return Offer{
		ID: "off_1", TotalAmount: "454.40", TotalCurrency: "USD",
		Bags: []BagOption{
			{ID: "ase_a", Amount: "20.00", Currency: "USD", MaxQuantity: 1},
			{ID: "ase_b", Amount: "35.5", Currency: "USD", MaxQuantity: 3},
			{ID: "ase_c", Amount: "0.105", Currency: "USD", MaxQuantity: 2},
			{ID: "ase_gbp", Amount: "15.00", Currency: "GBP", MaxQuantity: 1},
		},
	}
}

func TestTotal(t *testing.T) {
	tests := []struct {
		name    string
		bags    []BagSelection
		want    string
		wantErr bool
	}{
		{"no bags", nil, "454.40", false},
		{"one bag", []BagSelection{{"ase_a", 1}}, "474.40", false},
		{"quantity three", []BagSelection{{"ase_b", 3}}, "560.90", false},
		{"two kinds", []BagSelection{{"ase_a", 1}, {"ase_b", 2}}, "545.40", false},
		// 454.40 + 2 × 0.105: floats would drift; big.Rat keeps it exact.
		{"three decimals", []BagSelection{{"ase_c", 2}}, "454.610", false},
		{"over the maximum", []BagSelection{{"ase_a", 2}}, "", true},
		{"zero quantity", []BagSelection{{"ase_b", 0}}, "", true},
		{"negative quantity", []BagSelection{{"ase_b", -1}}, "", true},
		{"unknown bag", []BagSelection{{"ase_x", 1}}, "", true},
		{"same bag twice", []BagSelection{{"ase_b", 1}, {"ase_b", 1}}, "", true},
		{"other currency", []BagSelection{{"ase_gbp", 1}}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Total(bagOffer(), tt.bags, nil)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Fatalf("Total = %q, %v; want %q, error %v", got, err, tt.want, tt.wantErr)
			}
		})
	}

	if _, err := Total(bagOffer(), []BagSelection{{"ase_gbp", 1}}, nil); !errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("currency mismatch: got %v", err)
	}
}

func TestCheckPrice(t *testing.T) {
	tests := []struct {
		name             string
		bags             []BagSelection
		amount, currency string
		changed          bool
	}{
		{"same, no bags", nil, "454.40", "USD", false},
		{"same value, other spelling", nil, "454.4", "USD", false},
		{"same with a bag", []BagSelection{{"ase_a", 1}}, "474.40", "USD", false},
		{"form showed the price without the bag", []BagSelection{{"ase_a", 1}}, "454.40", "USD", true},
		{"higher", nil, "454.41", "USD", true},
		{"lower", nil, "400.00", "USD", true},
		{"other currency", nil, "454.40", "GBP", true},
		{"missing amount", nil, "", "USD", true},
		{"garbage", nil, "abc", "USD", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckPrice(bagOffer(), tt.bags, nil, tt.amount, tt.currency)
			var pc *PriceChangedError
			if got := errors.As(err, &pc); got != tt.changed {
				t.Fatalf("changed = %v, want %v (err %v)", got, tt.changed, err)
			}
		})
	}
	if err := CheckPrice(bagOffer(), []BagSelection{{"ase_gbp", 1}}, nil, "469.40", "USD"); !errors.Is(err, ErrCurrencyMismatch) {
		t.Errorf("mismatch not reported: %v", err)
	}
}
