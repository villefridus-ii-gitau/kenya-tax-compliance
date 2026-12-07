package tax

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/fuzzy"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/money"
)

// The package-level helpers only read this policy. DefaultPolicy continues to
// return an independent policy that callers can customize.
var defaultCalculatorPolicy = DefaultPolicy()

// PriceMode specifies whether an input price is tax-exclusive or tax-inclusive.
type PriceMode string

const (
	PriceExclusive PriceMode = "exclusive"
	PriceInclusive PriceMode = "inclusive"
)

// NormalizePriceMode normalizes "exclusive"/"excl"/"net" and
// "inclusive"/"incl"/"gross", case- and separator-insensitively, including
// phrases such as "VAT inclusive" and "tax-exclusive". Empty means exclusive.
func NormalizePriceMode(raw string) (PriceMode, error) {
	key := fuzzy.Key(raw)
	switch {
	case key == "":
		return PriceExclusive, nil
	case strings.Contains(key, "excl") || key == "ex" || key == "net" ||
		strings.Contains(key, "withouttax") || strings.Contains(key, "withoutvat") ||
		strings.HasPrefix(key, "before") || strings.HasSuffix(key, "exvat"):
		return PriceExclusive, nil
	case strings.Contains(key, "incl") || key == "inc" || key == "gross" ||
		strings.Contains(key, "withtax") || strings.HasSuffix(key, "incvat"):
		return PriceInclusive, nil
	}
	if best, _, ok := fuzzy.Closest(key, []string{"exclusive", "inclusive"}, 2); ok {
		return PriceMode(best), nil
	}
	return "", fmt.Errorf("unknown price mode %q (expected exclusive or inclusive)%s",
		raw, fuzzy.DidYouMean(raw, []string{"exclusive", "inclusive"}))
}

// PriceInput describes a single line item's pricing and applicable Kenyan taxes.
type PriceInput struct {
	ItemCode            string      `json:"item_code,omitempty"`
	ClassificationCode  string      `json:"classification_code,omitempty"`
	Description         string      `json:"description,omitempty"`
	PackageUnit         string      `json:"package_unit,omitempty"`
	QuantityUnit        string      `json:"quantity_unit,omitempty"`
	UnitPriceCents      int64       `json:"unit_price_cents,omitempty"`
	MajorPrice          float64     `json:"major_price,omitempty"`
	Quantity            int64       `json:"quantity,omitempty"`
	QuantityMilli       int64       `json:"quantity_milli,omitempty"`
	TaxType             TaxType     `json:"tax_type,omitempty"`
	TaxCategory         string      `json:"tax_category,omitempty"`
	PriceMode           PriceMode   `json:"price_mode,omitempty"`
	DiscountRateBps     int64       `json:"discount_rate_bps,omitempty"`
	DiscountCents       int64       `json:"discount_cents,omitempty"`
	TourismLevy         bool        `json:"tourism_levy,omitempty"`
	ExciseBps           int64       `json:"excise_bps,omitempty"`
	ExcisePerUnitCents  int64       `json:"excise_per_unit_cents,omitempty"`
	WithholdingVAT      bool        `json:"withholding_vat,omitempty"`
	WithholdingCategory WHTCategory `json:"withholding_category,omitempty"`
	Resident            bool        `json:"resident,omitempty"`
}

// LineCalculation holds exact ROUND_HALF_UP tax breakdown for one line.
type LineCalculation struct {
	ItemCode            string    `json:"item_code,omitempty"`
	ClassificationCode  string    `json:"classification_code,omitempty"`
	Description         string    `json:"description,omitempty"`
	PackageUnit         string    `json:"package_unit"`
	QuantityUnit        string    `json:"quantity_unit"`
	QuantityMilli       int64     `json:"quantity_milli"`
	UnitPriceCents      int64     `json:"unit_price_cents"`
	PriceMode           PriceMode `json:"price_mode"`
	TaxType             TaxType   `json:"tax_type"`
	TaxRateBps          int64     `json:"tax_rate_bps"`
	TaxRatePercent      string    `json:"tax_rate_percent"`
	SupplyCents         int64     `json:"supply_cents"`
	DiscountCents       int64     `json:"discount_cents"`
	NetSupplyCents      int64     `json:"net_supply_cents"`
	ExciseCents         int64     `json:"excise_cents"`
	TourismLevyCents    int64     `json:"tourism_levy_cents"`
	TaxableCents        int64     `json:"taxable_cents"`
	TaxCents            int64     `json:"tax_cents"`
	TotalCents          int64     `json:"total_cents"`
	WithholdingVATCents int64     `json:"withholding_vat_cents"`
	WithholdingTaxCents int64     `json:"withholding_tax_cents"`
	NetPayableCents     int64     `json:"net_payable_cents"`
}

// CalculatePrice computes exact Kenyan taxes for a single price/quantity using DefaultPolicy().
func CalculatePrice(input PriceInput) (*LineCalculation, error) {
	return defaultCalculatorPolicy.CalculatePrice(input)
}

// CalculatePrice computes exact Kenyan taxes for a single line using Policy rates.
func (p *Policy) CalculatePrice(input PriceInput) (*LineCalculation, error) {
	if p == nil {
		p = defaultCalculatorPolicy
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.calculatePrice(input)
}

// calculatePrice reads the policy with its read lock held by the caller.
func (p *Policy) calculatePrice(input PriceInput) (*LineCalculation, error) {
	unitPrice := input.UnitPriceCents
	if input.MajorPrice != 0 {
		if math.IsNaN(input.MajorPrice) || math.IsInf(input.MajorPrice, 0) || input.MajorPrice < 0 || input.MajorPrice >= float64(math.MaxInt64)/100 {
			return nil, errors.New("major price must be finite, non-negative, and representable in cents")
		}
		if unitPrice == 0 {
			unitPrice = money.FromMajor(input.MajorPrice)
		} else if converted := money.FromMajor(input.MajorPrice); converted != unitPrice {
			// Both spellings of the same price were supplied but disagree:
			// silently keeping one would misprice the line.
			return nil, fmt.Errorf("unit_price_cents (%d) and major_price (%v, %d cents) disagree", unitPrice, input.MajorPrice, converted)
		}
	}
	if unitPrice < 0 {
		return nil, errors.New("unit price cannot be negative")
	}

	qtyMilli := input.QuantityMilli
	if qtyMilli == 0 {
		if input.Quantity < 0 || input.Quantity > math.MaxInt64/1000 {
			return nil, errors.New("invalid whole-unit quantity")
		}
		if input.Quantity > 0 {
			qtyMilli = input.Quantity * 1000
		} else {
			qtyMilli = 1000
		}
	} else if input.Quantity != 0 {
		if input.Quantity < 0 || input.Quantity > math.MaxInt64/1000 || input.Quantity*1000 != qtyMilli {
			return nil, fmt.Errorf("quantity (%d) and quantity_milli (%d) disagree", input.Quantity, qtyMilli)
		}
	}
	if qtyMilli <= 0 {
		return nil, errors.New("quantity must be positive")
	}

	tt := input.TaxType
	if tt != "" {
		norm, err := NormalizeTaxType(string(tt))
		if err != nil {
			return nil, err
		}
		tt = norm
	}
	if input.TaxCategory != "" {
		norm, err := NormalizeTaxType(input.TaxCategory)
		if err != nil {
			return nil, err
		}
		if tt != "" && norm != tt {
			return nil, fmt.Errorf("tax_type (%q) and tax_category (%q) disagree", tt, norm)
		}
		tt = norm
	}
	if tt == "" {
		tt = TaxStandard
	}

	mode, err := NormalizePriceMode(string(input.PriceMode))
	if err != nil {
		return nil, err
	}

	vatBps := p.vatRatesBps[tt]
	if vatBps < 0 || input.ExciseBps < 0 || input.ExcisePerUnitCents < 0 {
		return nil, errors.New("tax rates and specific duty must be non-negative")
	}
	if input.ExciseBps > 0 && input.ExcisePerUnitCents > 0 {
		return nil, errors.New("excise_bps and excise_per_unit_cents cannot both be set; choose a rate or a specific duty")
	}
	pkgUnit := strings.TrimSpace(input.PackageUnit)
	if pkgUnit == "" {
		pkgUnit = "NT"
	}
	qtyUnit := strings.TrimSpace(input.QuantityUnit)
	if qtyUnit == "" {
		qtyUnit = "U"
	}

	grossLine, err := money.MulDivHalfUpChecked(unitPrice, qtyMilli, 1000)
	if err != nil {
		return nil, err
	}

	if input.DiscountRateBps < 0 {
		return nil, errors.New("discount rate cannot be negative")
	}
	if input.DiscountRateBps > 10000 {
		return nil, errors.New("discount rate cannot exceed 100% (10000 bps)")
	}
	discountCents := input.DiscountCents
	if input.DiscountRateBps > 0 {
		byRate := money.ApplyBpsHalfUp(grossLine, input.DiscountRateBps)
		if discountCents == 0 {
			discountCents = byRate
		} else if byRate != discountCents {
			return nil, fmt.Errorf("discount_cents (%d) and discount_rate_bps (%d, %d cents) disagree", discountCents, input.DiscountRateBps, byRate)
		}
	}
	if discountCents < 0 || discountCents > grossLine {
		return nil, errors.New("discount cannot be negative or exceed line supply")
	}
	netLine := grossLine - discountCents

	var (
		netSupplyCents   int64
		exciseCents      int64
		tourismLevyCents int64
		taxableCents     int64
		taxCents         int64
		totalCents       int64
	)

	tourismBps := int64(0)
	if input.TourismLevy {
		tourismBps = p.tourismLevyBps
	}

	if mode == PriceExclusive {
		netSupplyCents = netLine
		if input.ExcisePerUnitCents > 0 {
			exciseCents, err = money.MulDivHalfUpChecked(input.ExcisePerUnitCents, qtyMilli, 1000)
		} else if input.ExciseBps > 0 {
			exciseCents, err = money.MulDivHalfUpChecked(netSupplyCents, input.ExciseBps, 10000)
		}
		if err != nil || exciseCents > math.MaxInt64-netSupplyCents {
			return nil, money.ErrOverflow
		}
		taxableCents = netSupplyCents + exciseCents
		taxCents, err = money.MulDivHalfUpChecked(taxableCents, vatBps, 10000)
		if err != nil || taxCents > math.MaxInt64-taxableCents {
			return nil, money.ErrOverflow
		}
		if tourismBps > 0 {
			tourismLevyCents = money.ApplyBpsHalfUp(taxableCents, tourismBps)
		}
		if tourismLevyCents > math.MaxInt64-taxableCents-taxCents {
			return nil, money.ErrOverflow
		}
		totalCents = taxableCents + taxCents + tourismLevyCents
	} else {
		// PriceInclusive: extract levies and VAT accurately.
		totalCents = netLine
		if vatBps > math.MaxInt64-10000-tourismBps {
			return nil, money.ErrOverflow
		}
		if input.ExcisePerUnitCents > 0 {
			exciseCents, err = money.MulDivHalfUpChecked(input.ExcisePerUnitCents, qtyMilli, 1000)
			if err != nil {
				return nil, err
			}
			// Gross = (NetSupply + Excise)*(1 + vatBps/10000 + tourismBps/10000)
			combinedDenom := 10000 + vatBps + tourismBps
			taxableCents = money.MulDivHalfUp(totalCents, 10000, combinedDenom)
			if tourismBps > 0 {
				tourismLevyCents = money.ApplyBpsHalfUp(taxableCents, tourismBps)
			}
			taxCents = totalCents - taxableCents - tourismLevyCents
			netSupplyCents = taxableCents - exciseCents
		} else {
			// Combined factor: (1 + exciseBps/10000) * (1 + vatBps/10000 + tourismBps/10000)
			// Numerator scale: 100_000_000
			taxFactor := 10000 + vatBps + tourismBps
			if input.ExciseBps > math.MaxInt64/taxFactor-10000 {
				return nil, money.ErrOverflow
			}
			excFactor := 10000 + input.ExciseBps
			denom := excFactor * taxFactor
			netSupplyCents = money.MulDivHalfUp(totalCents, 100000000, denom)
			if input.ExciseBps > 0 {
				exciseCents, err = money.MulDivHalfUpChecked(netSupplyCents, input.ExciseBps, 10000)
				if err != nil || exciseCents > math.MaxInt64-netSupplyCents {
					return nil, money.ErrOverflow
				}
			}
			taxableCents = netSupplyCents + exciseCents
			if tourismBps > 0 {
				tourismLevyCents = money.ApplyBpsHalfUp(taxableCents, tourismBps)
			}
			taxCents = totalCents - taxableCents - tourismLevyCents
		}
		if netSupplyCents < 0 || taxCents < 0 {
			return nil, errors.New("inclusive price is too small for the calculated tax and levies")
		}
	}

	var whVATCents int64
	if input.WithholdingVAT && tt == TaxStandard {
		whVATCents = money.ApplyBpsHalfUp(taxableCents, p.withholdingVATBps)
	}

	var whTaxCents int64
	if input.WithholdingCategory != "" {
		whtRes, err := p.calculateWithholdingTax(taxableCents, input.WithholdingCategory, input.Resident)
		if err != nil {
			return nil, err
		}
		whTaxCents = whtRes.TaxCents
	}

	netPayable := totalCents - whVATCents - whTaxCents
	ratePct := fmt.Sprintf("%.2f%%", float64(vatBps)/100.0)

	return &LineCalculation{
		ItemCode:            input.ItemCode,
		ClassificationCode:  input.ClassificationCode,
		Description:         input.Description,
		PackageUnit:         pkgUnit,
		QuantityUnit:        qtyUnit,
		QuantityMilli:       qtyMilli,
		UnitPriceCents:      unitPrice,
		PriceMode:           mode,
		TaxType:             tt,
		TaxRateBps:          vatBps,
		TaxRatePercent:      ratePct,
		SupplyCents:         grossLine,
		DiscountCents:       discountCents,
		NetSupplyCents:      netSupplyCents,
		ExciseCents:         exciseCents,
		TourismLevyCents:    tourismLevyCents,
		TaxableCents:        taxableCents,
		TaxCents:            taxCents,
		TotalCents:          totalCents,
		WithholdingVATCents: whVATCents,
		WithholdingTaxCents: whTaxCents,
		NetPayableCents:     netPayable,
	}, nil
}

// TaxBucket holds aggregated totals for one KRA tax category (A..E).
type TaxBucket struct {
	TaxType      TaxType `json:"tax_type"`
	Label        string  `json:"label"`
	RateBps      int64   `json:"rate_bps"`
	RatePercent  int     `json:"rate_percent"`
	TaxableCents int64   `json:"taxable_cents"`
	TaxCents     int64   `json:"tax_cents"`
	TotalCents   int64   `json:"total_cents"`
}

// TaxSummaryRow represents one row in the printed Tax Summary table.
type TaxSummaryRow struct {
	TaxType      TaxType `json:"tax_type"`
	Details      string  `json:"details"`
	TaxableCents int64   `json:"taxable_cents"`
	TaxCents     int64   `json:"tax_cents"`
}

// InvoiceInput describes a multi-line invoice to calculate.
type InvoiceInput struct {
	Lines             []PriceInput `json:"lines"`
	PaymentMadeCents  int64        `json:"payment_made_cents,omitempty"`
	IncludeAllBuckets bool         `json:"include_all_buckets,omitempty"`
}

// InvoiceCalculation holds line-by-line and header-aggregated totals for OSCU & receipt rendering.
type InvoiceCalculation struct {
	Lines                 []LineCalculation `json:"lines"`
	BucketA               TaxBucket         `json:"bucket_a"`
	BucketB               TaxBucket         `json:"bucket_b"`
	BucketC               TaxBucket         `json:"bucket_c"`
	BucketD               TaxBucket         `json:"bucket_d"`
	BucketE               TaxBucket         `json:"bucket_e"`
	TotalSupplyCents      int64             `json:"total_supply_cents"`
	TotalDiscountCents    int64             `json:"total_discount_cents"`
	TotalExciseCents      int64             `json:"total_excise_cents"`
	TotalTourismLevyCents int64             `json:"total_tourism_levy_cents"`
	TotalTaxableCents     int64             `json:"total_taxable_cents"`
	TotalTaxCents         int64             `json:"total_tax_cents"`
	TotalAmountCents      int64             `json:"total_amount_cents"`
	TotalWHVATCents       int64             `json:"total_whvat_cents"`
	TotalWHTaxCents       int64             `json:"total_wht_cents"`
	NetPayableCents       int64             `json:"net_payable_cents"`
	PaymentMadeCents      int64             `json:"payment_made_cents"`
	BalanceDueCents       int64             `json:"balance_due_cents"`
	TaxSummary            []TaxSummaryRow   `json:"tax_summary"`
}

// CalculateInvoice computes exact line-level and header-level totals using DefaultPolicy().
func CalculateInvoice(input InvoiceInput) (*InvoiceCalculation, error) {
	return defaultCalculatorPolicy.CalculateInvoice(input)
}

// CalculateInvoice computes exact line-level and header-level totals using Policy rates.
func (p *Policy) CalculateInvoice(input InvoiceInput) (*InvoiceCalculation, error) {
	if p == nil {
		p = defaultCalculatorPolicy
	}
	if len(input.Lines) == 0 {
		return nil, errors.New("invoice must contain at least one line item")
	}
	if input.PaymentMadeCents < 0 {
		return nil, errors.New("payment cannot be negative")
	}

	// Use one policy revision for both the invoice header and every line.
	p.mu.RLock()
	defer p.mu.RUnlock()

	initBucket := func(tt TaxType) TaxBucket {
		info, _ := LookupTaxTypeInfo(tt)
		bps := p.vatRatesBps[tt]
		return TaxBucket{
			TaxType:     tt,
			Label:       info.SummaryLabel,
			RateBps:     bps,
			RatePercent: int(bps / 100),
		}
	}

	res := &InvoiceCalculation{
		Lines:            make([]LineCalculation, 0, len(input.Lines)),
		BucketA:          initBucket(TaxExempt),
		BucketB:          initBucket(TaxStandard),
		BucketC:          initBucket(TaxZeroRated),
		BucketD:          initBucket(TaxNonVAT),
		BucketE:          initBucket(TaxReduced),
		PaymentMadeCents: input.PaymentMadeCents,
	}

	for i, lineIn := range input.Lines {
		lc, err := p.calculatePrice(lineIn)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		if lc.SupplyCents > math.MaxInt64-res.TotalSupplyCents ||
			lc.TotalCents > math.MaxInt64-res.TotalAmountCents {
			return nil, fmt.Errorf("line %d: %w", i+1, money.ErrOverflow)
		}
		res.Lines = append(res.Lines, *lc)
		res.TotalSupplyCents += lc.SupplyCents
		res.TotalDiscountCents += lc.DiscountCents
		res.TotalExciseCents += lc.ExciseCents
		res.TotalTourismLevyCents += lc.TourismLevyCents
		res.TotalTaxableCents += lc.TaxableCents
		res.TotalTaxCents += lc.TaxCents
		res.TotalAmountCents += lc.TotalCents
		res.TotalWHVATCents += lc.WithholdingVATCents
		res.TotalWHTaxCents += lc.WithholdingTaxCents
		res.NetPayableCents += lc.NetPayableCents

		var b *TaxBucket
		switch lc.TaxType {
		case TaxExempt:
			b = &res.BucketA
		case TaxStandard:
			b = &res.BucketB
		case TaxZeroRated:
			b = &res.BucketC
		case TaxNonVAT:
			b = &res.BucketD
		case TaxReduced:
			b = &res.BucketE
		}
		b.TaxableCents += lc.TaxableCents
		b.TaxCents += lc.TaxCents
		b.TotalCents += lc.TotalCents
	}

	res.BalanceDueCents = res.TotalAmountCents - res.PaymentMadeCents

	// Match standard KRA Tax Invoice summary order: B (16%), C (0%), A (Exempt), plus D & E when used.
	res.TaxSummary = []TaxSummaryRow{
		{TaxType: TaxStandard, Details: res.BucketB.Label, TaxableCents: res.BucketB.TaxableCents, TaxCents: res.BucketB.TaxCents},
		{TaxType: TaxZeroRated, Details: res.BucketC.Label, TaxableCents: res.BucketC.TaxableCents, TaxCents: res.BucketC.TaxCents},
		{TaxType: TaxExempt, Details: res.BucketA.Label, TaxableCents: res.BucketA.TaxableCents, TaxCents: res.BucketA.TaxCents},
	}
	if input.IncludeAllBuckets || res.BucketD.TaxableCents > 0 || res.BucketD.TaxCents > 0 {
		res.TaxSummary = append(res.TaxSummary, TaxSummaryRow{
			TaxType: TaxNonVAT, Details: res.BucketD.Label, TaxableCents: res.BucketD.TaxableCents, TaxCents: res.BucketD.TaxCents,
		})
	}
	if input.IncludeAllBuckets || res.BucketE.TaxableCents > 0 || res.BucketE.TaxCents > 0 {
		res.TaxSummary = append(res.TaxSummary, TaxSummaryRow{
			TaxType: TaxReduced, Details: res.BucketE.Label, TaxableCents: res.BucketE.TaxableCents, TaxCents: res.BucketE.TaxCents,
		})
	}

	return res, nil
}

// CalculateVAT is a stateless helper for single-amount Kenyan VAT math.
func CalculateVAT(amountCents int64, taxType TaxType, mode PriceMode) (taxableCents, taxCents, totalCents int64, err error) {
	lc, err := CalculatePrice(PriceInput{
		UnitPriceCents: amountCents,
		Quantity:       1,
		TaxType:        taxType,
		PriceMode:      mode,
	})
	if err != nil {
		return 0, 0, 0, err
	}
	return lc.TaxableCents, lc.TaxCents, lc.TotalCents, nil
}

// WHTCategory enumerates Kenyan Withholding Tax categories under the Income Tax Act.
type WHTCategory string

const (
	WHTManagementProfessional WHTCategory = "management_professional"
	WHTConsultancyAgency      WHTCategory = "consultancy_agency"
	WHTContractual            WHTCategory = "contractual"
	WHTDividends              WHTCategory = "dividends"
	WHTInterest               WHTCategory = "interest"
	WHTRoyalties              WHTCategory = "royalties"
	WHTRentImmovable          WHTCategory = "rent_immovable"
	WHTWinnings               WHTCategory = "winnings"
	WHTDigitalContent         WHTCategory = "digital_content"
	WHTSalesPromotion         WHTCategory = "sales_promotion"
	WHTTelecom                WHTCategory = "telecom"
)

var whtCategoryAliases = map[string]WHTCategory{
	"managementprofessional": WHTManagementProfessional, "management": WHTManagementProfessional,
	"professional": WHTManagementProfessional, "professionalfees": WHTManagementProfessional,
	"managementfees": WHTManagementProfessional, "consultancy": WHTConsultancyAgency,
	"consultancyagency": WHTConsultancyAgency, "agency": WHTConsultancyAgency, "consulting": WHTConsultancyAgency,
	"contractual": WHTContractual, "contract": WHTContractual, "contractor": WHTContractual,
	"dividends": WHTDividends, "dividend": WHTDividends,
	"interest":  WHTInterest,
	"royalties": WHTRoyalties, "royalty": WHTRoyalties,
	"rentimmovable": WHTRentImmovable, "rent": WHTRentImmovable, "rental": WHTRentImmovable,
	"propertyrent": WHTRentImmovable, "immovablerent": WHTRentImmovable,
	"winnings": WHTWinnings, "winning": WHTWinnings, "prizes": WHTWinnings,
	"digitalcontent": WHTDigitalContent, "contentcreation": WHTDigitalContent,
	"salespromotion": WHTSalesPromotion, "promotion": WHTSalesPromotion, "promotional": WHTSalesPromotion,
	"telecom": WHTTelecom, "telecoms": WHTTelecom, "telecommunication": WHTTelecom,
	"telecommunications": WHTTelecom,
}

// NormalizeWHTCategory resolves WHT category names case- and
// separator-insensitively ("Consultancy Agency", "consultancy_agency"),
// including common abbreviations and unambiguous misspellings.
func NormalizeWHTCategory(raw string) (WHTCategory, error) {
	key := fuzzy.Key(raw)
	if cat, ok := whtCategoryAliases[key]; ok {
		return cat, nil
	}
	if len([]rune(key)) >= 5 {
		maxDist := 1
		if len([]rune(key)) >= 9 {
			maxDist = 2
		}
		bestDist := maxDist + 1
		var winners map[WHTCategory]bool
		for k, cat := range whtCategoryAliases {
			if len([]rune(k)) < 5 {
				continue
			}
			if d := fuzzy.Levenshtein(key, k); d < bestDist {
				bestDist, winners = d, map[WHTCategory]bool{cat: true}
			} else if d == bestDist && winners != nil {
				winners[cat] = true
			}
		}
		if len(winners) == 1 {
			for cat := range winners {
				return cat, nil
			}
		}
	}
	return "", fmt.Errorf("unknown Kenyan WHT category %q (expected management_professional, consultancy_agency, contractual, dividends, interest, royalties, rent_immovable, winnings, digital_content, sales_promotion, or telecom)%s",
		raw, fuzzy.DidYouMean(raw, []string{"management_professional", "consultancy_agency", "contractual", "dividends", "interest", "royalties", "rent_immovable", "winnings", "digital_content", "sales_promotion", "telecom"}))
}

// WHTCalculation holds Withholding Tax results.
type WHTCalculation struct {
	Category        WHTCategory `json:"category"`
	Resident        bool        `json:"resident"`
	GrossCents      int64       `json:"gross_cents"`
	RateBps         int64       `json:"rate_bps"`
	TaxCents        int64       `json:"tax_cents"`
	NetPayableCents int64       `json:"net_payable_cents"`
	RemittanceRule  string      `json:"remittance_rule"`
}

// CalculateWithholdingTax computes Kenyan WHT using DefaultPolicy().
func CalculateWithholdingTax(grossCents int64, category WHTCategory, resident bool) (*WHTCalculation, error) {
	return defaultCalculatorPolicy.CalculateWithholdingTax(grossCents, category, resident)
}

// CalculateWithholdingTax computes Kenyan WHT using Policy rates.
func (p *Policy) CalculateWithholdingTax(grossCents int64, category WHTCategory, resident bool) (*WHTCalculation, error) {
	if p == nil {
		p = defaultCalculatorPolicy
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.calculateWithholdingTax(grossCents, category, resident)
}

func (p *Policy) calculateWithholdingTax(grossCents int64, category WHTCategory, resident bool) (*WHTCalculation, error) {
	if grossCents < 0 {
		return nil, errors.New("gross amount cannot be negative")
	}
	canonical, err := NormalizeWHTCategory(string(category))
	if err != nil {
		// A policy may define custom categories beyond the statutory list.
		if _, known := p.whtResidentBps[category]; !known {
			if _, known = p.whtNonResidentBps[category]; !known {
				return nil, err
			}
		}
		canonical = category
	}
	category = canonical
	var bps int64
	var ok bool
	if resident {
		bps, ok = p.whtResidentBps[category]
	} else {
		bps, ok = p.whtNonResidentBps[category]
	}
	if !ok {
		return nil, fmt.Errorf("unknown Kenyan WHT category %q", category)
	}
	taxCents := money.ApplyBpsHalfUp(grossCents, bps)
	return &WHTCalculation{
		Category:        category,
		Resident:        resident,
		GrossCents:      grossCents,
		RateBps:         bps,
		TaxCents:        taxCents,
		NetPayableCents: grossCents - taxCents,
		RemittanceRule:  "Remit to KRA iTax within 5 working days after deduction",
	}, nil
}

// WHVATCalculation holds Kenyan 2% Withholding VAT results.
type WHVATCalculation struct {
	TaxableCents         int64 `json:"taxable_cents"`
	TotalVATCents        int64 `json:"total_vat_cents"`
	WithheldVATCents     int64 `json:"withheld_vat_cents"`
	PayableToSupplierVAT int64 `json:"payable_to_supplier_vat_cents"`
	GrossPayableCents    int64 `json:"gross_payable_cents"`
	NetToSupplierCents   int64 `json:"net_to_supplier_cents"`
}

// CalculateWithholdingVAT computes 2% Withholding VAT (leaving 14% VAT payable to supplier).
func CalculateWithholdingVAT(taxableCents int64) (*WHVATCalculation, error) {
	if taxableCents < 0 {
		return nil, errors.New("taxable amount cannot be negative")
	}
	totalVAT := money.ApplyBpsHalfUp(taxableCents, 1600)
	if totalVAT > math.MaxInt64-taxableCents {
		return nil, money.ErrOverflow
	}
	whVAT := money.ApplyBpsHalfUp(taxableCents, 200)
	supVAT := totalVAT - whVAT
	return &WHVATCalculation{
		TaxableCents:         taxableCents,
		TotalVATCents:        totalVAT,
		WithheldVATCents:     whVAT,
		PayableToSupplierVAT: supVAT,
		GrossPayableCents:    taxableCents + totalVAT,
		NetToSupplierCents:   taxableCents + supVAT,
	}, nil
}

// TOTCalculation holds Kenya Turnover Tax (1.5% final tax) results.
type TOTCalculation struct {
	GrossSalesCents int64  `json:"gross_sales_cents"`
	RateBps         int64  `json:"rate_bps"`
	TaxCents        int64  `json:"tax_cents"`
	ThresholdNote   string `json:"threshold_note"`
	DueDateRule     string `json:"due_date_rule"`
}

// CalculateTurnoverTax computes Kenyan Turnover Tax (default 1.5% on gross sales).
func CalculateTurnoverTax(grossSalesCents int64) (*TOTCalculation, error) {
	return defaultCalculatorPolicy.CalculateTurnoverTax(grossSalesCents)
}

// CalculateTurnoverTax computes Kenyan Turnover Tax using Policy rate.
func (p *Policy) CalculateTurnoverTax(grossSalesCents int64) (*TOTCalculation, error) {
	if p == nil {
		p = defaultCalculatorPolicy
	}
	if grossSalesCents < 0 {
		return nil, errors.New("gross sales cannot be negative")
	}
	p.mu.RLock()
	bps := p.turnoverTaxBps
	p.mu.RUnlock()
	return &TOTCalculation{
		GrossSalesCents: grossSalesCents,
		RateBps:         bps,
		TaxCents:        money.ApplyBpsHalfUp(grossSalesCents, bps),
		ThresholdNote:   "Applies to resident businesses with annual turnover KES 1,000,000 to KES 25,000,000",
		DueDateRule:     "File and pay by the 20th day of the following month",
	}, nil
}

// MRICalculation holds Monthly Rental Income tax (7.5% final tax) results.
type MRICalculation struct {
	GrossRentCents int64  `json:"gross_rent_cents"`
	RateBps        int64  `json:"rate_bps"`
	TaxCents       int64  `json:"tax_cents"`
	ThresholdNote  string `json:"threshold_note"`
}

// CalculateMonthlyRentalIncome computes Kenyan 7.5% Monthly Rental Income tax.
func CalculateMonthlyRentalIncome(grossRentCents int64) (*MRICalculation, error) {
	if grossRentCents < 0 {
		return nil, errors.New("gross rent cannot be negative")
	}
	const bps = 750
	return &MRICalculation{
		GrossRentCents: grossRentCents,
		RateBps:        bps,
		TaxCents:       money.ApplyBpsHalfUp(grossRentCents, bps),
		ThresholdNote:  "Applies to resident landlords earning residential rent KES 288,000 to KES 15,000,000 per year",
	}, nil
}

// ExciseInput configures an Excise Duty calculation.
type ExciseInput struct {
	BaseCents       int64  `json:"base_cents"`
	Preset          string `json:"preset,omitempty"` // telecom, mobile_money, financial_services, betting
	RateBps         int64  `json:"rate_bps,omitempty"`
	SpecificPerUnit int64  `json:"specific_per_unit_cents,omitempty"`
	Units           int64  `json:"units,omitempty"`
	IncludeVAT      bool   `json:"include_vat,omitempty"`
}

// ExciseCalculation holds Excise Duty + optional VAT results.
type ExciseCalculation struct {
	Preset      string `json:"preset,omitempty"`
	BaseCents   int64  `json:"base_cents"`
	RateBps     int64  `json:"rate_bps"`
	ExciseCents int64  `json:"excise_cents"`
	VATCents    int64  `json:"vat_cents"`
	TotalCents  int64  `json:"total_cents"`
}

var excisePresetAliases = map[string]struct {
	name string
	bps  int64
}{
	"telecom": {"telecom", 1500}, "telecoms": {"telecom", 1500}, "airtime": {"telecom", 1500},
	"mobilemoney": {"telecom", 1500}, "mpesa": {"telecom", 1500}, "data": {"telecom", 1500},
	"financialservices": {"financial_services", 2000}, "financial": {"financial_services", 2000},
	"bankfees": {"financial_services", 2000}, "bankcharges": {"financial_services", 2000},
	"betting": {"financial_services", 2000}, "gaming": {"financial_services", 2000},
}

// normalizeExcisePreset resolves preset names case- and separator-insensitively
// ("Mobile Money", "mobile-money") plus unambiguous misspellings
// ("telecoms", "financail_services").
func normalizeExcisePreset(raw string) (name string, bps int64, err error) {
	key := fuzzy.Key(raw)
	if preset, ok := excisePresetAliases[key]; ok {
		return preset.name, preset.bps, nil
	}
	type presetKey struct {
		name string
		bps  int64
	}
	bestDist := 3
	var winners map[presetKey]bool
	for k, preset := range excisePresetAliases {
		if d := fuzzy.Levenshtein(key, k); d < bestDist {
			bestDist, winners = d, map[presetKey]bool{{preset.name, preset.bps}: true}
		} else if d == bestDist && winners != nil {
			winners[presetKey{preset.name, preset.bps}] = true
		}
	}
	if len(winners) == 1 {
		for preset := range winners {
			return preset.name, preset.bps, nil
		}
	}
	return "", 0, fmt.Errorf("unknown excise preset %q (expected telecom, mobile_money, financial_services, bank_fees, or betting)%s",
		raw, fuzzy.DidYouMean(raw, []string{"telecom", "mobile_money", "financial_services", "bank_fees", "betting"}))
}

// CalculateExciseDuty applies a supplied rate or a compatibility preset.
// Use CalculateBettingGamingExcise for date-specific duty on customer deposits.
func CalculateExciseDuty(in ExciseInput) (*ExciseCalculation, error) {
	if in.BaseCents < 0 {
		return nil, errors.New("base amount cannot be negative")
	}
	if in.RateBps < 0 || in.SpecificPerUnit < 0 || in.Units < 0 {
		return nil, errors.New("excise rate, specific duty, and units cannot be negative")
	}
	if in.SpecificPerUnit > 0 && (in.RateBps > 0 || strings.TrimSpace(in.Preset) != "") {
		return nil, errors.New("specific_per_unit_cents cannot be combined with rate_bps/preset; choose a specific duty or a rate")
	}
	bps := in.RateBps
	presetName := strings.TrimSpace(in.Preset)
	if presetName != "" {
		name, presetBps, err := normalizeExcisePreset(in.Preset)
		if err != nil {
			return nil, err
		}
		presetName = name
		if bps == 0 {
			bps = presetBps
		} else if bps != presetBps {
			return nil, fmt.Errorf("rate_bps (%d) and excise preset %q (%d bps) disagree", bps, name, presetBps)
		}
	}
	var (
		excise int64
		err    error
	)
	if in.SpecificPerUnit > 0 {
		excise, err = money.MulDivHalfUpChecked(in.SpecificPerUnit, max(in.Units, 1), 1)
	} else {
		excise, err = money.MulDivHalfUpChecked(in.BaseCents, bps, 10000)
	}
	if err != nil || excise > math.MaxInt64-in.BaseCents {
		return nil, money.ErrOverflow
	}
	baseWithExcise := in.BaseCents + excise
	var vat int64
	if in.IncludeVAT {
		vat = money.ApplyBpsHalfUp(baseWithExcise, 1600)
		if vat > math.MaxInt64-baseWithExcise {
			return nil, money.ErrOverflow
		}
	}
	return &ExciseCalculation{
		Preset:      presetName,
		BaseCents:   in.BaseCents,
		RateBps:     bps,
		ExciseCents: excise,
		VATCents:    vat,
		TotalCents:  baseWithExcise + vat,
	}, nil
}

// TourismLevyCalculation holds Catering & Tourism Development Levy (2%) + optional 16% VAT results.
type TourismLevyCalculation struct {
	BaseCents        int64 `json:"base_cents"`
	TourismLevyCents int64 `json:"tourism_levy_cents"`
	VATCents         int64 `json:"vat_cents"`
	TotalCents       int64 `json:"total_cents"`
}

// CalculateTourismLevy computes 2% CTDL and optional 16% VAT (non-compounding).
func CalculateTourismLevy(amountCents int64, includeVAT bool, mode PriceMode) (*TourismLevyCalculation, error) {
	tt := TaxNonVAT
	if includeVAT {
		tt = TaxStandard
	}
	lc, err := CalculatePrice(PriceInput{
		UnitPriceCents: amountCents,
		Quantity:       1,
		TaxType:        tt,
		PriceMode:      mode,
		TourismLevy:    true,
	})
	if err != nil {
		return nil, err
	}
	return &TourismLevyCalculation{
		BaseCents:        lc.TaxableCents,
		TourismLevyCents: lc.TourismLevyCents,
		VATCents:         lc.TaxCents,
		TotalCents:       lc.TotalCents,
	}, nil
}

// SEPTCalculation holds Significant Economic Presence Tax (3% effective on gross) results.
type SEPTCalculation struct {
	GrossTurnoverCents int64  `json:"gross_turnover_cents"`
	DeemedProfitCents  int64  `json:"deemed_profit_cents"`
	TaxCents           int64  `json:"tax_cents"`
	EffectiveRateBps   int64  `json:"effective_rate_bps"`
	Note               string `json:"note"`
}

// CalculateSEPT computes Kenyan Significant Economic Presence Tax (10% deemed profit * 30% = 3% effective).
func CalculateSEPT(grossTurnoverCents int64) (*SEPTCalculation, error) {
	if grossTurnoverCents < 0 {
		return nil, errors.New("gross turnover cannot be negative")
	}
	deemed := money.ApplyBpsHalfUp(grossTurnoverCents, 1000)
	taxCents := money.ApplyBpsHalfUp(deemed, 3000)
	return &SEPTCalculation{
		GrossTurnoverCents: grossTurnoverCents,
		DeemedProfitCents:  deemed,
		TaxCents:           taxCents,
		EffectiveRateBps:   300,
		Note:               "Replaced DST under Tax Laws (Amendment) Act 2024; due by 20th of following month",
	}, nil
}

// CalculateDST computes legacy 1.5% Digital Service Tax.
func CalculateDST(grossTurnoverCents int64) int64 {
	if grossTurnoverCents <= 0 {
		return 0
	}
	return money.ApplyBpsHalfUp(grossTurnoverCents, 150)
}

// PAYEInput describes monthly Kenyan employee payroll inputs.
type PAYEInput struct {
	GrossSalaryCents      int64 `json:"gross_salary_cents"`
	BenefitsCents         int64 `json:"benefits_cents,omitempty"`
	InsuranceReliefCents  int64 `json:"insurance_relief_cents,omitempty"`
	MortgageInterestCents int64 `json:"mortgage_interest_cents,omitempty"`
	ExemptNSSF            bool  `json:"exempt_nssf,omitempty"`
}

// PAYECalculation holds full Kenyan monthly payroll deductions (NSSF, SHIF, Housing Levy, PAYE).
type PAYECalculation struct {
	GrossPayCents          int64 `json:"gross_pay_cents"`
	NSSFEmployeeCents      int64 `json:"nssf_employee_cents"`
	NSSFEmployerCents      int64 `json:"nssf_employer_cents"`
	SHIFCents              int64 `json:"shif_cents"`
	HousingEmployeeCents   int64 `json:"housing_employee_cents"`
	HousingEmployerCents   int64 `json:"housing_employer_cents"`
	AllowableDeductions    int64 `json:"allowable_deductions_cents"`
	TaxableIncomeCents     int64 `json:"taxable_income_cents"`
	GrossPAYECents         int64 `json:"gross_paye_cents"`
	PersonalReliefCents    int64 `json:"personal_relief_cents"`
	InsuranceReliefCents   int64 `json:"insurance_relief_cents"`
	NetPAYECents           int64 `json:"net_paye_cents"`
	TotalDeductionsCents   int64 `json:"total_deductions_cents"`
	NetPayCents            int64 `json:"net_pay_cents"`
	TotalEmployerCostCents int64 `json:"total_employer_cost_cents"`
}

// CalculatePAYE estimates monthly payroll using the NSSF Year 3 earnings cap.
// Use CalculatePAYEForMonth to select the cap by payroll month.
func CalculatePAYE(in PAYEInput) (*PAYECalculation, error) {
	return calculatePAYE(in, nssfYear3UpperLimitCents)
}

func calculatePAYE(in PAYEInput, nssfUpperLimit int64) (*PAYECalculation, error) {
	if in.GrossSalaryCents < 0 {
		return nil, errors.New("gross salary cannot be negative")
	}
	if in.BenefitsCents < 0 || in.MortgageInterestCents < 0 || in.InsuranceReliefCents < 0 {
		return nil, errors.New("benefits, mortgage interest, and relief cannot be negative")
	}
	if in.BenefitsCents > math.MaxInt64-in.GrossSalaryCents {
		return nil, money.ErrOverflow
	}
	gross := in.GrossSalaryCents + in.BenefitsCents

	var nssf int64
	if !in.ExemptNSSF {
		nssf = money.ApplyBpsHalfUp(min(gross, nssfUpperLimit), 600)
	}

	// SHIF: 2.75% of gross (minimum KES 300), allowable deduction per Tax Laws Amendment Act 2024.
	shif := money.ApplyBpsHalfUp(gross, 275)
	if gross > 0 && shif < 30000 {
		shif = 30000
	}

	// Affordable Housing Levy: 1.5% employee (allowable deduction) + 1.5% employer.
	housing := money.ApplyBpsHalfUp(gross, 150)

	statutoryDeductions := nssf + shif + housing
	if in.MortgageInterestCents > math.MaxInt64-statutoryDeductions || gross > math.MaxInt64-nssf-housing {
		return nil, money.ErrOverflow
	}
	allowable := statutoryDeductions + in.MortgageInterestCents
	taxable := gross - allowable
	if taxable < 0 {
		taxable = 0
	}

	// Graduated monthly PAYE bands (in cents):
	// 0 - 24,000 @ 10%
	// 24,000 - 32,333 @ 25%
	// 32,333 - 500,000 @ 30%
	// 500,000 - 800,000 @ 32.5%
	// > 800,000 @ 35%
	type band struct {
		width int64
		bps   int64
	}
	bands := []band{
		{2400000, 1000},
		{833300, 2500},
		{46766700, 3000},
		{30000000, 3250},
		{math.MaxInt64, 3500},
	}
	rem := taxable
	var grossPAYE int64
	for _, b := range bands {
		if rem <= 0 {
			break
		}
		slice := rem
		if slice > b.width {
			slice = b.width
		}
		grossPAYE += money.ApplyBpsHalfUp(slice, b.bps)
		rem -= slice
	}

	personalRelief := int64(240000) // KES 2,400/mo
	netPAYE := max(0, grossPAYE-personalRelief) - in.InsuranceReliefCents
	netPAYE = max(0, netPAYE)
	totalDed := statutoryDeductions + netPAYE
	netPay := gross - totalDed
	if netPay < 0 {
		netPay = 0
	}

	return &PAYECalculation{
		GrossPayCents:          gross,
		NSSFEmployeeCents:      nssf,
		NSSFEmployerCents:      nssf,
		SHIFCents:              shif,
		HousingEmployeeCents:   housing,
		HousingEmployerCents:   housing,
		AllowableDeductions:    allowable,
		TaxableIncomeCents:     taxable,
		GrossPAYECents:         grossPAYE,
		PersonalReliefCents:    personalRelief,
		InsuranceReliefCents:   in.InsuranceReliefCents,
		NetPAYECents:           netPAYE,
		TotalDeductionsCents:   totalDed,
		NetPayCents:            netPay,
		TotalEmployerCostCents: gross + nssf + housing,
	}, nil
}

// ImportDutyInput configures Kenyan customs import tax calculations.
type ImportDutyInput struct {
	CIFCents      int64 `json:"cif_cents"`
	DutyRateBps   int64 `json:"duty_rate_bps"`
	ExciseRateBps int64 `json:"excise_rate_bps,omitempty"`
	VATRateBps    int64 `json:"vat_rate_bps,omitempty"` // defaults to 1600 (16%)
	IDFRateBps    int64 `json:"idf_rate_bps,omitempty"` // defaults to 250 (2.5%)
	RDLRateBps    int64 `json:"rdl_rate_bps,omitempty"` // defaults to 200 (2.0%)
}

// ImportDutyCalculation holds Kenyan customs import taxes (Duty, Excise, VAT, IDF, RDL).
type ImportDutyCalculation struct {
	CIFCents        int64 `json:"cif_cents"`
	ImportDutyCents int64 `json:"import_duty_cents"`
	ExciseDutyCents int64 `json:"excise_duty_cents"`
	ImportVATCents  int64 `json:"import_vat_cents"`
	IDFCents        int64 `json:"idf_cents"`
	RDLCents        int64 `json:"rdl_cents"`
	TotalTaxesCents int64 `json:"total_taxes_cents"`
	LandedCostCents int64 `json:"landed_cost_cents"`
}

// CalculateImportDuties computes Kenyan customs duties, IDF (2.5%), RDL (2%), Excise, and 16% Import VAT.
func CalculateImportDuties(in ImportDutyInput) (*ImportDutyCalculation, error) {
	if in.CIFCents < 0 {
		return nil, errors.New("CIF value cannot be negative")
	}
	if in.DutyRateBps < 0 || in.ExciseRateBps < 0 || in.VATRateBps < 0 || in.IDFRateBps < 0 || in.RDLRateBps < 0 {
		return nil, errors.New("import rates cannot be negative")
	}
	vatBps := in.VATRateBps
	if vatBps == 0 {
		vatBps = 1600
	}
	idfBps := in.IDFRateBps
	if idfBps == 0 {
		idfBps = 250
	}
	rdlBps := in.RDLRateBps
	if rdlBps == 0 {
		rdlBps = 200
	}
	landedCost := in.CIFCents
	duty, err := addImportCharge(&landedCost, in.CIFCents, in.DutyRateBps)
	if err != nil {
		return nil, err
	}
	excise, err := addImportCharge(&landedCost, landedCost, in.ExciseRateBps)
	if err != nil {
		return nil, err
	}
	importVAT, err := addImportCharge(&landedCost, landedCost, vatBps)
	if err != nil {
		return nil, err
	}
	idf, err := addImportCharge(&landedCost, in.CIFCents, idfBps)
	if err != nil {
		return nil, err
	}
	rdl, err := addImportCharge(&landedCost, in.CIFCents, rdlBps)
	if err != nil {
		return nil, err
	}
	return &ImportDutyCalculation{
		CIFCents:        in.CIFCents,
		ImportDutyCents: duty,
		ExciseDutyCents: excise,
		ImportVATCents:  importVAT,
		IDFCents:        idf,
		RDLCents:        rdl,
		TotalTaxesCents: landedCost - in.CIFCents,
		LandedCostCents: landedCost,
	}, nil
}

func addImportCharge(total *int64, base, bps int64) (int64, error) {
	charge, err := money.MulDivHalfUpChecked(base, bps, 10000)
	if err != nil || charge > math.MaxInt64-*total {
		return 0, money.ErrOverflow
	}
	*total += charge
	return charge, nil
}

// CalculateCIT applies the compatibility rates of 30% for resident companies and
// 37.5% for non-resident branches. Use CalculateCITForYear for a dated estimate.
func CalculateCIT(taxableProfitCents int64, resident bool) int64 {
	if taxableProfitCents <= 0 {
		return 0
	}
	bps := int64(3750)
	if resident {
		bps = 3000
	}
	return money.ApplyBpsHalfUp(taxableProfitCents, bps)
}

// CalculateCGT computes Kenyan Capital Gains Tax (15% of net gain).
func CalculateCGT(netGainCents int64) int64 {
	if netGainCents <= 0 {
		return 0
	}
	return money.ApplyBpsHalfUp(netGainCents, 1500)
}
