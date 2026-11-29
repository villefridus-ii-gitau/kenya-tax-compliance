package money

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"
)

func TestIntegerBoundaries(t *testing.T) {
	for _, value := range []Money{math.MinInt64, math.MaxInt64} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var decoded Money
		if err := json.Unmarshal(raw, &decoded); err != nil || decoded != value {
			t.Fatalf("money %d did not round-trip: %s, %v", value, raw, err)
		}
	}
	if _, err := ParseDecimal("92233720368547758.075", 2); !errors.Is(err, ErrOverflow) {
		t.Fatalf("rounding past MaxInt64: %v", err)
	}
	if got, err := MulDivHalfUpChecked(math.MinInt64, -2, 2); !errors.Is(err, ErrOverflow) || got != math.MaxInt64 {
		t.Fatalf("overflow returned %d, %v", got, err)
	}
	if got, err := MulDivHalfUpChecked(math.MaxInt64, math.MaxInt64, math.MaxInt64); err != nil || got != math.MaxInt64 {
		t.Fatalf("128-bit product returned %d, %v", got, err)
	}
}
func TestMoneyJSONAndArithmetic(t *testing.T) {
	// Zoho CPaaS sample: KES 522.00 inclusive at 16% -> 450.00 taxable + 72.00 VAT
	taxable, vat := ExtractInclusiveTaxHalfUp(52200, 1600)
	if taxable != 45000 || vat != 7200 {
		t.Fatalf("expected 45000/7200, got %d/%d", taxable, vat)
	}

	b, err := json.Marshal(Money(52200))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "522.00" {
		t.Fatalf("expected 522.00, got %s", string(b))
	}

	var m Money
	if err := json.Unmarshal([]byte(`"1522.50"`), &m); err != nil {
		t.Fatal(err)
	}
	if m != 152250 {
		t.Fatalf("expected 152250, got %d", m)
	}

	// Negative JSON roundtrip
	neg := Money(-7205)
	nb, _ := json.Marshal(neg)
	if string(nb) != "-72.05" {
		t.Fatalf("expected -72.05, got %s", string(nb))
	}
	var negOut Money
	if err := json.Unmarshal(nb, &negOut); err != nil || negOut != neg {
		t.Fatalf("negative roundtrip failed: %v, %d", err, negOut)
	}
}

func TestQtyJSON(t *testing.T) {
	q := QtyFromInt(2)
	b, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "2.000" {
		t.Fatalf("expected 2.000, got %s", string(b))
	}
	var out Qty
	if err := json.Unmarshal([]byte("1.250"), &out); err != nil {
		t.Fatal(err)
	}
	if out != 1250 {
		t.Fatalf("expected 1250, got %d", out)
	}
}

func TestMulDivHalfUpOverflowGuard(t *testing.T) {
	// Large values that would overflow int64 if multiplied directly.
	large := int64(math.MaxInt64 / 2)
	got := MulDivHalfUp(large, 1600, 10000)
	if got <= 0 {
		t.Fatalf("expected positive result, got %d", got)
	}
	// Exact half-up check: 5 * 1 / 2 = 3
	if v := MulDivHalfUp(5, 1, 2); v != 3 {
		t.Fatalf("expected 3, got %d", v)
	}
}

func TestKRAPINAndPhoneAndFormatting(t *testing.T) {
	pin, err := NormalizeKRAPIN(" p052296195s ")
	if err != nil || pin != "P052296195S" {
		t.Fatalf("unexpected pin result: %q, %v", pin, err)
	}
	if KRAPINType(pin) != "COMPANY" {
		t.Fatalf("expected COMPANY")
	}
	if KRAPINType("A012345678Z") != "INDIVIDUAL" {
		t.Fatalf("expected INDIVIDUAL")
	}
	if err := ValidateKRAPIN("INVALID"); err == nil {
		t.Fatal("expected error for invalid KRA PIN")
	}

	phone, err := NormalizeKenyanPhone("+254 712-345 678")
	if err != nil || phone != "254712345678" {
		t.Fatalf("unexpected phone: %q, %v", phone, err)
	}
	if _, err := NormalizeKenyanPhone("12345"); err == nil {
		t.Fatal("expected error for invalid phone")
	}

	if got := Format(152200, "kes"); got != "KES 1,522.00" {
		t.Fatalf("got %q", got)
	}
	if got := FormatCompact(52200, "KES"); got != "KES522.00" {
		t.Fatalf("got %q", got)
	}
	if got := FormatKRABlocks("xbibqi7wykxkgcyic72c3esv4a"); got != "XBIB-QI7W-YKXK-GCYI-C72C-3ESV-4A" {
		t.Fatalf("got %q", got)
	}

	ts := time.Date(2026, 11, 1, 8, 38, 9, 0, time.UTC) // 11:38:09 EAT
	if got := FormatSCUDisplay(ts); got != "01/11/2026 11:38:09" {
		t.Fatalf("expected 01/11/2026 11:38:09, got %q", got)
	}
	parsed, err := ParseKRADateTime("20261101113809")
	if err != nil || !parsed.Equal(ts) {
		t.Fatalf("ParseKRADateTime mismatch: %v, %v", parsed, err)
	}
}
