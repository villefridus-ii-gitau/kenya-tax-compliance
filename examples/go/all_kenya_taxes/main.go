package main

import (
	"fmt"
	"log"

	ktc "github.com/villefridus-ii-gitau/kenya-tax-compliance"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
)

func main() {
	for _, q := range []string{"Zoho CPaaS subscription", "unprocessed maize", "exported coffee", "hotel stay"} {
		s := ktc.SuggestTax(q)[0]
		fmt.Printf("Item %-26q -> Code %s (%s) | Input VAT Claimable: %v | %s\n",
			q, s.TaxType, s.RatePercent, s.InputVATRecoverable, s.LegalSchedule)
	}

	wht, _ := ktc.CalculateWithholdingTax(1000000, tax.WHTManagementProfessional, true)
	tot, _ := ktc.CalculateTurnoverTax(10000000)
	paye, err := ktc.CalculatePAYEForMonth(ktc.PAYEInput{GrossSalaryCents: 10000000}, "2026-11")
	if err != nil {
		log.Fatal(err)
	}
	sept, _ := ktc.CalculateSEPT(10000000)
	imp, _ := ktc.CalculateImportDuties(ktc.ImportDutyInput{CIFCents: 10000000, DutyRateBps: 2500})

	fmt.Printf("\nWHT (5%%): %s | TOT (1.5%%): %s | PAYE Net Pay: %s | SEPT (3%%): %s | Import Total Taxes: %s\n",
		ktc.Format(wht.TaxCents, "KES"),
		ktc.Format(tot.TaxCents, "KES"),
		ktc.Format(paye.NetPayCents, "KES"),
		ktc.Format(sept.TaxCents, "KES"),
		ktc.Format(imp.TotalTaxesCents, "KES"),
	)
}
