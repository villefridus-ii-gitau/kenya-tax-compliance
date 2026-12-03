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
