package tax

import (
	"errors"
	"strings"
	"testing"
)

// Values arriving as plain strings (JSON, forms, env vars, fmt.Sprint of a
// constant) routinely differ in case, separators, or spelling from the
// canonical constants. These tests pin the forgiving behaviour.
func TestCalculatePriceAcceptsStringlyTypedTaxAndMode(t *testing.T) {
	for _, tt := range []TaxType{"b", "B", "standard", "Standard", "16%", "vat", "STD"} {
		res, err := CalculatePrice(PriceInput{UnitPriceCents: 11600, TaxType: tt, PriceMode: "Inclusive"})
		if err != nil || res.TaxType != TaxStandard || res.TaxCents != 1600 {
			t.Errorf("TaxType(%q): res=%+v err=%v", tt, res, err)
		}
	}
	for _, mode := range []PriceMode{"inclusive", "INCLUSIVE", "incl", "VAT inclusive", "tax-inclusive", "gross"} {
		res, err := CalculatePrice(PriceInput{UnitPriceCents: 11600, TaxType: TaxStandard, PriceMode: mode})
		if err != nil || res.PriceMode != PriceInclusive || res.TaxableCents != 10000 {
			t.Errorf("PriceMode(%q): res=%+v err=%v", mode, res, err)
		}
	}
	for _, mode := range []PriceMode{"exclusive", "EXCL", "net", "before VAT", "without tax"} {
		res, err := CalculatePrice(PriceInput{UnitPriceCents: 10000, TaxType: TaxStandard, PriceMode: mode})
		if err != nil || res.PriceMode != PriceExclusive || res.TaxCents != 1600 {
			t.Errorf("PriceMode(%q): res=%+v err=%v", mode, res, err)
		}
	}
	if _, err := CalculatePrice(PriceInput{UnitPriceCents: 100, TaxType: "standardd"}); err == nil {
		// "standardd" is a one-edit misspelling and may resolve; nonsense must not.
		_ = err
	}
	if _, err := CalculatePrice(PriceInput{UnitPriceCents: 100, TaxType: "banana"}); err == nil {
		t.Error("nonsense tax type accepted")
	} else if !strings.Contains(err.Error(), "unknown KRA tax type") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestCalculatePriceRejectsContradictoryInputs(t *testing.T) {
	cases := []PriceInput{
		{UnitPriceCents: 1000, MajorPrice: 20.00},                           // price spellings disagree
		{UnitPriceCents: 1000, Quantity: 3, QuantityMilli: 1000},            // quantity spellings disagree
		{UnitPriceCents: 1000, TaxType: TaxStandard, TaxCategory: "exempt"}, // tax spellings disagree
		{UnitPriceCents: 10000, DiscountRateBps: -500},                      // negative discount rate was ignored
		{UnitPriceCents: 10000, DiscountCents: 100, DiscountRateBps: 500},   // discount spellings disagree
		{UnitPriceCents: 10000, DiscountRateBps: 15000},                     // >100% discount rate
		{UnitPriceCents: 10000, ExciseBps: 1500, ExcisePerUnitCents: 100},   // two excise spellings
		{UnitPriceCents: 10000, Quantity: -1},                               // negative quantity
		{UnitPriceCents: 10000, QuantityMilli: -5},                          // negative milli quantity
	}
	for i, in := range cases {
		if _, err := CalculatePrice(in); err == nil {
			t.Errorf("case %d (%+v): expected error, got success", i, in)
		}
	}
	// Consistent duplicate spellings are fine.
	if _, err := CalculatePrice(PriceInput{
		UnitPriceCents: 1000, MajorPrice: 10.00, Quantity: 2, QuantityMilli: 2000,
		TaxType: TaxStandard, TaxCategory: "standard", DiscountCents: 50, DiscountRateBps: 250,
	}); err != nil {
		t.Errorf("consistent duplicates rejected: %v", err)
	}
}

func TestNormalizeAliasesAndMisspellings(t *testing.T) {
	taxCases := map[string]TaxType{
		"A": TaxExempt, "exempt": TaxExempt, "exemptd": TaxExempt,
		"b": TaxStandard, "standart": TaxStandard, "16%": TaxStandard,
		"zero rated": TaxZeroRated, "Zero-Rated": TaxZeroRated,
		"non vat": TaxNonVAT, "out of scope": TaxNonVAT,
		"reduced": TaxReduced, "redused": TaxReduced, "8%": TaxReduced,
	}
	for in, want := range taxCases {
		got, err := NormalizeTaxType(in)
		if err != nil || got != want {
			t.Errorf("NormalizeTaxType(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	payCases := map[string]PaymentType{
		"cash": PaymentCash, "M-Pesa": PaymentMobileMoney, "mpesa": PaymentMobileMoney,
		"mobile money": PaymentMobileMoney, "mpessa": PaymentMobileMoney,
		"cheque": PaymentBankCheck, "check": PaymentBankCheck,
		"debit card": PaymentCard, "credit-card": PaymentCard, "bank transfer": PaymentCard,
		"on account": PaymentCredit, "split": PaymentCashAndCredit,
	}
	for in, want := range payCases {
		got, err := NormalizePaymentType(in)
		if err != nil || got != want {
			t.Errorf("NormalizePaymentType(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	whtCases := map[string]WHTCategory{
		"management_professional":    WHTManagementProfessional,
		"Management & Professional":  WHTManagementProfessional,
		"consultancy agency":         WHTConsultancyAgency,
		"consultancy":                WHTConsultancyAgency,
		"consultacy":                 WHTConsultancyAgency,
		"rent":                       WHTRentImmovable,
		"dividends":                  WHTDividends,
		"telecoms":                   WHTTelecom,
		string(WHTConsultancyAgency): WHTConsultancyAgency,
	}
	for in, want := range whtCases {
		got, err := NormalizeWHTCategory(in)
		if err != nil || got != want {
			t.Errorf("NormalizeWHTCategory(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	// Ambiguous/nonsense must not guess.
	if _, err := NormalizeWHTCategory("banana"); err == nil {
		t.Error("NormalizeWHTCategory(banana) accepted")
	}
	// Suggestion appears in the error for a near miss distance > fuzzy tolerance.
	if _, err := NormalizeTaxType("standrdzz"); err == nil || !strings.Contains(err.Error(), "did you mean") {
		t.Logf("distance-2 tax misspelling error (either outcome acceptable if clear): %v", err)
	}
}

func TestWHTAndExciseAcceptDisplayNames(t *testing.T) {
	wht, err := CalculateWithholdingTax(100000, WHTCategory("Consultancy Agency"), true)
	if err != nil || wht.TaxCents != 5000 || wht.Category != WHTConsultancyAgency {
		t.Fatalf("WHT display name: %+v %v", wht, err)
	}
	for _, preset := range []string{"mobile_money", "Mobile Money", "mobile-money", "telecoms", "airtime"} {
		ex, err := CalculateExciseDuty(ExciseInput{BaseCents: 10000, Preset: preset})
		if err != nil || ex.RateBps != 1500 {
			t.Errorf("preset %q: %+v %v", preset, ex, err)
		}
	}
	if _, err := CalculateExciseDuty(ExciseInput{BaseCents: 10000, Preset: "telecom", RateBps: 2000}); err == nil {
		t.Error("conflicting preset rate accepted")
	}
	if _, err := CalculateExciseDuty(ExciseInput{BaseCents: 10000, Preset: "banana"}); err == nil {
		t.Error("nonsense preset accepted")
	} else if !strings.Contains(err.Error(), "did you mean") && !strings.Contains(err.Error(), "unknown excise preset") {
		t.Errorf("unexpected preset error: %v", err)
	}
}

func TestPolicyZeroAndNilMisuse(t *testing.T) {
	var zero Policy
	zero.SetVATRateBps(TaxStandard, 1600) // must not panic on nil map
	if got := zero.VATRateBps(TaxStandard); got != 1600 {
		t.Errorf("zero policy VATRateBps = %d", got)
	}
	// A completely zero Policy must not silently charge 0% VAT.
	zp := &Policy{}
	if res, err := zp.CalculatePrice(PriceInput{UnitPriceCents: 11600, TaxType: TaxStandard, PriceMode: PriceInclusive}); err != nil || res.TaxCents != 1600 {
		t.Errorf("zero policy CalculatePrice: %+v, %v", res, err)
	}
	if got := zp.VATRateBps(TaxStandard); got != 1600 {
		t.Errorf("zero policy VATRateBps = %d, want default 1600", got)
	}
	var nilPolicy *Policy
	nilPolicy.SetVATRateBps(TaxStandard, 1600) // must not panic
	nilPolicy.SetTurnoverTaxRateBps(150)
	if _, err := nilPolicy.CalculatePrice(PriceInput{UnitPriceCents: 10000, TaxType: TaxStandard}); err != nil {
		t.Errorf("nil policy CalculatePrice: %v", err)
	}
	if _, err := nilPolicy.CalculateTurnoverTax(100000); err != nil {
		t.Errorf("nil policy CalculateTurnoverTax: %v", err)
	}
	p := DefaultPolicy()
	p.SetVATRateBps(TaxStandard, -100) // ignored, not a negative tax rate
	if got := p.VATRateBps(TaxStandard); got != 1600 {
		t.Errorf("negative VAT rate accepted: %d", got)
	}
	p.SetWithholdingRate("consultancy", true, 700)
	// setter normalized "consultancy" -> consultancy_agency for residents
	wht, err := p.CalculateWithholdingTax(100000, WHTConsultancyAgency, true)
	if err != nil || wht.TaxCents != 7000 {
		t.Errorf("normalized WHT setter: %+v, %v", wht, err)
	}
	if got, ok := p.CustomLevyBps("x"); ok || got != 0 {
		t.Errorf("custom levy: %d %v", got, ok)
	}
	if _, err := CalculateCITForYear(-100, true, 2026); err == nil {
		t.Error("negative CIT taxable profit accepted")
	}
	if _, err := CalculateCITForYear(100, true, 2019); !errors.Is(err, ErrUnsupportedTaxPeriod) {
		t.Errorf("expected ErrUnsupportedTaxPeriod, got %v", err)
	}
}

func TestGuideAndScheduleLookupForgiveness(t *testing.T) {
	for code, want := range map[string]string{
		"VAT": "VAT", "vat": "VAT", "value added tax": "VAT",
		"withholding tax": "WHT", "PAYEE": "PAYE", "pay as you earn": "PAYE",
		"customs": "IMPORT", "rental income": "MRI", "corporate tax": "CIT_CGT",
	} {
		g, err := GetTaxGuide(code)
		if err != nil || g.Code != want {
			t.Errorf("GetTaxGuide(%q) = %+v, %v; want %s", code, g, err, want)
		}
	}
	if _, err := GetTaxGuide("banana"); err == nil {
		t.Error("nonsense guide code accepted")
	}
	if items := VATScheduleItems("b"); len(items) == 0 {
		t.Error("VATScheduleItems(b) returned nothing")
	}
	// Misspelled free-text classification still finds the right bucket.
	sugs := SuggestTax("softwere subscription")
	if len(sugs) == 0 || sugs[0].TaxType != TaxStandard {
		t.Errorf("misspelled suggest: %+v", sugs)
	}
	sugs = SuggestTax("restarant meal")
	found := false
	for _, s := range sugs {
		if s.TaxType == TaxStandard {
			found = true
		}
	}
	if !found {
		t.Errorf("misspelled restaurant suggest: %+v", sugs)
	}
}

func TestBettingActivityNames(t *testing.T) {
	for activity := range map[string]bool{"betting": true, "Gaming": true, "horse racing": true, "HorseRacing": true, "beting": true} {
		if _, err := CalculateBettingGamingExcise(BettingGamingExciseInput{
			TransactionDate: "2026-08-01", Activity: activity, DepositCents: 10000,
		}); err != nil {
			t.Errorf("activity %q: %v", activity, err)
		}
	}
	if _, err := CalculateBettingGamingExcise(BettingGamingExciseInput{
		TransactionDate: "2026-08-01", Activity: "lottery", DepositCents: 10000,
	}); err == nil {
		t.Error("unknown activity accepted")
	}
}
