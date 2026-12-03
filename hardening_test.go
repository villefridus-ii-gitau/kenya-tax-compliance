package kenyatax_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	ktc "github.com/villefridus-ii-gitau/kenya-tax-compliance"
)

func TestNilClientAndConcurrencyAndNoSecretLeak(t *testing.T) {
	var nilClient *ktc.Client
	if _, err := nilClient.QuickInvoice(context.Background(), ktc.QuickInvoiceRequest{}); !errors.Is(err, ktc.ErrNilClient) {
		t.Fatalf("expected ErrNilClient, got %v", err)
	}

	ctx := context.Background()
	client, err := ktc.QuickStart(ctx, ktc.QuickConfig{
		Environment:  ktc.EnvLocal,
		TIN:          "P052296195S",
		BranchID:     "00",
		DeviceSerial: "KRASW001",
		LegalName:    "TEST MERCHANT LTD",
		CmcKey:       "ULTRA-SECRET-CMC-KEY",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := client.QuickInvoice(ctx, ktc.QuickInvoiceRequest{
				Description: "Concurrent Item",
				PriceCents:  11600,
				TaxType:     ktc.TaxStandard,
				PriceMode:   ktc.PriceInclusive,
				Paid:        true,
			})
			if err != nil {
				t.Errorf("concurrent invoice %d failed: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()

	docs, err := client.Hub.Store.ListDocuments(ctx, ktc.Filter{})
	if err != nil || len(docs) != 12 {
		t.Fatalf("expected 12 documents, got %d, err=%v", len(docs), err)
	}
	seen := map[int64]bool{}
	for _, d := range docs {
		if seen[d.InvoiceNumber] {
			t.Fatalf("duplicate invoice number %d", d.InvoiceNumber)
		}
		seen[d.InvoiceNumber] = true
		if strings.Contains(string(d.RequestSnapshot), "ULTRA-SECRET-CMC-KEY") {
			t.Fatal("cmcKey leaked into RequestSnapshot")
		}
	}
	ver, err := client.VerifyAuditChain(ctx, "")
	if err != nil || !ver.Valid {
		t.Fatalf("audit chain invalid after concurrent writes: %+v, err=%v", ver, err)
	}
}
