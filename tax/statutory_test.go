package tax

import (
	"errors"
	"math"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/money"
)

func TestStatutoryAmountsReportOverflow(t *testing.T) {
	if _, err := CalculateWithholdingVAT(math.MaxInt64); !errors.Is(err, money.ErrOverflow) {
		t.Errorf("withholding VAT overflow: %v", err)
	}
	if _, err := CalculateExciseDuty(ExciseInput{SpecificPerUnit: math.MaxInt64, Units: 2}); !errors.Is(err, money.ErrOverflow) {
		t.Errorf("specific excise overflow: %v", err)
	}
	if _, err := CalculateExciseDuty(ExciseInput{BaseCents: math.MaxInt64, IncludeVAT: true}); !errors.Is(err, money.ErrOverflow) {
		t.Errorf("VAT on excise overflow: %v", err)
	}
	if _, err := CalculateImportDuties(ImportDutyInput{CIFCents: math.MaxInt64, DutyRateBps: 2500}); !errors.Is(err, money.ErrOverflow) {
		t.Errorf("import duty overflow: %v", err)
	}
	if _, err := CalculatePAYEForMonth(PAYEInput{GrossSalaryCents: math.MaxInt64}, "2026-02"); !errors.Is(err, money.ErrOverflow) {
		t.Errorf("employer cost overflow: %v", err)
	}
}

func TestPAYEForMonthNSSFBoundary(t *testing.T) {
	input := PAYEInput{GrossSalaryCents: 15_000_000}
	for _, tt := range []struct {
		month string
		nssf  int64
		paye  int64
	}{
		{"2025-02", 432_000, 3_417_485},
		{"2026-01", 432_000, 3_417_485},
		{"2026-02", 648_000, 3_352_685},
		{"2027-01", 648_000, 3_352_685},
	} {
		t.Run(tt.month, func(t *testing.T) {
			got, err := CalculatePAYEForMonth(input, tt.month)
			if err != nil {
				t.Fatal(err)
			}
			if got.NSSFEmployeeCents != tt.nssf || got.NSSFEmployerCents != tt.nssf || got.NetPAYECents != tt.paye {
				t.Fatalf("unexpected payroll amounts: %+v", got)
			}
		})
	}
	legacy, err := CalculatePAYE(input)
	if err != nil || legacy.NSSFEmployeeCents != 432_000 {
		t.Fatalf("legacy estimate changed: %+v, %v", legacy, err)
	}
	for _, month := range []string{"", "2025-01", "2026-13", "2027-02"} {
		if _, err := CalculatePAYEForMonth(input, month); err == nil {
			t.Errorf("expected unsupported month %q to fail", month)
		}
	}
	// A single-digit month from a form/sheet input means the same month.
	if got, err := CalculatePAYEForMonth(input, "2026-2"); err != nil || got.NSSFEmployeeCents != 648_000 {
		t.Errorf("single-digit month 2026-2: got %+v, err=%v", got, err)
	}
}

func TestCITForYearPermanentEstablishmentBoundary(t *testing.T) {
	for _, tt := range []struct {
		year     int
		resident bool
		bps      int64
	}{
		{2023, false, 3750},
		{2024, false, 3000},
		{2026, false, 3000},
		{2023, true, 3000},
	} {
		got, err := CalculateCITForYear(1_000_000, tt.resident, tt.year)
		if err != nil || got.RateBps != tt.bps || got.TaxCents != tt.bps*100 {
			t.Fatalf("unexpected corporate tax for year %d and resident=%t: %+v, %v", tt.year, tt.resident, got, err)
		}
	}
	if _, err := CalculateCITForYear(1_000_000, true, 2020); err == nil {
		t.Fatal("expected unsupported income year to fail")
	}
	if got := CalculateCIT(1_000_000, false); got != 375_000 {
		t.Fatalf("legacy estimate changed: %d", got)
	}
}

func TestBettingGamingExciseEffectiveDates(t *testing.T) {
	for _, tt := range []struct {
		date     string
		activity string
		bps      int64
	}{
		{"2025-07-01", "betting", 500},
		{"2025-07-01", "gaming", 500},
		{"2026-06-30", "horse_racing", 0},
		{"2026-07-01", "horse_racing", 500},
	} {
		got, err := CalculateBettingGamingExcise(BettingGamingExciseInput{
			TransactionDate: tt.date, Activity: tt.activity, DepositCents: 10,
		})
		// Five percent of 10 cents is exactly a half cent.
		if err != nil || got.RateBps != tt.bps || got.ExciseCents != tt.bps/500 {
			t.Fatalf("unexpected excise for %s on %s: %+v, %v", tt.activity, tt.date, got, err)
		}
	}
	for _, input := range []BettingGamingExciseInput{
		{TransactionDate: "2025-06-30", Activity: "betting", DepositCents: 10},
		{TransactionDate: "2026-02-30", Activity: "gaming", DepositCents: 10},
		{TransactionDate: "2026-07-01", Activity: "lottery", DepositCents: 10},
		{TransactionDate: "2026-07-01", Activity: "betting", DepositCents: -1},
	} {
		if _, err := CalculateBettingGamingExcise(input); err == nil {
			t.Errorf("expected unsupported deposit input to fail: %+v", input)
		}
	}
	legacy, err := CalculateExciseDuty(ExciseInput{Preset: "betting", BaseCents: 10_000})
	if err != nil || legacy.ExciseCents != 2_000 {
		t.Fatalf("legacy estimate changed: %+v, %v", legacy, err)
	}
}
