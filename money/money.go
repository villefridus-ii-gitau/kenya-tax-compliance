// Package money provides exact integer-cent arithmetic, ROUND_HALF_UP tax rounding,
// KRA PIN validation, Kenyan phone normalization, East Africa Time formatting,
// and KRA receipt block formatting.
package money

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strings"
	"time"
)

var (
	// ErrInvalidKRAPIN indicates a KRA PIN does not match ^[AP]\d{9}[A-Z]$.
	ErrInvalidKRAPIN = errors.New("invalid KRA PIN format (expected A/P followed by 9 digits and a letter, e.g. P052296195S)")
	// ErrInvalidKenyanPhone indicates a phone number cannot be normalized to 2547XXXXXXXX or 2541XXXXXXXX.
	ErrInvalidKenyanPhone = errors.New("invalid Kenyan phone number")
	// ErrInvalidDecimal indicates a malformed decimal string.
	ErrInvalidDecimal = errors.New("invalid decimal number")
)

var (
	reKRAPIN   = regexp.MustCompile(`^[AP]\d{9}[A-Z]$`)
	rePhone254 = regexp.MustCompile(`^254[71]\d{8}$`)
)

// Money is an exact decimal amount in minor units (cents: 100 == 1.00 KES).
// It marshals as an exact two-decimal JSON number and never uses binary float math.
type Money int64

// MarshalJSON formats Money as a two-decimal JSON number (e.g. 450.00).
func (m Money) MarshalJSON() ([]byte, error) {
	v := int64(m)
	sign := ""
	if v < 0 {
		sign = "-"
		v = -v
	}
	return []byte(fmt.Sprintf("%s%d.%02d", sign, v/100, v%100)), nil
}

// UnmarshalJSON parses a JSON number or quoted decimal string into Money.
func (m *Money) UnmarshalJSON(data []byte) error {
	text, err := extractJSONNumberText(data)
	if err != nil {
		return err
	}
	parsed, err := ParseDecimal(text, 2)
	if err != nil {
		return err
	}
	*m = Money(parsed)
	return nil
}

// String formats Money as "450.00".
func (m Money) String() string {
	v := int64(m)
	sign := ""
	if v < 0 {
		sign = "-"
		v = -v
	}
	return fmt.Sprintf("%s%d.%02d", sign, v/100, v%100)
}

// Qty is an exact three-decimal quantity in milli-units (1000 == 1.000 unit).
type Qty int64

// QtyFromInt converts a whole-unit integer quantity into Qty.
func QtyFromInt(n int64) Qty { return Qty(n * 1000) }

// QtyFromFloat converts a float quantity into Qty using ROUND_HALF_UP.
func QtyFromFloat(f float64) Qty { return Qty(math.Round(f * 1000)) }

// MarshalJSON formats Qty as a three-decimal JSON number (e.g. 1.000).
func (q Qty) MarshalJSON() ([]byte, error) {
	v := int64(q)
	sign := ""
	if v < 0 {
		sign = "-"
		v = -v
	}
	return []byte(fmt.Sprintf("%s%d.%03d", sign, v/1000, v%1000)), nil
}

// UnmarshalJSON parses a JSON number or quoted decimal string into Qty.
func (q *Qty) UnmarshalJSON(data []byte) error {
	text, err := extractJSONNumberText(data)
	if err != nil {
		return err
	}
	parsed, err := ParseDecimal(text, 3)
	if err != nil {
		return err
	}
	*q = Qty(parsed)
	return nil
}

// String formats Qty as "1.000".
func (q Qty) String() string {
	v := int64(q)
	sign := ""
	if v < 0 {
		sign = "-"
		v = -v
	}
	return fmt.Sprintf("%s%d.%03d", sign, v/1000, v%1000)
}

// DisplayCompact formats Qty cleanly for receipts (e.g. "1.00" or "2.500").
func (q Qty) DisplayCompact() string {
	v := int64(q)
	if v%10 == 0 {
		sign := ""
		if v < 0 {
			sign = "-"
			v = -v
		}
		return fmt.Sprintf("%s%d.%02d", sign, v/1000, (v%1000)/10)
	}
	return q.String()
}

func extractJSONNumberText(data []byte) (string, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return "0", nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err == nil {
		return strings.TrimSpace(text), nil
	}
	var num json.Number
	if err := json.Unmarshal(data, &num); err != nil {
		return "", fmt.Errorf("%w: %s", ErrInvalidDecimal, trimmed)
	}
	return num.String(), nil
}

// ParseDecimal parses a decimal string (with optional leading '-') into fixed-point
// integer units at the given number of decimal places using ROUND_HALF_UP.
func ParseDecimal(text string, places int) (int64, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, ",", ""))
	if text == "" {
		return 0, fmt.Errorf("%w: empty", ErrInvalidDecimal)
	}
	negative := false
	if text[0] == '-' {
		negative = true
		text = text[1:]
	} else if text[0] == '+' {
		text = text[1:]
	}
	if text == "" {
		return 0, fmt.Errorf("%w: sign only", ErrInvalidDecimal)
	}

	var whole int64
	var fraction int64
	digitsBefore := 0
	digitsAfter := 0
	seenDot := false
	roundUp := false

	for _, ch := range text {
		switch {
		case ch >= '0' && ch <= '9':
			d := int64(ch - '0')
			if seenDot {
				if digitsAfter < places {
					fraction = fraction*10 + d
					digitsAfter++
				} else if digitsAfter == places {
					if d >= 5 {
						roundUp = true
					}
					digitsAfter++
				}
			} else {
				if whole > (math.MaxInt64-d)/10 {
					return 0, fmt.Errorf("%w: overflow", ErrInvalidDecimal)
				}
				whole = whole*10 + d
				digitsBefore++
			}
		case ch == '.':
			if seenDot {
				return 0, fmt.Errorf("%w: multiple decimal points in %q", ErrInvalidDecimal, text)
			}
			seenDot = true
		default:
			return 0, fmt.Errorf("%w: unexpected character %q", ErrInvalidDecimal, ch)
		}
	}
	if digitsBefore == 0 && digitsAfter == 0 {
		return 0, fmt.Errorf("%w: %q", ErrInvalidDecimal, text)
	}
	for digitsAfter < places {
		fraction *= 10
		digitsAfter++
	}

	scale := int64(1)
	for i := 0; i < places; i++ {
		scale *= 10
	}
	if whole > (math.MaxInt64-fraction)/scale {
		return 0, fmt.Errorf("%w: overflow", ErrInvalidDecimal)
	}
	result := whole*scale + fraction
	if roundUp {
		result++
	}
	if negative {
		result = -result
	}
	return result, nil
}

// FromMajor converts major currency units (e.g. 522.00) to integer cents (52200).
func FromMajor(major float64) int64 {
	return int64(math.Round(major * 100))
}

// ToMajor converts integer cents (52200) to major currency units (522.00).
func ToMajor(cents int64) float64 {
	return float64(cents) / 100.0
}

// MulDivHalfUp computes round_half_up(a * b / denom) safely without int64 overflow.
func MulDivHalfUp(a, b, denom int64) int64 {
	if denom == 0 || a == 0 || b == 0 {
		return 0
	}
	neg := (a < 0) != (b < 0) != (denom < 0)
	ua := absBig(a)
	ub := absBig(b)
	ud := absBig(denom)

	prod := new(big.Int).Mul(ua, ub)
	quot, rem := new(big.Int).QuoRem(prod, ud, new(big.Int))
	twoRem := new(big.Int).Lsh(rem, 1)
	if twoRem.Cmp(ud) >= 0 {
		quot.Add(quot, big.NewInt(1))
	}
	res := quot.Int64()
	if neg {
		return -res
	}
	return res
}

func absBig(v int64) *big.Int {
	if v == math.MinInt64 {
		b := big.NewInt(math.MinInt64)
		return b.Abs(b)
	}
	if v < 0 {
		v = -v
	}
	return big.NewInt(v)
}

// ApplyBpsHalfUp computes round_half_up(amountCents * bps / 10000).
func ApplyBpsHalfUp(amountCents, bps int64) int64 {
	return MulDivHalfUp(amountCents, bps, 10000)
}

// ExtractInclusiveTaxHalfUp extracts the tax component from a tax-inclusive gross amount:
// tax = round_half_up(grossCents * rateBps / (10000 + rateBps)), taxable = grossCents - tax.
func ExtractInclusiveTaxHalfUp(grossCents, rateBps int64) (taxableCents, taxCents int64) {
	if rateBps <= 0 || grossCents == 0 {
		return grossCents, 0
	}
	taxCents = MulDivHalfUp(grossCents, rateBps, 10000+rateBps)
	taxableCents = grossCents - taxCents
	return taxableCents, taxCents
}

// Format renders cents with currency code, e.g. "KES 522.00".
func Format(cents int64, currency string) string {
	cur := strings.ToUpper(strings.TrimSpace(currency))
	if cur == "" {
		cur = "KES"
	}
	if cents < 0 {
		return fmt.Sprintf("-%s %s", cur, FormatAmount(-cents))
	}
	return fmt.Sprintf("%s %s", cur, FormatAmount(cents))
}

// FormatCompact renders cents without space after currency, e.g. "KES522.00".
func FormatCompact(cents int64, currency string) string {
	cur := strings.ToUpper(strings.TrimSpace(currency))
	if cur == "" {
		cur = "KES"
	}
	if cents < 0 {
		return fmt.Sprintf("-%s%s", cur, FormatAmount(-cents))
	}
	return fmt.Sprintf("%s%s", cur, FormatAmount(cents))
}

// FormatAmount formats integer cents with thousand separators, e.g. "1,522.00".
func FormatAmount(cents int64) string {
	sign := ""
	if cents < 0 {
		sign = "-"
		cents = -cents
	}
	whole := cents / 100
	frac := cents % 100
	s := fmt.Sprintf("%d", whole)
	if len(s) <= 3 {
		return fmt.Sprintf("%s%s.%02d", sign, s, frac)
	}
	var b strings.Builder
	b.WriteString(sign)
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
		b.WriteByte(',')
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	fmt.Fprintf(&b, ".%02d", frac)
	return b.String()
}

// NormalizeKRAPIN trims, uppercases, and validates a Kenyan KRA PIN.
func NormalizeKRAPIN(pin string) (string, error) {
	cleaned := strings.ToUpper(strings.TrimSpace(pin))
	if !reKRAPIN.MatchString(cleaned) {
		return "", fmt.Errorf("%w: %q", ErrInvalidKRAPIN, pin)
	}
	return cleaned, nil
}

// ValidateKRAPIN checks whether pin is a valid KRA PIN.
func ValidateKRAPIN(pin string) error {
	_, err := NormalizeKRAPIN(pin)
	return err
}

// KRAPINType returns "INDIVIDUAL" for A-prefixed PINs, "COMPANY" for P-prefixed PINs, or "".
func KRAPINType(pin string) string {
	cleaned, err := NormalizeKRAPIN(pin)
	if err != nil {
		return ""
	}
	if strings.HasPrefix(cleaned, "A") {
		return "INDIVIDUAL"
	}
	return "COMPANY"
}

// NormalizeKenyanPhone normalizes 07xx, 01xx, +254xx, or 254xx numbers to 254XXXXXXXXX.
func NormalizeKenyanPhone(raw string) (string, error) {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.NewReplacer(" ", "", "-", "", "(", "", ")", "").Replace(cleaned)
	cleaned = strings.TrimPrefix(cleaned, "+")
	if strings.HasPrefix(cleaned, "07") || strings.HasPrefix(cleaned, "01") {
		cleaned = "254" + cleaned[1:]
	} else if (strings.HasPrefix(cleaned, "7") || strings.HasPrefix(cleaned, "1")) && len(cleaned) == 9 {
		cleaned = "254" + cleaned
	}
	if !rePhone254.MatchString(cleaned) {
		return "", fmt.Errorf("%w: %q", ErrInvalidKenyanPhone, raw)
	}
	return cleaned, nil
}

// EATLocation returns the fixed UTC+3 East Africa Time zone.
func EATLocation() *time.Location {
	return time.FixedZone("EAT", 3*60*60)
}

// FormatKRADate formats t in EAT as YYYYMMDD.
func FormatKRADate(t time.Time) string {
	return t.In(EATLocation()).Format("20060102")
}

// FormatKRADateTime formats t in EAT as YYYYMMDDHHMMSS.
func FormatKRADateTime(t time.Time) string {
	return t.In(EATLocation()).Format("20060102150405")
}

// ParseKRADateTime parses a KRA YYYYMMDDHHMMSS or YYYYMMDD timestamp in EAT.
func ParseKRADateTime(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	switch len(s) {
	case 14:
		return time.ParseInLocation("20060102150405", s, EATLocation())
	case 8:
		return time.ParseInLocation("20060102", s, EATLocation())
	default:
		return time.Time{}, fmt.Errorf("invalid KRA timestamp %q (expected YYYYMMDDHHMMSS)", raw)
	}
}

// FormatSCUDisplay formats t in EAT as DD/MM/YYYY HH:MM:SS (matching KRA tax invoice PDFs).
func FormatSCUDisplay(t time.Time) string {
	return t.In(EATLocation()).Format("02/01/2006 15:04:05")
}

// FormatKRABlocks formats an alphanumeric KRA string into hyphenated 4-character blocks
// (e.g. "WQQCFVVPNZCOC63H" -> "WQQC-FVVP-NZCO-C63H").
func FormatKRABlocks(raw string) string {
	s := StripKRABlocks(raw)
	if s == "" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// StripKRABlocks removes hyphens and whitespace and uppercases a KRA signature/internal data string.
func StripKRABlocks(raw string) string {
	s := strings.ToUpper(strings.TrimSpace(raw))
	return strings.NewReplacer("-", "", " ", "").Replace(s)
}
