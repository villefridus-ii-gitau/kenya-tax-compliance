// Package money provides exact integer-cent arithmetic, ROUND_HALF_UP tax rounding,
// KRA PIN validation, Kenyan phone normalization, East Africa Time formatting,
// and KRA receipt block formatting.
package money

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"regexp"
	"strconv"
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
	// ErrOverflow indicates that an exact rounded result exceeds the int64 range.
	ErrOverflow = errors.New("integer monetary amount overflow")
)

var (
	reKRAPIN         = regexp.MustCompile(`^[AP]\d{9}[A-Z]$`)
	rePhone254       = regexp.MustCompile(`^254[71]\d{8}$`)
	kraBlockReplacer = strings.NewReplacer("-", "", " ", "")
)

// Money is an exact decimal amount in minor units (cents: 100 == 1.00 KES).
// It marshals as an exact two-decimal JSON number and never uses binary float math.
type Money int64

// MarshalJSON formats Money as a two-decimal JSON number (e.g. 450.00).
func (m Money) MarshalJSON() ([]byte, error) {
	return appendFixed(make([]byte, 0, 24), int64(m), 100), nil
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
	var buf [24]byte
	return string(appendFixed(buf[:0], int64(m), 100))
}

// Qty is an exact three-decimal quantity in milli-units (1000 == 1.000 unit).
type Qty int64

// QtyFromInt converts a whole-unit quantity to milli-units, saturating overflow.
func QtyFromInt(n int64) Qty { return Qty(MulDivHalfUp(n, 1000, 1)) }

// QtyFromFloat converts a float quantity into Qty using ROUND_HALF_UP.
func QtyFromFloat(f float64) Qty { return Qty(math.Round(f * 1000)) }

// MarshalJSON formats Qty as a three-decimal JSON number (e.g. 1.000).
func (q Qty) MarshalJSON() ([]byte, error) {
	return appendFixed(make([]byte, 0, 24), int64(q), 1000), nil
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
	var buf [24]byte
	return string(appendFixed(buf[:0], int64(q), 1000))
}

// DisplayCompact formats Qty cleanly for receipts (e.g. "1.00" or "2.500").
func (q Qty) DisplayCompact() string {
	v := int64(q)
	if v%10 == 0 {
		return Money(v / 10).String()
	}
	return q.String()
}

func appendFixed(dst []byte, amount int64, scale uint64) []byte {
	if amount < 0 {
		dst = append(dst, '-')
	}
	value := magnitude(amount)
	dst = strconv.AppendUint(dst, value/scale, 10)
	dst = append(dst, '.')
	remainder := value % scale
	for place := scale / 10; place > 0; place /= 10 {
		dst = append(dst, '0'+byte(remainder/place))
		remainder %= place
	}
	return dst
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
	if places < 0 || places > 18 {
		return 0, fmt.Errorf("%w: precision must be between 0 and 18", ErrInvalidDecimal)
	}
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

	var whole, fraction uint64
	limit := uint64(math.MaxInt64)
	if negative {
		limit++
	}
	digitsBefore := 0
	digitsAfter := 0
	seenDot := false
	roundUp := false

	for _, ch := range text {
		switch {
		case ch >= '0' && ch <= '9':
			d := uint64(ch - '0')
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
				if whole > (limit-d)/10 {
					return 0, fmt.Errorf("%w: %w", ErrInvalidDecimal, ErrOverflow)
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

	scale := uint64(1)
	for i := 0; i < places; i++ {
		scale *= 10
	}
	if whole > (limit-fraction)/scale {
		return 0, fmt.Errorf("%w: %w", ErrInvalidDecimal, ErrOverflow)
	}
	result := whole*scale + fraction
	if roundUp {
		if result == limit {
			return 0, fmt.Errorf("%w: %w", ErrInvalidDecimal, ErrOverflow)
		}
		result++
	}
	if negative {
		return -int64(result), nil
	}
	return int64(result), nil
}

// FromMajor converts major currency units (e.g. 522.00) to integer cents (52200).
func FromMajor(major float64) int64 {
	return int64(math.Round(major * 100))
}

// ToMajor converts integer cents (52200) to major currency units (522.00).
func ToMajor(cents int64) float64 {
	return float64(cents) / 100.0
}

// MulDivHalfUp computes round_half_up(a * b / denom), saturating out-of-range
// results. A zero denominator returns zero. Use MulDivHalfUpChecked to report errors.
func MulDivHalfUp(a, b, denom int64) int64 {
	n, _ := MulDivHalfUpChecked(a, b, denom)
	return n
}

// MulDivHalfUpChecked rounds a signed 128-bit intermediate to an int64.
func MulDivHalfUpChecked(a, b, denom int64) (int64, error) {
	if denom == 0 {
		return 0, errors.New("monetary divisor cannot be zero")
	}
	neg := (a < 0) != (b < 0) != (denom < 0)
	bound := int64(math.MaxInt64)
	if neg {
		bound = math.MinInt64
	}
	numeratorHigh, numeratorLow := bits.Mul64(magnitude(a), magnitude(b))
	divisor := magnitude(denom)
	if numeratorHigh >= divisor {
		return bound, ErrOverflow
	}
	quot, rem := bits.Div64(numeratorHigh, numeratorLow, divisor)
	if quot > magnitude(bound) {
		return bound, ErrOverflow
	}
	if rem >= (divisor+1)/2 {
		if quot == magnitude(bound) {
			return bound, ErrOverflow
		}
		quot++
	}
	if neg {
		return -int64(quot), nil
	}
	return int64(quot), nil
}

func magnitude(v int64) uint64 {
	if v < 0 {
		return uint64(-v)
	}
	return uint64(v)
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
	hi, lo := bits.Mul64(magnitude(grossCents), uint64(rateBps))
	divisor := uint64(rateBps) + 10000
	quot, rem := bits.Div64(hi, lo, divisor)
	if rem >= (divisor+1)/2 {
		quot++
	}
	taxCents = int64(quot)
	if grossCents < 0 {
		taxCents = -taxCents
	}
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
		return "-" + cur + " " + formatMagnitude(magnitude(cents))
	}
	return cur + " " + formatMagnitude(uint64(cents))
}

// FormatCompact renders cents without space after currency, e.g. "KES522.00".
func FormatCompact(cents int64, currency string) string {
	cur := strings.ToUpper(strings.TrimSpace(currency))
	if cur == "" {
		cur = "KES"
	}
	if cents < 0 {
		return "-" + cur + formatMagnitude(magnitude(cents))
	}
	return cur + formatMagnitude(uint64(cents))
}

// FormatAmount formats integer cents with thousand separators, e.g. "1,522.00".
func FormatAmount(cents int64) string {
	if cents < 0 {
		return "-" + formatMagnitude(magnitude(cents))
	}
	return formatMagnitude(uint64(cents))
}

func formatMagnitude(cents uint64) string {
	whole := cents / 100
	frac := cents % 100
	s := fmt.Sprintf("%d", whole)
	if len(s) <= 3 {
		return fmt.Sprintf("%s.%02d", s, frac)
	}
	var b strings.Builder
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
func EATLocation() *time.Location { return eastAfricaTime }

var eastAfricaTime = time.FixedZone("EAT", 3*60*60)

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
	return kraBlockReplacer.Replace(s)
}
