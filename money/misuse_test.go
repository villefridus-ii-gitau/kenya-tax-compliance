package money

import (
	"errors"
	"math"
	"testing"
)

func TestNormalizeKRAPINAcceptsCopyPasteSeparators(t *testing.T) {
	for _, pin := range []string{"P052296195S", "p052296195s", "P052 296 195 S", "p052-296-195-s", "  P052296195S\t"} {
		got, err := NormalizeKRAPIN(pin)
		if err != nil || got != "P052296195S" {
			t.Errorf("NormalizeKRAPIN(%q) = %q, %v", pin, got, err)
		}
	}
	for _, pin := range []string{"", "052296195S", "P05229619S", "X052296195S", "P0522961955"} {
		if _, err := NormalizeKRAPIN(pin); !errors.Is(err, ErrInvalidKRAPIN) {
			t.Errorf("NormalizeKRAPIN(%q): expected ErrInvalidKRAPIN, got %v", pin, err)
		}
	}
}

func TestNormalizeKenyanPhoneCommonFormats(t *testing.T) {
	for in, want := range map[string]string{
		"0712345678":        "254712345678",
		"+254 712 345 678":  "254712345678",
		"254-712-345-678":   "254712345678",
		"00254712345678":    "254712345678",
		"2540712345678":     "254712345678",
		"(254) 712.345.678": "254712345678",
		"0110123456":        "254110123456",
		"712345678":         "254712345678",
	} {
		got, err := NormalizeKenyanPhone(in)
		if err != nil || got != want {
			t.Errorf("NormalizeKenyanPhone(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := NormalizeKenyanPhone("+254212345678"); !errors.Is(err, ErrInvalidKenyanPhone) {
		t.Errorf("landline: expected ErrInvalidKenyanPhone, got %v", err)
	}
}

func TestFromMajorAndQtyFromFloatSaturate(t *testing.T) {
	if got := FromMajor(math.NaN()); got != 0 {
		t.Errorf("FromMajor(NaN) = %d, want 0", got)
	}
	if got := FromMajor(math.Inf(1)); got != math.MaxInt64 {
		t.Errorf("FromMajor(+Inf) = %d, want MaxInt64", got)
	}
	if got := FromMajor(math.Inf(-1)); got != math.MinInt64 {
		t.Errorf("FromMajor(-Inf) = %d, want MinInt64", got)
	}
	if got := QtyFromFloat(math.NaN()); got != 0 {
		t.Errorf("QtyFromFloat(NaN) = %d, want 0", got)
	}
	if got := QtyFromFloat(1e30); got != Qty(math.MaxInt64) {
		t.Errorf("QtyFromFloat(1e30) = %d, want MaxInt64", got)
	}
}

func TestNormalizeCurrencyCodeAliases(t *testing.T) {
	for in, want := range map[string]string{
		"": "KES", "kes": "KES", "KSh": "KES", "shillings": "KES", "usd": "USD", " EUR ": "EUR",
	} {
		got, err := NormalizeCurrencyCode(in)
		if err != nil || got != want {
			t.Errorf("NormalizeCurrencyCode(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"KES!!", "12", "toolongcurrency", "K3S"} {
		if _, err := NormalizeCurrencyCode(in); !errors.Is(err, ErrInvalidCurrency) {
			t.Errorf("NormalizeCurrencyCode(%q): expected ErrInvalidCurrency, got %v", in, err)
		}
	}
}
