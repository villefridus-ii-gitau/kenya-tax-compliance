package engine

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/receipt"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
)

func newMisuseEngine(t *testing.T, hooks Hooks) (*Engine, context.Context) {
	t.Helper()
	ctx := context.Background()
	eng, err := New(Config{Store: store.NewMemoryStore(), OSCU: oscu.NewSimulator(), Hooks: hooks})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := eng.ConfigureSeller(ctx, store.SellerConfig{
		LegalName: "Test Seller", TIN: "P052296195S", DeviceSerial: "DVC1",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.InitializeDevice(ctx, ""); err != nil {
		t.Fatal(err)
	}
	return eng, ctx
}

func TestNilEngineAndNilContextNeverPanic(t *testing.T) {
	var nilEng *Engine
	if _, err := nilEng.CreateInvoice(nil, InvoiceRequest{}); !errors.Is(err, ErrNilEngine) {
		t.Errorf("nil engine CreateInvoice: %v", err)
	}
	if _, _, err := nilEng.RenderReceipt(nil, "", "", "pdf"); !errors.Is(err, ErrNilEngine) {
		t.Errorf("nil engine RenderReceipt: %v", err)
	}
	if err := nilEng.ProcessInboundCallback(nil, "", nil, ""); !errors.Is(err, ErrNilEngine) {
		t.Errorf("nil engine callback: %v", err)
	}
	if nilEng.Policy() != nil || nilEng.OSCU() != nil {
		t.Error("nil engine accessors must be nil-safe")
	}
	zero := &Engine{}
	if _, err := zero.CreateInvoice(context.Background(), InvoiceRequest{}); !errors.Is(err, ErrNilEngine) {
		t.Errorf("zero engine CreateInvoice: %v", err)
	}

	eng, _ := newMisuseEngine(t, Hooks{})
	res, err := eng.CreateInvoice(nil, InvoiceRequest{ // nil context forgiven
		PaymentMethod: "M-Pesa",
		Buyer:         receipt.PartyInfo{LegalName: "Buyer", Phone: "0712 345 678"},
		Lines:         []tax.PriceInput{{Description: "Item", UnitPriceCents: 11600, TaxType: "standard", PriceMode: "Inclusive"}},
	})
	if err != nil {
		t.Fatalf("nil-context invoice with stringly-typed fields: %v", err)
	}
	if res.Document.Status != store.StatusAccepted {
		t.Fatalf("status = %s", res.Document.Status)
	}
	if res.Receipt.Buyer.Phone != "254712345678" {
		t.Errorf("buyer phone not normalized: %q", res.Receipt.Buyer.Phone)
	}
}

func TestEngineRejectsGarbageIdentifiersAndCurrency(t *testing.T) {
	eng, ctx := newMisuseEngine(t, Hooks{})
	line := []tax.PriceInput{{Description: "Item", UnitPriceCents: 100, TaxType: tax.TaxStandard}}
	if _, err := eng.CreateInvoice(ctx, InvoiceRequest{
		Buyer: receipt.PartyInfo{Phone: "not-a-phone"}, Lines: line,
	}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("bad buyer phone: %v", err)
	}
	if _, err := eng.CreateInvoice(ctx, InvoiceRequest{
		Currency: "KES!!", Lines: line,
	}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("bad currency: %v", err)
	}
	if _, err := eng.IssueCreditNote(ctx, CreditNoteRequest{}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("credit note without original: %v", err)
	}
	if _, err := eng.ReconcileDocument(ctx, ReconcileDecision{Decision: "banana", Reason: "r"}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("reconcile without document id: %v", err)
	}
	from := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := eng.VATReturnSummary(ctx, "", &from, &to); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("from after to: %v", err)
	}
	if _, _, err := eng.RenderReceipt(ctx, "", "", "pdf"); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("render without document id: %v", err)
	}
}

func TestRenderReceiptFormatSpellings(t *testing.T) {
	eng, ctx := newMisuseEngine(t, Hooks{})
	res, err := eng.CreateInvoice(ctx, InvoiceRequest{
		Lines: []tax.PriceInput{{Description: "Item", UnitPriceCents: 11600, TaxType: tax.TaxStandard, PriceMode: tax.PriceInclusive}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for format, wantPrefix := range map[string]string{
		"PDF": "%PDF-", "Thermal-58": "", "80mm": "", "ESC/POS": "", "htm": "", "JSON": "{",
	} {
		data, _, err := eng.RenderReceipt(ctx, "", res.Document.ID, format)
		if err != nil || len(data) == 0 {
			t.Errorf("format %q: %v", format, err)
			continue
		}
		if wantPrefix != "" && !strings.HasPrefix(string(data), wantPrefix) {
			t.Errorf("format %q: unexpected payload head %q", format, data[:min(8, len(data))])
		}
	}
	if _, _, err := eng.RenderReceipt(ctx, "", res.Document.ID, "banana"); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("banana format: %v", err)
	} else if !strings.Contains(err.Error(), "thermal80") {
		t.Errorf("format error should list options: %v", err)
	}
}

func TestReconcileDecisionSpellingsAndLastReqDtFormats(t *testing.T) {
	eng, ctx := newMisuseEngine(t, Hooks{})
	// Uncertain submission via transport fault, then resolve with a
	// human-spelled decision.
	sim := eng.oscu.(*oscu.Simulator)
	sim.SetNextError(errors.New("network down"))
	res, err := eng.CreateInvoice(ctx, InvoiceRequest{
		Lines: []tax.PriceInput{{Description: "Item", UnitPriceCents: 11600, TaxType: tax.TaxStandard, PriceMode: tax.PriceInclusive}},
	})
	if !errors.Is(err, ErrSubmissionPending) {
		t.Fatalf("expected pending: %v res=%+v", err, res)
	}
	doc, err := eng.ReconcileDocument(ctx, ReconcileDecision{
		DocumentID: res.Document.ID, Decision: "not submitted", Reason: "provider unreachable",
	})
	if err != nil || doc.Status != store.StatusRejected {
		t.Fatalf("reconcile 'not submitted': %v %+v", err, doc)
	}
	if _, err := eng.ReconcileDocument(ctx, ReconcileDecision{
		DocumentID: res.Document.ID, Decision: "banana", Reason: "r",
	}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("banana decision: %v", err)
	}
	// last_req_dt paste formats.
	for _, in := range []string{"20260101", "2026-01-01", "2026-01-01 10:30:00", "2026-01-01T07:30:00Z", "20260101103000"} {
		req, err := eng.lastReq(ctx, "", in)
		if err != nil {
			t.Errorf("lastReq(%q): %v", in, err)
			continue
		}
		if len(req.LastReqDt) != 14 {
			t.Errorf("lastReq(%q) normalized to %q", in, req.LastReqDt)
		}
	}
	if req, _ := eng.lastReq(ctx, "", "2026-01-01T07:30:00Z"); req.LastReqDt != "20260101103000" {
		t.Errorf("RFC3339 EAT conversion: %s", req.LastReqDt)
	}
	if _, err := eng.lastReq(ctx, "", "banana"); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("banana last_req_dt: %v", err)
	}
}

func TestWebhookSignatureEncodings(t *testing.T) {
	body := []byte(`{"event":"x"}`)
	secret := "s3cret"
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	raw := mac.Sum(nil)
	cases := map[string]bool{
		hex.EncodeToString(raw):                                   true,
		strings.ToUpper(hex.EncodeToString(raw)):                  true,
		"sha256=" + hex.EncodeToString(raw):                       true,
		"SHA256=" + hex.EncodeToString(raw):                       true,
		base64.StdEncoding.EncodeToString(raw):                    true,
		base64.RawURLEncoding.EncodeToString(raw):                 true,
		hex.EncodeToString([]byte("wrong-wrong-wrongwrongwrong")): false,
		"": false,
	}
	for sig, want := range cases {
		if got := verifyHMACSHA256(body, secret, sig); got != want {
			t.Errorf("verifyHMACSHA256(%q) = %v, want %v", sig, got, want)
		}
	}
}

func TestEngineNewRejectsTypedNilStore(t *testing.T) {
	var typedNil *store.MemoryStore
	if _, err := New(Config{Store: typedNil}); err == nil {
		t.Error("typed-nil store must be rejected at construction, not panic later")
	}
	var nilSim *oscu.Simulator
	eng, err := New(Config{Store: store.NewMemoryStore(), OSCU: nilSim})
	if err != nil {
		t.Fatalf("typed-nil transport forgiven to simulator default: %v", err)
	}
	if eng.OSCU() == nil || eng.OSCU().Environment() != oscu.EnvLocal {
		t.Errorf("transport = %v", eng.OSCU())
	}
}

func TestEngineMasterDataValidation(t *testing.T) {
	eng, ctx := newMisuseEngine(t, Hooks{})
	if _, err := eng.RegisterItem(ctx, "", oscu.SaveItemRequest{}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("empty item codes: %v", err)
	}
	if _, err := eng.RegisterItem(ctx, "", oscu.SaveItemRequest{
		ItemCode: "I1", ItemClassCode: "43231500", TaxType: "banana",
	}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("banana tax type on item: %v", err)
	}
	// Aliases normalize instead of reaching KRA verbatim.
	if _, err := eng.RegisterItem(ctx, "", oscu.SaveItemRequest{
		ItemCode: "I1", ItemClassCode: "43231500", TaxType: "standard",
	}); err != nil {
		t.Errorf("standard tax type on item: %v", err)
	}
	if _, err := eng.RecordPurchase(ctx, "", oscu.InsertPurchaseRequest{}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("purchase without invoice_no: %v", err)
	}
	if _, err := eng.SyncStockMaster(ctx, "", oscu.SaveStockMasterRequest{}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("stock master without item_code: %v", err)
	}
}

func TestPanickingHookIsReportedNotFatal(t *testing.T) {
	eng, ctx := newMisuseEngine(t, Hooks{
		OnAccepted: func(context.Context, *store.FiscalDocument, *receipt.ReceiptData) {
			panic("host bug")
		},
	})
	res, err := eng.CreateInvoice(ctx, InvoiceRequest{
		Lines: []tax.PriceInput{{Description: "Item", UnitPriceCents: 11600, TaxType: tax.TaxStandard, PriceMode: tax.PriceInclusive}},
	})
	if err == nil || !strings.Contains(err.Error(), "hook panicked") {
		t.Fatalf("expected hook panic surfaced as error, got %v", err)
	}
	if res.Document.Status != store.StatusAccepted {
		t.Fatalf("fiscal outcome must persist despite hook panic: %s", res.Document.Status)
	}
}
