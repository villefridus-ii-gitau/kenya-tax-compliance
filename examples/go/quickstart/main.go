package main

import (
	"context"
	"fmt"
	"log"

	ktc "github.com/villefridus-ii-gitau/kenya-tax-compliance"
)

func main() {
	client, err := ktc.NewMemoryClient()
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()

	res, err := client.QuickInvoice(context.Background(), ktc.QuickInvoiceRequest{
		ItemCode:      "3570100F",
		Description:   "Service : Zoho CPaaS",
		PriceCents:    52200, // KES 522.00 inclusive of 16% VAT
		TaxType:       ktc.TaxStandard,
		PriceMode:     ktc.PriceInclusive,
		PaymentMethod: "card",
		Paid:          true,
		BuyerName:     "Test",
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Invoice %s | Taxable=%s VAT=%s Total=%s | SCU Sign=%s\n",
		res.Document.TraderInvoiceNumber,
		ktc.Format(res.Document.TotalTaxableCents, "KES"),
		ktc.Format(res.Document.TotalTaxCents, "KES"),
		ktc.Format(res.Document.TotalCents, "KES"),
		res.Receipt.SCU.ReceiptSignature,
	)
}
