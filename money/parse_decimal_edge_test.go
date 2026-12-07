package money

import (
	"errors"
	"testing"
)

func TestParseDecimalHalfUpEdgeCases(t *testing.T) {
	cases := []struct {
		input  string
		places int
		want   int64
	}{
		{"1.005", 2, 101},
		{"1.0049", 2, 100},
		{"-1.005", 2, -101},
		{"-1.0049", 2, -100},
		{".5", 0, 1},
		{"1.", 2, 100},
		{"+1,234.56", 2, 123456},
		{"0.0001", 2, 0},
		{"-0.0001", 2, 0},
		{"92233720368547758.07", 2, 9223372036854775807},
		// Exponent notation from generic JSON encoders / spreadsheets.
		{"1e3", 2, 100000},
		{"5.22E2", 2, 52200},
		{"1.5e1", 2, 1500},
		{"15e-1", 2, 150},
		{"-2.5e-2", 2, -3},
	}
	for _, tc := range cases {
		got, err := ParseDecimal(tc.input, tc.places)
		if err != nil || got != tc.want {
			t.Fatalf("ParseDecimal(%q, %d) = %d, %v; want %d", tc.input, tc.places, got, err, tc.want)
		}
	}
}

func TestParseDecimalRejectsMalformedAndOverflow(t *testing.T) {
	for _, input := range []string{"", " ", "-", "+", "1.2.3", "1e", "1e10000", "0x10", "--1", "1 000"} {
		if _, err := ParseDecimal(input, 2); !errors.Is(err, ErrInvalidDecimal) {
			t.Fatalf("input %q: expected ErrInvalidDecimal, got %v", input, err)
		}
	}
	if _, err := ParseDecimal("92233720368547758.08", 2); !errors.Is(err, ErrOverflow) {
		t.Fatalf("positive overflow: expected ErrOverflow, got %v", err)
	}
	if _, err := ParseDecimal("1", 19); !errors.Is(err, ErrInvalidDecimal) {
		t.Fatalf("precision 19: expected ErrInvalidDecimal, got %v", err)
	}
}

func TestExtractInclusiveTaxHalfUpNeverExceedsGross(t *testing.T) {
	for _, gross := range []int64{0, 1, 99, 100, 101, 1000, 12345} {
		for _, rateBps := range []int64{0, 1, 1600, 8000, 10000, 20000} {
			taxable, tax := ExtractInclusiveTaxHalfUp(gross, rateBps)
			if taxable < 0 || tax < 0 || taxable > gross || taxable+tax != gross {
				t.Fatalf("gross=%d rate=%d: taxable=%d tax=%d", gross, rateBps, taxable, tax)
			}
		}
	}
}
