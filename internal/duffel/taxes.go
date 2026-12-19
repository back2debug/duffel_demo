package duffel

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"duffel_demo/internal/flights"
)

// taxJSON is one line of tax_breakdown. Duffel documents name, description
// and carrier_imposed as nullable.
type taxJSON struct {
	Code           string `json:"code"`
	Name           string `json:"name"`
	Amount         string `json:"amount"`
	Currency       string `json:"currency"`
	CarrierImposed *bool  `json:"carrier_imposed"`
}

const (
	maxTaxLines   = 40
	maxTaxNameLen = 80
)

var taxCodePattern = regexp.MustCompile(`^[A-Z0-9]{1,4}$`)

// mapPrice keeps the parts of a fare and tax breakdown that are well formed
// and drops the rest. Following Duffel's docs, the lines are not checked
// against tax_amount (they can add up to less) and nothing is computed from
// them. It returns how many lines it dropped.
func mapPrice(base, baseCurrency, tax, taxCurrency string, lines []taxJSON) (flights.PriceBreakdown, int) {
	var p flights.PriceBreakdown
	if amountPattern.MatchString(base) && currencyPattern.MatchString(baseCurrency) {
		p.BaseAmount, p.BaseCurrency = base, baseCurrency
	}
	if amountPattern.MatchString(tax) && currencyPattern.MatchString(taxCurrency) {
		p.TaxAmount, p.TaxCurrency = tax, taxCurrency
	}
	dropped := 0
	for _, l := range lines {
		if len(p.Taxes) == maxTaxLines || !taxCodePattern.MatchString(l.Code) ||
			!amountPattern.MatchString(l.Amount) || !currencyPattern.MatchString(l.Currency) {
			dropped++
			continue
		}
		p.Taxes = append(p.Taxes, flights.TaxLine{
			Code:           l.Code,
			Name:           cleanText(l.Name, maxTaxNameLen),
			Amount:         l.Amount,
			Currency:       l.Currency,
			CarrierImposed: l.CarrierImposed != nil && *l.CarrierImposed,
		})
	}
	return p, dropped
}

// cleanText makes a name from Duffel safe to show as one short line: control
// and formatting characters (such as bidi overrides) become spaces, runs of
// spaces become one, and it's cut to max characters. HTML escaping is left to
// html/template.
func cleanText(s string, max int) string {
	if !utf8.ValidString(s) {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > max {
		s = strings.TrimSpace(string([]rune(s)[:max-1])) + "…"
	}
	return s
}
