package kenyatax_test

import (
	"context"
	"strings"
	"testing"

	ktc "github.com/kenya-tax-compliance/kenya-tax-compliance"
)

func TestRootFacadeAndQuickStart(t *testing.T) {
	ctx := context.Background()
	client, err := ktc.NewMemoryClient()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	res, err := client.QuickInvoice(ctx, ktc.QuickInvoiceRequest{
		ItemCode:      "3570100F",
		Description:   "Service : Zoho CPaaS",
		PriceCents:    52200,
		Quantity:      1,
		TaxType:       ktc.TaxStandard,
		PriceMode:     ktc.PriceInclusive,
		PaymentMethod: "card",
		Paid:          true,
		BuyerName:     "Test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Document.TotalTaxableCents != 45000 || res.Document.TotalTaxCents != 7200 || res.Document.TotalCents != 52200 {
		t.Fatalf("unexpected totals: %+v", res.Document)
	}
	if res.Receipt.SCU == nil || res.Receipt.SCU.ReceiptSignature == "" {
		t.Fatal("expected SCU signature on receipt")
	}

	pdf, _, err := client.RenderReceipt(ctx, "", res.Document.ID, "pdf")
	if err != nil || len(pdf) < 100 {
		t.Fatalf("RenderReceipt pdf failed: %v", err)
	}

	ver, err := client.VerifyAuditChain(ctx, "")
	if err != nil || !ver.Valid {
		t.Fatalf("audit chain invalid: %+v, err=%v", ver, err)
	}

	// QuickStart validation errors aggregated
	if _, err := ktc.QuickStart(ctx, ktc.QuickConfig{Environment: ktc.EnvSandbox}); err == nil || !strings.Contains(err.Error(), "CmcKey") {
		t.Fatalf("expected aggregated ConfigError, got %v", err)
	}

	// Root Client OSCU v2.0 endpoint methods
	if codes, err := client.SyncCodes(ctx, "", ""); err != nil || len(codes.Data.ClassList) == 0 {
		t.Fatalf("SyncCodes failed: %v", err)
	}
	if cls, err := client.SyncItemClasses(ctx, "", ""); err != nil || len(cls.Data.ItemClassList) == 0 {
		t.Fatalf("SyncItemClasses failed: %v", err)
	}
	if cust, err := client.VerifyCustomerPIN(ctx, "", "P051234567X"); err != nil || len(cust.Data.CustomerList) == 0 {
		t.Fatalf("VerifyCustomerPIN failed: %v", err)
	}
	if sales, err := client.FetchSalesList(ctx, "", ""); err != nil || len(sales.Data.SaleList) == 0 {
		t.Fatalf("FetchSalesList failed: %v", err)
	}
}
