package web

import (
	"fmt"
	"math/big"

	"duffel_demo/internal/flights"
)

// taxNote goes under the airline's tax lines. Duffel says they can cover only
// part of the tax, so they're never added up or checked against the total.
const taxNote = "Taxes and fees are as itemised by the airline, which may not list every charge."

// fareLines splits the flight price into fare and taxes, with the airline's
// tax lines under the taxes. The split is shown only when it is complete:
// fare and tax in the offer's currency and adding up to the flight price.
// With only the tax given it says the price includes it. With neither it
// adds nothing.
func fareLines(p flights.PriceBreakdown, total, currency string) []summaryLine {
	if p.TaxAmount == "" || p.TaxCurrency != currency {
		return nil
	}
	var lines []summaryLine
	if p.BaseAmount != "" && p.BaseCurrency == currency && addsUp(total, p.BaseAmount, p.TaxAmount) {
		lines = append(lines,
			summaryLine{Level: 1, Label: "Fare", Price: formatMoney(p.BaseAmount, currency)},
			summaryLine{Level: 1, Label: "Taxes and fees", Price: formatMoney(p.TaxAmount, currency)})
	} else {
		lines = append(lines, summaryLine{Level: 1, Label: "Includes taxes and fees", Price: formatMoney(p.TaxAmount, currency)})
	}
	return append(lines, taxLines(p.Taxes, 2)...)
}

// taxLines lists the airline's own tax lines, each in its own currency.
func taxLines(taxes []flights.TaxLine, level int) []summaryLine {
	if len(taxes) == 0 {
		return nil
	}
	var lines []summaryLine
	for _, t := range taxes {
		label := t.Name
		if label == "" {
			label = "Tax"
		}
		label = fmt.Sprintf("%s (%s)", label, t.Code)
		if t.CarrierImposed {
			label += ", charged by the airline"
		}
		lines = append(lines, summaryLine{Level: level, Label: label, Price: formatMoney(t.Amount, t.Currency)})
	}
	return append(lines, summaryLine{Level: level, Note: taxNote})
}

// bookedTaxLines is the tax part of a confirmed booking's price.
func bookedTaxLines(b flights.Booking) []summaryLine {
	p := b.Price
	if p.TaxAmount == "" || p.TaxCurrency != b.TotalCurrency {
		return nil
	}
	lines := []summaryLine{{Label: "Total includes taxes and fees on the flights", Price: formatMoney(p.TaxAmount, p.TaxCurrency)}}
	return append(lines, taxLines(p.Taxes, 1)...)
}

// addsUp reports whether parts sum exactly to total. All are decimal strings.
func addsUp(total string, parts ...string) bool {
	want, ok := new(big.Rat).SetString(total)
	if !ok {
		return false
	}
	sum := new(big.Rat)
	for _, s := range parts {
		r, ok := new(big.Rat).SetString(s)
		if !ok {
			return false
		}
		sum.Add(sum, r)
	}
	return sum.Cmp(want) == 0
}
