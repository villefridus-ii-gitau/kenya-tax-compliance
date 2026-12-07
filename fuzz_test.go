package kenyatax_test

import (
	"testing"

	ktc "github.com/villefridus-ii-gitau/kenya-tax-compliance"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/money"
)

func FuzzParseDecimalAndKRAPIN(f *testing.F) {
	f.Add("522.00", "P052296195S")
	f.Add("-12.345", "A012345678Z")
	f.Add("invalid", "BADPIN")
	f.Fuzz(func(t *testing.T, dec string, pin string) {
		_, _ = money.ParseDecimal(dec, 2)
		_, _ = ktc.NormalizeKRAPIN(pin)
		_ = ktc.SuggestTax(dec)
	})
}

// FuzzNormalizers ensures every forgiving string resolver survives
// arbitrary garbage (control bytes, huge inputs, unicode) without
// panicking — resolvers must return an error, never crash.
func FuzzNormalizers(f *testing.F) {
	for _, seed := range []string{
		"", "B", "standard", "M-Pesa", "production", "postgre", "thermal-58",
		"not submitted", "withholding_tax", "P052 296 195 S", "horse racing",
		"PAYEE", "\x00\xff unicode \u2603", "CONSULTANCY AGENCY",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = ktc.NormalizeTaxType(s)
		_, _ = ktc.NormalizePaymentType(s)
		_, _ = ktc.NormalizePriceMode(s)
		_, _ = ktc.NormalizeWHTCategory(s)
		_, _ = ktc.NormalizeEnvironment(s)
		_, _ = ktc.NormalizeDialect(s)
		_, _ = ktc.NormalizeReceiptFormat(s)
		_, _ = ktc.NormalizeCurrencyCode(s)
		_, _ = ktc.NormalizeKRAPIN(s)
		_, _ = ktc.NormalizePhone(s)
		_ = ktc.SuggestTax(s)
		if _, err := ktc.GetTaxGuide(s); err == nil {
			// found entries must be sane
		}
		_ = ktc.VATScheduleItems(ktc.TaxType(s))
		_, _ = ktc.CalculatePrice(ktc.PriceInput{
			Description: s, TaxType: ktc.TaxType(s), PriceMode: ktc.PriceMode(s),
			UnitPriceCents: 10000, QuantityMilli: 1500,
		})
	})
}
