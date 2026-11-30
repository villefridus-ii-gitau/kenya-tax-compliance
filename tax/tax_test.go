package tax

import (
	"runtime"
	"testing"
)

func TestInvoiceUsesOnePolicyDuringUpdates(t *testing.T) {
	policy := DefaultPolicy()
	input := InvoiceInput{Lines: make([]PriceInput, 96)}
	for i := range input.Lines {
		input.Lines[i] = PriceInput{
			UnitPriceCents:      10_000,
			TaxType:             TaxStandard,
			WithholdingCategory: WHTManagementProfessional,
			Resident:            true,
		}
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				policy.SetVATRateBps(TaxStandard, 1600+int64(i%2)*200)
				runtime.Gosched()
			}
		}
	}()
	defer func() {
		close(stop)
		<-done
	}()

	for range 64 {
		invoice, err := policy.CalculateInvoice(input)
		if err != nil {
			t.Fatal(err)
		}
		headerRate := invoice.BucketB.RateBps
		for i, line := range invoice.Lines {
			if line.TaxRateBps != headerRate || line.TaxCents != headerRate {
				t.Fatalf("line %d uses a different VAT rate from the invoice header", i+1)
			}
		}
	}
}

func TestZohoCPaaSInvoiceMath(t *testing.T) {
	// Attached Zoho PDF: 1.00 unit @ Rate 522.00 inclusive -> Taxable 450.00, VAT 72.00 (16%), Total 522.00
	inv, err := CalculateInvoice(InvoiceInput{
		Lines: []PriceInput{
			{
				ItemCode:       "3570100F",
				Description:    "Service : Zoho CPaaS",
				UnitPriceCents: 52200,
				Quantity:       1,
				TaxType:        TaxStandard,
				PriceMode:      PriceInclusive,
			},
		},
		PaymentMadeCents: 52200,
	})
	if err != nil {
		t.Fatal(err)
	}
	if inv.TotalTaxableCents != 45000 || inv.TotalTaxCents != 7200 || inv.TotalAmountCents != 52200 {
		t.Fatalf("unexpected totals: taxable=%d tax=%d total=%d", inv.TotalTaxableCents, inv.TotalTaxCents, inv.TotalAmountCents)
	}
	if inv.BalanceDueCents != 0 {
		t.Fatalf("expected balance 0, got %d", inv.BalanceDueCents)
	}
	if len(inv.TaxSummary) != 3 {
		t.Fatalf("expected 3 summary rows (B, C, A), got %d", len(inv.TaxSummary))
	}
	if inv.TaxSummary[0].Details != "General Rate (B) - 16" || inv.TaxSummary[1].Details != "Zero Rate (C) - 0" || inv.TaxSummary[2].Details != "Exempt (A) - Ex" {
		t.Fatalf("unexpected tax summary labels: %+v", inv.TaxSummary)
	}
}

func TestMixedBucketsAndExclusiveInclusiveRoundtrip(t *testing.T) {
	inv, err := CalculateInvoice(InvoiceInput{
		Lines: []PriceInput{
			{Description: "Unprocessed Maize", UnitPriceCents: 10000, Quantity: 2, TaxType: TaxExempt, PriceMode: PriceExclusive},
			{Description: "SaaS License", UnitPriceCents: 100000, Quantity: 1, TaxType: TaxStandard, PriceMode: PriceExclusive},
			{Description: "Exported Coffee", UnitPriceCents: 50000, Quantity: 1, TaxType: TaxZeroRated, PriceMode: PriceExclusive},
			{Description: "Statutory Fee", UnitPriceCents: 2500, Quantity: 1, TaxType: TaxNonVAT, PriceMode: PriceExclusive},
			{Description: "Special 8% Item", UnitPriceCents: 10000, Quantity: 1, TaxType: TaxReduced, PriceMode: PriceExclusive},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if inv.BucketA.TaxableCents != 20000 || inv.BucketA.TaxCents != 0 {
		t.Fatalf("bucket A mismatch: %+v", inv.BucketA)
	}
	if inv.BucketB.TaxableCents != 100000 || inv.BucketB.TaxCents != 16000 {
		t.Fatalf("bucket B mismatch: %+v", inv.BucketB)
	}
	if inv.BucketC.TaxableCents != 50000 || inv.BucketC.TaxCents != 0 {
		t.Fatalf("bucket C mismatch: %+v", inv.BucketC)
	}
	if inv.BucketD.TaxableCents != 2500 || inv.BucketD.TaxCents != 0 {
		t.Fatalf("bucket D mismatch: %+v", inv.BucketD)
	}
	if inv.BucketE.TaxableCents != 10000 || inv.BucketE.TaxCents != 800 {
		t.Fatalf("bucket E mismatch: %+v", inv.BucketE)
	}
	if inv.TotalTaxCents != 16800 || inv.TotalTaxableCents != 182500 || inv.TotalAmountCents != 199300 {
		t.Fatalf("header totals mismatch: %+v", inv)
	}
}

func TestTourismLevyAndExciseAndCustomPolicy(t *testing.T) {
	// Hotel stay KES 11,800 inclusive of 16% VAT + 2% Tourism Levy => 10,000 base + 1,600 VAT + 200 CTDL
	tl, err := CalculateTourismLevy(1180000, true, PriceInclusive)
	if err != nil {
		t.Fatal(err)
	}
	if tl.BaseCents != 1000000 || tl.VATCents != 160000 || tl.TourismLevyCents != 20000 {
		t.Fatalf("tourism levy inclusive mismatch: %+v", tl)
	}

	ex, err := CalculateExciseDuty(ExciseInput{BaseCents: 10000, Preset: "mobile_money", IncludeVAT: true})
	if err != nil {
		t.Fatal(err)
	}
	if ex.ExciseCents != 1500 || ex.VATCents != 1840 || ex.TotalCents != 13340 {
		t.Fatalf("excise mismatch: %+v", ex)
	}

	// Custom policy override
	pol := DefaultPolicy().Clone()
	pol.SetVATRateBps(TaxStandard, 1800)
	lc, err := pol.CalculatePrice(PriceInput{UnitPriceCents: 10000, Quantity: 1, TaxType: TaxStandard, PriceMode: PriceExclusive})
	if err != nil || lc.TaxCents != 1800 || lc.TotalCents != 11800 {
		t.Fatalf("custom policy failed: %+v, err=%v", lc, err)
	}
}

func TestStatutoryCalculators(t *testing.T) {
	wht, err := CalculateWithholdingTax(100000, WHTManagementProfessional, true)
	if err != nil || wht.TaxCents != 5000 || wht.NetPayableCents != 95000 {
		t.Fatalf("WHT mismatch: %+v, %v", wht, err)
	}
	whv, err := CalculateWithholdingVAT(100000)
	if err != nil || whv.WithheldVATCents != 2000 || whv.PayableToSupplierVAT != 14000 {
		t.Fatalf("WHVAT mismatch: %+v, %v", whv, err)
	}
	tot, err := CalculateTurnoverTax(1000000)
	if err != nil || tot.TaxCents != 15000 {
		t.Fatalf("TOT mismatch: %+v, %v", tot, err)
	}
	mri, err := CalculateMonthlyRentalIncome(1000000)
	if err != nil || mri.TaxCents != 75000 {
		t.Fatalf("MRI mismatch: %+v, %v", mri, err)
	}
	sept, err := CalculateSEPT(1000000)
	if err != nil || sept.TaxCents != 30000 {
		t.Fatalf("SEPT mismatch: %+v, %v", sept, err)
	}
	paye, err := CalculatePAYE(PAYEInput{GrossSalaryCents: 10000000}) // KES 100,000
	if err != nil || paye.SHIFCents != 275000 || paye.HousingEmployeeCents != 150000 || paye.NetPAYECents <= 0 || paye.NetPayCents >= 10000000 {
		t.Fatalf("PAYE mismatch: %+v, %v", paye, err)
	}
	imp, err := CalculateImportDuties(ImportDutyInput{CIFCents: 10000000, DutyRateBps: 2500})
	if err != nil || imp.ImportDutyCents != 2500000 || imp.IDFCents != 250000 || imp.RDLCents != 200000 || imp.ImportVATCents != 2000000 {
		t.Fatalf("Import duties mismatch: %+v, %v", imp, err)
	}
	if CalculateCIT(1000000, true) != 300000 || CalculateCGT(1000000) != 150000 {
		t.Fatal("CIT/CGT mismatch")
	}
}

func TestNormalizersAndTaxGuide(t *testing.T) {
	if tt, err := NormalizeTaxType("zero-rated"); err != nil || tt != TaxZeroRated {
		t.Fatalf("unexpected tax type: %q, %v", tt, err)
	}
	if tt, err := NormalizeTaxType("16%"); err != nil || tt != TaxStandard {
		t.Fatalf("unexpected tax type: %q, %v", tt, err)
	}
	if pt, err := NormalizePaymentType("mpesa"); err != nil || pt != PaymentMobileMoney {
		t.Fatalf("unexpected payment type: %q, %v", pt, err)
	}

	sug1 := SuggestTax("Zoho CPaaS subscription")
	if len(sug1) == 0 || sug1[0].TaxType != TaxStandard {
		t.Fatalf("expected B for Zoho CPaaS, got %+v", sug1)
	}
	sug2 := SuggestTax("unprocessed maize")
	if len(sug2) == 0 || sug2[0].TaxType != TaxExempt {
		t.Fatalf("expected A for unprocessed maize, got %+v", sug2)
	}
	sug3 := SuggestTax("exported coffee")
	if len(sug3) == 0 || sug3[0].TaxType != TaxZeroRated || !sug3[0].InputVATRecoverable {
		t.Fatalf("expected C with input VAT claimable for exported coffee, got %+v", sug3)
	}
	if info := LookupResultCode("910"); info.Category != "ARITHMETIC" {
		t.Fatalf("unexpected result code info: %+v", info)
	}
}
