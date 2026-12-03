package kenyatax_test

import (
	"context"
	"fmt"

	ktc "github.com/villefridus-ii-gitau/kenya-tax-compliance"
)

func ExampleCalculateVAT() {
	taxable, vat, total, _ := ktc.CalculateVAT(52200, ktc.TaxStandard, ktc.PriceInclusive)
	fmt.Printf("Taxable=%s VAT=%s Total=%s\n", ktc.Format(taxable, "KES"), ktc.Format(vat, "KES"), ktc.Format(total, "KES"))
	// Output:
	// Taxable=KES 450.00 VAT=KES 72.00 Total=KES 522.00
}

func ExampleSuggestTax() {
	sugs := ktc.SuggestTax("unprocessed maize")
	fmt.Printf("Code=%s Rate=%s Claimable=%v\n", sugs[0].TaxType, sugs[0].RatePercent, sugs[0].InputVATRecoverable)
	// Output:
	// Code=A Rate=0% Claimable=false
}

func ExampleClient_QuickInvoice() {
	client, _ := ktc.NewMemoryClient()
	defer client.Close()

	res, _ := client.QuickInvoice(context.Background(), ktc.QuickInvoiceRequest{
		ItemCode:    "3570100F",
		Description: "Service : Zoho CPaaS",
		PriceCents:  52200,
		TaxType:     ktc.TaxStandard,
		PriceMode:   ktc.PriceInclusive,
		Paid:        true,
		BuyerName:   "Test",
	})
	fmt.Printf("Status=%s Total=%s HasSCU=%v\n", res.Document.Status, ktc.FormatCompact(res.Document.TotalCents, "KES"), res.Receipt.SCU != nil)
	// Output:
	// Status=ACCEPTED Total=KES522.00 HasSCU=true
}
