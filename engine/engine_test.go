package engine

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/receipt"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
)

func TestEngineFullLifecycleReconciliationCreditNoteAndVAT3(t *testing.T) {
	ctx := context.Background()
	mem := store.NewMemoryStore()
	sim := oscu.NewSimulator()

	var webhookHits atomic.Int32
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-KTC-Signature") == "" {
			t.Errorf("missing outbound HMAC signature")
		}
		webhookHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	var hookAccepted atomic.Int32
	eng, err := New(Config{
		Store: mem,
		OSCU:  sim,
		Hooks: Hooks{
			OnAccepted: func(context.Context, *store.FiscalDocument, *receipt.ReceiptData) {
				hookAccepted.Add(1)
			},
		},
		Webhooks: WebhookConfig{
			OutboundURL:    whSrv.URL,
			OutboundSecret: "secret-123",
			InboundSecret:  "in-secret",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, err = eng.ConfigureSeller(ctx, store.SellerConfig{
		LegalName:    "ZOHO SOFTWARE SOLUTIONS PRIVATE LTD",
		TIN:          "P052296195S",
		BranchID:     "00",
		DeviceSerial: "KRASW001",
		Address:      "Muthangari Drive, Nairobi",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.InitializeDevice(ctx, ""); err != nil {
		t.Fatal(err)
	}

	// 1. Create Zoho-style invoice
	res, err := eng.CreateInvoice(ctx, InvoiceRequest{
		IdempotencyKey:   "order-1",
		TraderInvoiceNo:  "80210033566",
		PaymentMethod:    "card",
		PaymentMadeCents: 52200,
		Buyer:            receipt.PartyInfo{LegalName: "Test"},
		Lines: []tax.PriceInput{{
			ItemCode:       "3570100F",
			Description:    "Service : Zoho CPaaS",
			UnitPriceCents: 52200,
			Quantity:       1,
			TaxType:        tax.TaxStandard,
			PriceMode:      tax.PriceInclusive,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Document.Status != store.StatusAccepted || !res.Document.EvidenceComplete || res.Receipt.SCU == nil {
		t.Fatalf("expected accepted invoice with SCU evidence, got %+v", res.Document)
	}
	if hookAccepted.Load() != 1 || webhookHits.Load() != 1 {
		t.Fatalf("expected hook and webhook to fire once, got hook=%d wh=%d", hookAccepted.Load(), webhookHits.Load())
	}

	// Idempotency replay
	replay, err := eng.CreateInvoice(ctx, InvoiceRequest{IdempotencyKey: "order-1"})
	if err != nil || replay.Document.ID != res.Document.ID {
		t.Fatalf("idempotency replay failed: %v", err)
	}

	// Render PDF & HTML
	pdf, ct, err := eng.RenderReceipt(ctx, "", res.Document.ID, "pdf")
	if err != nil || ct != "application/pdf" || len(pdf) < 100 {
		t.Fatalf("RenderReceipt pdf failed: %v", err)
	}

	// 2. Transport error -> RECONCILIATION_REQUIRED & blind retry blocked
	sim.SetNextError(errors.New("dial tcp timeout"))
	unk, err := eng.CreateInvoice(ctx, InvoiceRequest{
		Lines: []tax.PriceInput{{Description: "Item", UnitPriceCents: 10000, Quantity: 1, TaxType: tax.TaxStandard}},
	})
	if err == nil || unk.Document.Status != store.StatusReconciliationRequired {
		t.Fatalf("expected RECONCILIATION_REQUIRED, got %v, %+v", err, unk)
	}
	if _, err := eng.RetryDocument(ctx, "", unk.Document.ID); !errors.Is(err, ErrBlindRetry) {
		t.Fatalf("expected ErrBlindRetry, got %v", err)
	}

	// Reconcile NOT_SUBMITTED -> Retry succeeds
	if _, err := eng.ReconcileDocument(ctx, ReconcileDecision{
		DocumentID: unk.Document.ID, Decision: "NOT_SUBMITTED", Reason: "verified absent on portal",
	}); err != nil {
		t.Fatal(err)
	}
	retried, err := eng.RetryDocument(ctx, "", unk.Document.ID)
	if err != nil || retried.Document.Status != store.StatusAccepted {
		t.Fatalf("retry after reconciliation failed: %v", err)
	}

	// 3. Full Credit Note + over-credit rejection
	cn, err := eng.IssueCreditNote(ctx, CreditNoteRequest{
		OriginalDocumentID: res.Document.ID,
		RefundReasonCode:   "06",
	})
	if err != nil || cn.Document.Status != store.StatusAccepted {
		t.Fatalf("credit note failed: %v", err)
	}
	if _, err := eng.IssueCreditNote(ctx, CreditNoteRequest{
		OriginalDocumentID: res.Document.ID,
	}); !errors.Is(err, ErrCreditExceedsBalance) {
		t.Fatalf("expected ErrCreditExceedsBalance, got %v", err)
	}

	// 4. Purchase & VAT3 summary
	if _, err := eng.RecordPurchase(ctx, "", oscu.InsertPurchaseRequest{
		InvoiceNo: 1, SupplierInvcNo: 99, ReceiptType: "S", PaymentType: "01",
		PurchaseType: "N", PurchaseStatus: "02", ConfirmedAt: "20261101120000", PurchaseDate: "20261101",
		TotalItemCount: 1, TotalTaxable: 5000, TotalTax: 800, TotalAmount: 5800,
	}); err != nil {
		t.Fatal(err)
	}
	vat3, err := eng.VATReturnSummary(ctx, "", nil, nil)
	if err != nil || vat3.NetVATPayable != 800 {
		t.Fatalf("unexpected VAT3 summary: %+v, err=%v", vat3, err)
	}

	// 5. Inbound webhook HMAC check
	payload := []byte(`{"event":"sync","invcNo":1}`)
	mac := hmac.New(sha256.New, []byte("in-secret"))
	mac.Write(payload)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if err := eng.ProcessInboundCallback(ctx, "", payload, sig); err != nil {
		t.Fatalf("valid inbound webhook failed: %v", err)
	}
	if err := eng.ProcessInboundCallback(ctx, "", payload, "sha256=deadbeef"); !errors.Is(err, ErrInvalidWebhookSig) {
		t.Fatalf("expected ErrInvalidWebhookSig, got %v", err)
	}

	// 6. Tourism Levy invoice reconciles cleanly with OSCU (no 910 error)
	tlRes, err := eng.CreateInvoice(ctx, InvoiceRequest{
		PaymentMethod:    "card",
		PaymentMadeCents: 11800,
		Lines: []tax.PriceInput{{
			ItemCode:       "HOTEL-01",
			Description:    "Hotel Accommodation",
			UnitPriceCents: 11800,
			Quantity:       1,
			TaxType:        tax.TaxStandard,
			PriceMode:      tax.PriceInclusive,
			TourismLevy:    true,
		}},
	})
	if err != nil || tlRes.Document.Status != store.StatusAccepted || tlRes.Document.TotalCents != 11800 {
		t.Fatalf("tourism levy invoice failed: err=%v, doc=%+v", err, tlRes)
	}
}

func TestCancellationPersistsUncertainOutcome(t *testing.T) {
	mem := store.NewMemoryStore()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	eng, err := New(Config{Store: mem, OSCU: cancelingSaleTransport{
		Simulator: oscu.NewSimulator(), cancel: cancel,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ConfigureSeller(ctx, store.SellerConfig{TIN: "P052296195S", DeviceSerial: "DVC1", LegalName: "Test Seller"}); err != nil {
		t.Fatal(err)
	}
	req := InvoiceRequest{IdempotencyKey: "canceled-order", Lines: []tax.PriceInput{{UnitPriceCents: 1000}}}
	res, err := eng.CreateInvoice(ctx, req)
	if !errors.Is(err, ErrSubmissionPending) || !errors.Is(err, context.Canceled) || res == nil {
		t.Fatalf("expected uncertain fiscal result with cancellation, got %v, %v", res, err)
	}
	doc, err := mem.GetDocument(t.Context(), "default", res.Document.ID)
	if err != nil || !doc.ReconcileRequired {
		t.Fatalf("cancellation lost the fiscal outcome: %v, %v", doc, err)
	}
	if _, err := eng.RetryDocument(t.Context(), "", doc.ID); !errors.Is(err, ErrBlindRetry) {
		t.Fatalf("canceled submission should block retry: %v", err)
	}
}

type cancelingSaleTransport struct {
	*oscu.Simulator
	cancel context.CancelFunc
}

func (c cancelingSaleTransport) SaveTrnsSalesOsdc(ctx context.Context, _ *oscu.SaveSaleRequest) (*oscu.SaveSaleResponse, error) {
	c.cancel()
	return nil, ctx.Err()
}
