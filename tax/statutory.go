package tax

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/fuzzy"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/money"
)

// ErrUnsupportedTaxPeriod indicates that the requested period is outside a
// calculator's rate schedule.
var ErrUnsupportedTaxPeriod = errors.New("unsupported tax period")

const (
	nssfYear3UpperLimitCents = 7_200_000
	nssfYear4UpperLimitCents = 10_800_000
)

// CalculatePAYEForMonth estimates monthly payroll for a resident employee
// with cash salary. Use YYYY-MM from February 2025 through January 2027 and
// pass eligible mortgage interest and insurance relief for that month.
func CalculatePAYEForMonth(in PAYEInput, payrollMonth string) (*PAYECalculation, error) {
	const layout = "2006-01"
	payrollMonth = strings.TrimSpace(payrollMonth)
	month, err := time.Parse(layout, payrollMonth)
	if err != nil {
		// Accept a single-digit month ("2026-2") from form/sheet inputs.
		if alt, altErr := time.Parse("2006-1", payrollMonth); altErr == nil {
			month, err = alt, nil
			payrollMonth = alt.Format(layout)
		}
	}
	if err != nil || month.Format(layout) != payrollMonth {
		return nil, errors.New("payroll month must use YYYY-MM (e.g. 2026-02)")
	}
	if payrollMonth < "2025-02" || payrollMonth >= "2027-02" {
		return nil, fmt.Errorf("%w: payroll month must be between 2025-02 and 2027-01", ErrUnsupportedTaxPeriod)
	}
	if in.BenefitsCents != 0 {
		return nil, errors.New("dated PAYE requires cash salary only, including regular cash allowances in gross salary")
	}

	limit := int64(nssfYear3UpperLimitCents)
	if payrollMonth >= "2026-02" {
		limit = nssfYear4UpperLimitCents
	}
	return calculatePAYE(in, limit)
}

// CITCalculation reports general corporation tax for an income year.
type CITCalculation struct {
	IncomeYear         int   `json:"income_year"`
	Resident           bool  `json:"resident"`
	TaxableProfitCents int64 `json:"taxable_profit_cents"`
	RateBps            int64 `json:"rate_bps"`
	TaxCents           int64 `json:"tax_cents"`
}

// CalculateCITForYear applies the general corporation tax rate for income years
// from 2021. A non-resident company must have a Kenyan permanent establishment.
func CalculateCITForYear(taxableProfitCents int64, resident bool, incomeYear int) (*CITCalculation, error) {
	if taxableProfitCents < 0 {
		return nil, errors.New("taxable profit cannot be negative")
	}
	if incomeYear < 2021 || incomeYear > 9999 {
		return nil, fmt.Errorf("%w: corporation income year must be 2021 or later", ErrUnsupportedTaxPeriod)
	}
	rate := int64(3000)
	if !resident && incomeYear < 2024 {
		rate = 3750
	}
	return &CITCalculation{
		IncomeYear:         incomeYear,
		Resident:           resident,
		TaxableProfitCents: taxableProfitCents,
		RateBps:            rate,
		TaxCents:           money.ApplyBpsHalfUp(max(0, taxableProfitCents), rate),
	}, nil
}

// BettingGamingExciseInput describes a customer deposit under the deposit-based
// excise rules. Activity is betting, gaming, or horse_racing.
type BettingGamingExciseInput struct {
	TransactionDate string `json:"transaction_date"`
	Activity        string `json:"activity"`
	DepositCents    int64  `json:"deposit_cents"`
}

// BettingGamingExciseCalculation reports duty on the supplied deposit.
type BettingGamingExciseCalculation struct {
	BettingGamingExciseInput
	RateBps     int64 `json:"rate_bps"`
	ExciseCents int64 `json:"excise_cents"`
}

// CalculateBettingGamingExcise applies the deposit-based rates from July 2025.
// The transaction date is the Kenyan calendar date in YYYY-MM-DD format.
func CalculateBettingGamingExcise(in BettingGamingExciseInput) (*BettingGamingExciseCalculation, error) {
	in.TransactionDate = strings.TrimSpace(in.TransactionDate)
	date, err := time.Parse(time.DateOnly, in.TransactionDate)
	if err != nil || date.Format(time.DateOnly) != in.TransactionDate {
		return nil, errors.New("transaction date must use YYYY-MM-DD")
	}
	if in.TransactionDate < "2025-07-01" {
		return nil, fmt.Errorf("%w: deposit-based excise starts on 2025-07-01", ErrUnsupportedTaxPeriod)
	}
	if in.DepositCents < 0 {
		return nil, errors.New("deposit cannot be negative")
	}

	rate := int64(500)
	switch fuzzy.Key(in.Activity) {
	case "betting", "bettingactivity":
		in.Activity = "betting"
	case "gaming", "gamingactivity":
		in.Activity = "gaming"
	case "horseracing", "horserace", "horse_racing":
		in.Activity = "horse_racing"
		if in.TransactionDate < "2026-07-01" {
			rate = 0
		}
	default:
		if best, _, ok := fuzzy.Closest(in.Activity, []string{"betting", "gaming", "horse_racing"}, 1); ok {
			in.Activity = best
			if best == "horse_racing" && in.TransactionDate < "2026-07-01" {
				rate = 0
			}
			break
		}
		return nil, fmt.Errorf("activity must be betting, gaming, or horse_racing%s", fuzzy.DidYouMean(in.Activity, []string{"betting", "gaming", "horse_racing"}))
	}
	return &BettingGamingExciseCalculation{
		BettingGamingExciseInput: in,
		RateBps:                  rate,
		ExciseCents:              money.ApplyBpsHalfUp(in.DepositCents, rate),
	}, nil
}
