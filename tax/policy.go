package tax

import "sync"

// Policy holds customizable Kenyan statutory tax rates in basis points (100 bps == 1%).
// Host applications can clone DefaultPolicy() and override any rate for future Finance Acts.
type Policy struct {
	mu                  sync.RWMutex
	vatRatesBps         map[TaxType]int64
	turnoverTaxBps      int64
	monthlyRentalBps    int64
	tourismLevyBps      int64
	withholdingVATBps   int64
	septEffectiveBps    int64
	dstBps              int64
	idfBps              int64
	rdlBps              int64
	shifBps             int64
	housingLevyBps      int64
	personalReliefCents int64
	whtResidentBps      map[WHTCategory]int64
	whtNonResidentBps   map[WHTCategory]int64
	customLeviesBps     map[string]int64
}

// DefaultPolicy returns the bundled tax rates, including historical presets.
func DefaultPolicy() *Policy {
	return &Policy{
		vatRatesBps: map[TaxType]int64{
			TaxExempt:    0,
			TaxStandard:  1600,
			TaxZeroRated: 0,
			TaxNonVAT:    0,
			TaxReduced:   800,
		},
		turnoverTaxBps:      150,    // 1.5%
		monthlyRentalBps:    750,    // 7.5%
		tourismLevyBps:      200,    // 2.0%
		withholdingVATBps:   200,    // 2.0%
		septEffectiveBps:    300,    // 3.0% (10% deemed profit * 30%)
		dstBps:              150,    // 1.5% (legacy DST)
		idfBps:              250,    // 2.5% Import Declaration Fee
		rdlBps:              200,    // 2.0% Railway Development Levy
		shifBps:             275,    // 2.75% SHIF
		housingLevyBps:      150,    // 1.5% Affordable Housing Levy
		personalReliefCents: 240000, // KES 2,400/month
		whtResidentBps: map[WHTCategory]int64{
			WHTManagementProfessional: 500,
			WHTConsultancyAgency:      500,
			WHTContractual:            300,
			WHTDividends:              500,
			WHTInterest:               1500,
			WHTRoyalties:              500,
			WHTRentImmovable:          1000,
			WHTWinnings:               2000,
			WHTDigitalContent:         500,
			WHTSalesPromotion:         500,
			WHTTelecom:                0,
		},
		whtNonResidentBps: map[WHTCategory]int64{
			WHTManagementProfessional: 2000,
			WHTConsultancyAgency:      2000,
			WHTContractual:            2000,
			WHTDividends:              1500,
			WHTInterest:               1500,
			WHTRoyalties:              2000,
			WHTRentImmovable:          3000,
			WHTWinnings:               2000,
			WHTDigitalContent:         2000,
			WHTSalesPromotion:         2000,
			WHTTelecom:                500,
		},
		customLeviesBps: map[string]int64{},
	}
}

// isZeroPolicy reports whether p is a zero Policy that was never populated
// (var p Policy / &Policy{}). A zero policy would otherwise charge 0% VAT
// on everything — never a sane filing intent — so calculations treat it
// as DefaultPolicy. A policy populated via setters is not zero.
func (p *Policy) isZeroPolicy() bool {
	if p == nil {
		return true
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.vatRatesBps) == 0 && len(p.whtResidentBps) == 0 &&
		len(p.whtNonResidentBps) == 0 && len(p.customLeviesBps) == 0 &&
		p.turnoverTaxBps == 0 && p.monthlyRentalBps == 0 && p.tourismLevyBps == 0 &&
		p.withholdingVATBps == 0 && p.septEffectiveBps == 0 && p.dstBps == 0 &&
		p.idfBps == 0 && p.rdlBps == 0 && p.shifBps == 0 && p.housingLevyBps == 0 &&
		p.personalReliefCents == 0
}

// orDefault returns p, or the defaults for a nil/zero Policy.
func (p *Policy) orDefault() *Policy {
	if p.isZeroPolicy() {
		return defaultCalculatorPolicy
	}
	return p
}

// Clone returns an independent deep copy of Policy.
func (p *Policy) Clone() *Policy {
	if p == nil {
		return DefaultPolicy()
	}
	p.mu.RLock()
	defer p.mu.RUnlock()

	cp := &Policy{
		vatRatesBps:         make(map[TaxType]int64, len(p.vatRatesBps)),
		turnoverTaxBps:      p.turnoverTaxBps,
		monthlyRentalBps:    p.monthlyRentalBps,
		tourismLevyBps:      p.tourismLevyBps,
		withholdingVATBps:   p.withholdingVATBps,
		septEffectiveBps:    p.septEffectiveBps,
		dstBps:              p.dstBps,
		idfBps:              p.idfBps,
		rdlBps:              p.rdlBps,
		shifBps:             p.shifBps,
		housingLevyBps:      p.housingLevyBps,
		personalReliefCents: p.personalReliefCents,
		whtResidentBps:      make(map[WHTCategory]int64, len(p.whtResidentBps)),
		whtNonResidentBps:   make(map[WHTCategory]int64, len(p.whtNonResidentBps)),
		customLeviesBps:     make(map[string]int64, len(p.customLeviesBps)),
	}
	for k, v := range p.vatRatesBps {
		cp.vatRatesBps[k] = v
	}
	for k, v := range p.whtResidentBps {
		cp.whtResidentBps[k] = v
	}
	for k, v := range p.whtNonResidentBps {
		cp.whtNonResidentBps[k] = v
	}
	for k, v := range p.customLeviesBps {
		cp.customLeviesBps[k] = v
	}
	return cp
}

// VATRateBps returns the configured rate in basis points for a TaxType.
// Aliases such as "standard" or "b" resolve to the canonical tax type.
func (p *Policy) VATRateBps(t TaxType) int64 {
	p = p.orDefault()
	if norm, err := NormalizeTaxType(string(t)); err == nil {
		t = norm
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.vatRatesBps[t]
}

// SetVATRateBps overrides the VAT rate in basis points for a TaxType.
// It is safe on a zero Policy (maps are initialized lazily); a nil Policy
// or a negative rate is ignored rather than corrupting later calculations.
func (p *Policy) SetVATRateBps(t TaxType, bps int64) {
	if p == nil || bps < 0 {
		return
	}
	if norm, err := NormalizeTaxType(string(t)); err == nil {
		t = norm
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.vatRatesBps == nil {
		p.vatRatesBps = map[TaxType]int64{}
	}
	p.vatRatesBps[t] = bps
}

// SetTurnoverTaxRateBps overrides the Turnover Tax rate in basis points.
// A nil Policy or a negative rate is ignored.
func (p *Policy) SetTurnoverTaxRateBps(bps int64) {
	if p == nil || bps < 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.turnoverTaxBps = bps
}

// SetWithholdingRate overrides a WHT rate in basis points for resident or non-resident payees.
// Category aliases and misspellings resolve to the canonical category.
// A nil Policy or a negative rate is ignored.
func (p *Policy) SetWithholdingRate(cat WHTCategory, resident bool, bps int64) {
	if p == nil || bps < 0 {
		return
	}
	if norm, err := NormalizeWHTCategory(string(cat)); err == nil {
		cat = norm
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if resident {
		if p.whtResidentBps == nil {
			p.whtResidentBps = map[WHTCategory]int64{}
		}
		p.whtResidentBps[cat] = bps
	} else {
		if p.whtNonResidentBps == nil {
			p.whtNonResidentBps = map[WHTCategory]int64{}
		}
		p.whtNonResidentBps[cat] = bps
	}
}

// SetCustomLevy registers or updates a named custom levy rate in basis points.
// A nil Policy, an empty name, or a negative rate is ignored.
func (p *Policy) SetCustomLevy(name string, bps int64) {
	if p == nil || bps < 0 || name == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.customLeviesBps == nil {
		p.customLeviesBps = map[string]int64{}
	}
	p.customLeviesBps[name] = bps
}

// CustomLevyBps returns the rate in basis points for a named custom levy.
func (p *Policy) CustomLevyBps(name string) (int64, bool) {
	if p == nil {
		return 0, false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	v, ok := p.customLeviesBps[name]
	return v, ok
}
