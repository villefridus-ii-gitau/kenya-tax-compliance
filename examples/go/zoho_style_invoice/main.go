package main

import (
	"context"
	"fmt"
	"log"

	ktc "github.com/villefridus-ii-gitau/kenya-tax-compliance"
)

func main() {
	ctx := context.Background()
	client, err := ktc.QuickStart(ctx, ktc.QuickConfig{
		Environment:  ktc.EnvLocal,
		TIN:          "P052296195S",
		BranchID:     "00",
		DeviceSerial: "KRASW0001",
		LegalName:    "ZOHO SOFTWARE SOLUTIONS PRIVATE LTD",
		Address:      "The Address, Muthangari Drive",
		City:         "Nairobi",
		PostalCode:   "00100",
	})
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()

	res, err := client.CreateInvoice(ctx, ktc.InvoiceRequest{
		TraderInvoiceNo:  "80210033566",
		PONumber:         "2007231847773",
		Terms:            "Due on Receipt",
		PaymentMethod:    "card",
		PaymentMadeCents: 52200,
		Buyer:            ktc.PartyInfo{LegalName: "Test", Address: "00100 Nairobi", Country: "Kenya"},
		Lines: []ktc.PriceInput{{
			ItemCode:       "3570100F",
			Description:    "Service : Zoho CPaaS (Pay As You Go, Credits: 2)",
			UnitPriceCents: 52200,
			Quantity:       1,
			TaxType:        ktc.TaxStandard,
			PriceMode:      ktc.PriceInclusive,
		}},
	})
	if err != nil {
		log.Fatal(err)
	}

	pdf, _, _ := client.RenderReceipt(ctx, "", res.Document.ID, "pdf")
	html, _, _ := client.RenderReceipt(ctx, "", res.Document.ID, "html")
	thermal, _, _ := client.RenderReceipt(ctx, "", res.Document.ID, "thermal80")
	escpos, _, _ := client.RenderReceipt(ctx, "", res.Document.ID, "escpos80")

	fmt.Printf("Rendered Zoho-style KRA Tax Invoice: PDF=%d bytes, HTML=%d bytes, ESC/POS=%d bytes\n\n%s",
		len(pdf), len(html), len(escpos), string(thermal))
}
