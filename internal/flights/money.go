package flights

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// ErrCurrencyMismatch means a bag or seat is priced in a different currency from
// the offer, so the two can't be added up or paid together.
var ErrCurrencyMismatch = errors.New("bag or seat priced in a different currency from the offer")

// Total is what the customer pays: the offer's total_amount, plus each chosen
// bag's price times its quantity, plus each seat's price (seats are always
// quantity 1). Seats are passed already resolved from a seat map, see
// ResolveSeats. The sum uses exact decimals (big.Rat), never floats, and
// keeps as many decimal places as the inputs use.
//
// It returns an error if a bag isn't one of the offer's, asks for more than
// the bag's maximum, or if a bag or seat is priced in another currency.
func Total(offer Offer, bags []BagSelection, seats []SeatService) (string, error) {
	sum, ok := new(big.Rat).SetString(offer.TotalAmount)
	if !ok {
		return "", fmt.Errorf("offer amount %q is not a decimal", offer.TotalAmount)
	}
	places := decimalPlaces(offer.TotalAmount)

	options := make(map[string]BagOption, len(offer.Bags))
	for _, b := range offer.Bags {
		options[b.ID] = b
	}
	seen := make(map[string]bool)
	for _, sel := range bags {
		opt, ok := options[sel.ID]
		switch {
		case !ok:
			return "", fmt.Errorf("bag %q is not offered", sel.ID)
		case seen[sel.ID]:
			return "", fmt.Errorf("bag %q chosen twice", sel.ID)
		case sel.Quantity < 1 || sel.Quantity > opt.MaxQuantity:
			return "", fmt.Errorf("bag %q: quantity %d, allowed 1 to %d", sel.ID, sel.Quantity, opt.MaxQuantity)
		case opt.Currency != offer.TotalCurrency:
			return "", fmt.Errorf("bag %q in %s, offer in %s: %w", sel.ID, opt.Currency, offer.TotalCurrency, ErrCurrencyMismatch)
		}
		seen[sel.ID] = true
		price, ok := new(big.Rat).SetString(opt.Amount)
		if !ok {
			return "", fmt.Errorf("bag %q amount %q is not a decimal", sel.ID, opt.Amount)
		}
		sum.Add(sum, price.Mul(price, big.NewRat(int64(sel.Quantity), 1)))
		places = max(places, decimalPlaces(opt.Amount))
	}
	for _, seat := range seats {
		if seat.Currency != offer.TotalCurrency {
			return "", fmt.Errorf("seat %q in %s, offer in %s: %w", seat.ID, seat.Currency, offer.TotalCurrency, ErrCurrencyMismatch)
		}
		price, ok := new(big.Rat).SetString(seat.Amount)
		if !ok {
			return "", fmt.Errorf("seat %q amount %q is not a decimal", seat.ID, seat.Amount)
		}
		sum.Add(sum, price)
		places = max(places, decimalPlaces(seat.Amount))
	}
	// Every input has at most `places` decimals, so this is exact.
	return sum.FloatString(places), nil
}

// CheckPrice returns a *PriceChangedError unless the total for the offer,
// bags and seats is exactly expectedAmount in expectedCurrency. "10.5" equals "10.50";
// an unreadable expected amount counts as changed. Errors from Total (such
// as ErrCurrencyMismatch) are returned as they are.
func CheckPrice(offer Offer, bags []BagSelection, seats []SeatService, expectedAmount, expectedCurrency string) error {
	total, err := Total(offer, bags, seats)
	if err != nil {
		return err
	}
	want, ok := new(big.Rat).SetString(expectedAmount)
	got, _ := new(big.Rat).SetString(total)
	if !ok || want.Cmp(got) != 0 || expectedCurrency != offer.TotalCurrency {
		return &PriceChangedError{Total: total, Currency: offer.TotalCurrency}
	}
	return nil
}

func decimalPlaces(s string) int {
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return len(s) - i - 1
	}
	return 0
}
