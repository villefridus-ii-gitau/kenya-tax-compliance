package main

import (
	"context"
	"fmt"
	"log"

	ktc "github.com/kenya-tax-compliance/kenya-tax-compliance"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/oscu"
)

func main() {
	ctx := context.Background()
	client, err := ktc.NewMemoryClient()
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close()

	_, _ = client.InitializeDevice(ctx, "")
	_, _ = client.RegisterItem(ctx, "", ktc.SaveItemRequest{
		ItemCode: "SKU-001", ItemClassCode: "43231500", ItemName: "Cloud Service", TaxType: "B", DefaultPrice: 100000,
	})
	sale, err := client.QuickInvoice(ctx, ktc.QuickInvoiceRequest{
		ItemCode: "SKU-001", Description: "Cloud Service", PriceCents: 100000, TaxType: ktc.TaxStandard, PriceMode: ktc.PriceExclusive, Paid: true,
	})
	if err != nil {
		log.Fatal(err)
	}
	_, _ = client.RecordPurchase(ctx, "", oscu.InsertPurchaseRequest{
		InvoiceNo: 1, SupplierInvcNo: 88, ReceiptType: "S", PaymentType: "01",
		PurchaseType: "N", PurchaseStatus: "02", ConfirmedAt: "20261101120000", PurchaseDate: "20261101",
		TotalItemCount: 1, TotalTaxable: 25000, TotalTax: 4000, TotalAmount: 29000,
	})
	vat3, err := client.VATReturnSummary(ctx, "", nil, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Sale=%s | Output VAT=%s | Input VAT=%s | Net VAT Payable=%s\n",
		sale.Document.TraderInvoiceNumber,
		ktc.Format(vat3.TotalOutputVAT, "KES"),
		ktc.Format(vat3.TotalInputVAT, "KES"),
		ktc.Format(vat3.NetVATPayable, "KES"),
	)
}
