package kenyatax_test

import (
	"context"
	"testing"

	ktc "github.com/villefridus-ii-gitau/kenya-tax-compliance"
)

func BenchmarkCalculatePrice(b *testing.B) {
	in := ktc.PriceInput{
		UnitPriceCents: 52200, Quantity: 1, TaxType: ktc.TaxStandard, PriceMode: ktc.PriceInclusive,
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := ktc.CalculatePrice(in); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkQuickInvoiceMemory(b *testing.B) {
	client, err := ktc.NewMemoryClient()
	if err != nil {
		b.Fatal(err)
	}
	defer client.Close()
	ctx := context.Background()
	req := ktc.QuickInvoiceRequest{
		ItemCode: "3570100F", Description: "Zoho CPaaS",
		PriceCents: 52200, TaxType: ktc.TaxStandard, PriceMode: ktc.PriceInclusive, Paid: true,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := client.QuickInvoice(ctx, req); err != nil {
			b.Fatal(err)
		}
	}
}
