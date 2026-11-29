// Package engine orchestrates the complete KRA eTIMS OSCU fiscal lifecycle:
// seller/device initialization, exact tax calculation, numbered immutable submission
// snapshots, KRA OSCU callbacks/webhooks, reconciliation of uncertain outcomes,
// bounded credit notes, receipt rendering, and iTax VAT3 return summaries.
package engine

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kenya-tax-compliance/kenya-tax-compliance/audit"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/money"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/oscu"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/receipt"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/store"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/tax"
)

var (
	ErrDisabled             = errors.New("fiscal engine is disabled")
	ErrSellerNotConfigured  = errors.New("seller KRA PIN, branch, and device serial must be configured first")
	ErrBlindRetry           = errors.New("cannot blindly retry a document with an unknown outcome; reconcile first")
	ErrNotRetryable         = errors.New("only REJECTED documents can be retried")
	ErrOriginalNotAccepted  = errors.New("credit note requires an ACCEPTED original invoice")
	ErrCreditExceedsBalance = errors.New("credit note amount exceeds remaining uncredited balance")
	ErrInvalidWebhookSig    = errors.New("invalid KRA webhook HMAC signature")
	ErrWebhookNotConfigured = errors.New("webhook secret is not configured")
)

// Hooks allows host applications to receive synchronous/in-process callbacks
// on fiscal lifecycle transitions.
type Hooks struct {
	OnAccepted               func(ctx context.Context, doc *store.FiscalDocument, rec *receipt.ReceiptData)
	OnRejected               func(ctx context.Context, doc *store.FiscalDocument, rej *oscu.RejectionError)
	OnReconciliationRequired func(ctx context.Context, doc *store.FiscalDocument, reason string)
	OnCreditNoteAccepted     func(ctx context.Context, doc *store.FiscalDocument, rec *receipt.ReceiptData)
}

// WebhookConfig configures outbound signed callbacks and inbound webhook verification.
type WebhookConfig struct {
	OutboundURL                string
	OutboundSecret             string
	OutboundTimeout            time.Duration
	InboundSecret              string
	AllowUnauthenticatedInbound bool
}

// Config configures the fiscal Engine.
type Config struct {
	Store       store.Store
	Audit       *audit.Logger
	OSCU        oscu.Transport
	Policy      *tax.Policy
	Hooks       Hooks
	Webhooks    WebhookConfig
	DefaultTenant string
	Now         func() time.Time
}

// Engine is the core fiscal orchestrator.
type Engine struct {
	store         store.Store
	audit         *audit.Logger
	oscu          oscu.Transport
	policy        *tax.Policy
	hooks         Hooks
	webhooks      WebhookConfig
	httpClient    *http.Client
	defaultTenant string
	now           func() time.Time
}

// New creates an Engine.
func New(cfg Config) (*Engine, error) {
	if cfg.Store == nil {
		return nil, errors.New("store is required")
	}
	if cfg.Audit == nil {
		cfg.Audit = audit.NewLogger(cfg.Store)
	}
	if cfg.OSCU == nil {
		cfg.OSCU = oscu.NewSimulator()
	}
	if cfg.Policy == nil {
		cfg.Policy = tax.DefaultPolicy()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.DefaultTenant == "" {
		cfg.DefaultTenant = "default"
	}
	timeout := cfg.Webhooks.OutboundTimeout
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 5 * time.Second
	}
	rt := http.DefaultTransport.(*http.Transport).Clone()
	rt.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	hc := &http.Client{
		Timeout:   timeout,
		Transport: rt,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("webhook redirects are not permitted")
		},
	}
	return &Engine{
		store:         cfg.Store,
		audit:         cfg.Audit,
		oscu:          cfg.OSCU,
		policy:        cfg.Policy,
		hooks:         cfg.Hooks,
		webhooks:      cfg.Webhooks,
		httpClient:    hc,
		defaultTenant: cfg.DefaultTenant,
		now:           cfg.Now,
	}, nil
}

// Policy returns the active tax policy.
func (e *Engine) Policy() *tax.Policy { return e.policy }

// OSCU returns the configured KRA OSCU transport.
func (e *Engine) OSCU() oscu.Transport { return e.oscu }

func (e *Engine) tenantOrDefault(t string) string {
	if strings.TrimSpace(t) == "" {
		return e.defaultTenant
	}
	return strings.TrimSpace(t)
}

// ConfigureSeller saves or updates a tenant's KRA taxpayer, branch, and device configuration.
func (e *Engine) ConfigureSeller(ctx context.Context, s store.SellerConfig) (*store.SellerConfig, error) {
	s.TenantID = e.tenantOrDefault(s.TenantID)
	pin, err := money.NormalizeKRAPIN(s.TIN)
	if err != nil {
		return nil, err
	}
	s.TIN = pin
	if strings.TrimSpace(s.BranchID) == "" {
		s.BranchID = "00"
	}
	if strings.TrimSpace(s.DeviceSerial) == "" {
		return nil, errors.New("device_serial is required")
	}
	if strings.TrimSpace(s.LegalName) == "" {
		s.LegalName = s.TradingName
	}
	if strings.TrimSpace(s.LegalName) == "" {
		return nil, errors.New("legal_name is required")
	}
	if strings.TrimSpace(s.Country) == "" {
		s.Country = "Kenya"
	}
	s.UpdatedAt = e.now().UTC()
	if err := e.store.SaveSeller(ctx, &s); err != nil {
		return nil, err
	}
	_, _ = e.audit.Record(ctx, audit.Event{
		TenantID: s.TenantID, ActorID: "system", Action: "seller.configure",
		ResourceType: "seller", ResourceID: s.TIN,
		Details: map[string]any{"tin": s.TIN, "branch_id": s.BranchID, "device_serial": s.DeviceSerial},
	})
	return &s, nil
}

// ReadinessReport summarizes fiscal configuration and document counts for a tenant.
type ReadinessReport struct {
	TenantID               string           `json:"tenant_id"`
	Environment            oscu.Environment `json:"environment"`
	EvidenceSource         oscu.EvidenceSource `json:"evidence_source"`
	TransportAvailable     bool             `json:"transport_available"`
	SellerConfigured       bool             `json:"seller_configured"`
	DeviceInitialized      bool             `json:"device_initialized"`
	Seller                 *store.SellerConfig `json:"seller,omitempty"`
	AcceptedCount          int              `json:"accepted_count"`
	RejectedCount          int              `json:"rejected_count"`
	ReconciliationRequired int              `json:"reconciliation_required"`
}

// Readiness returns current operational readiness for tenantID.
func (e *Engine) Readiness(ctx context.Context, tenantID string) (*ReadinessReport, error) {
	tid := e.tenantOrDefault(tenantID)
	rep := &ReadinessReport{
		TenantID:           tid,
		Environment:        e.oscu.Environment(),
		EvidenceSource:     e.oscu.EvidenceSource(),
		TransportAvailable: e.oscu.Available(),
	}
	if s, err := e.store.GetSeller(ctx, tid); err == nil {
		rep.SellerConfigured = true
		rep.DeviceInitialized = s.Initialized
		rep.Seller = s
	}
	docs, err := e.store.ListDocuments(ctx, store.Filter{TenantID: tid})
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		switch d.Status {
		case store.StatusAccepted:
			rep.AcceptedCount++
		case store.StatusRejected:
			rep.RejectedCount++
		case store.StatusReconciliationRequired, store.StatusManualReview:
			rep.ReconciliationRequired++
		}
	}
	return rep, nil
}

// InitializeDevice calls KRA /selectInitOsdcInfo and updates stored seller/SCU metadata
// without ever persisting cmcKey.
func (e *Engine) InitializeDevice(ctx context.Context, tenantID string) (*oscu.InitOsdcResponse, error) {
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	resp, err := e.oscu.SelectInitOsdcInfo(ctx, &oscu.InitOsdcRequest{
		TIN:          seller.TIN,
		BranchID:     seller.BranchID,
		DeviceSerial: seller.DeviceSerial,
	})
	if err != nil {
		return nil, err
	}
	seller.Initialized = true
	seller.SDCID = resp.Data.Info.SDCID
	seller.MRCNo = resp.Data.Info.MRCNo
	seller.DeviceID = resp.Data.Info.DeviceID
	if resp.Data.Info.BranchName != "" {
		seller.BranchName = resp.Data.Info.BranchName
	}
	seller.LastSaleInvcNo = resp.Data.Info.LastSaleInvcNo
	seller.LastSaleRcptNo = resp.Data.Info.LastSaleRcptNo
	seller.LastPchsInvcNo = resp.Data.Info.LastPchsInvcNo
	seller.UpdatedAt = e.now().UTC()
	if err := e.store.SaveSeller(ctx, seller); err != nil {
		return nil, err
	}
	_, _ = e.audit.Record(ctx, audit.Event{
		TenantID: tid, ActorID: "system", Action: "device.initialize",
		ResourceType: "device", ResourceID: seller.DeviceSerial,
		Details: map[string]any{"sdc_id": seller.SDCID, "mrc_no": seller.MRCNo},
	})
	return resp, nil
}


// InvoiceRequest is the developer-friendly request to calculate, submit to KRA OSCU,
// and generate a print-ready Tax Invoice / Receipt.
type InvoiceRequest struct {
	TenantID         string            `json:"tenant_id,omitempty"`
	IdempotencyKey   string            `json:"idempotency_key,omitempty"`
	TraderInvoiceNo  string            `json:"trader_invoice_no,omitempty"`
	PONumber         string            `json:"po_number,omitempty"`
	Terms            string            `json:"terms,omitempty"`
	DueDate          string            `json:"due_date,omitempty"`
	Currency         string            `json:"currency,omitempty"`
	PaymentMethod    string            `json:"payment_method,omitempty"`
	PaymentMadeCents int64             `json:"payment_made_cents,omitempty"`
	Remark           string            `json:"remark,omitempty"`
	Buyer            receipt.PartyInfo `json:"buyer,omitempty"`
	Lines            []tax.PriceInput  `json:"lines"`
}

// InvoiceResult bundles the persisted FiscalDocument, exact Tax Calculation, and ReceiptData.
type InvoiceResult struct {
	Document    *store.FiscalDocument   `json:"document"`
	Calculation *tax.InvoiceCalculation `json:"calculation"`
	Receipt     *receipt.ReceiptData    `json:"receipt"`
}

// CreateInvoice calculates all Kenyan taxes, allocates an immutable monotonic invoice number,
// submits to KRA OSCU /saveTrnsSalesOsdc, validates SCU evidence, and returns the print-ready receipt.
func (e *Engine) CreateInvoice(ctx context.Context, req InvoiceRequest) (*InvoiceResult, error) {
	tid := e.tenantOrDefault(req.TenantID)
	if req.IdempotencyKey != "" {
		if existing, err := e.store.GetDocumentByIdempotencyKey(ctx, tid, req.IdempotencyKey); err == nil {
			var rec receipt.ReceiptData
			if len(existing.ReceiptSnapshot) > 0 {
				_ = json.Unmarshal(existing.ReceiptSnapshot, &rec)
			}
			return &InvoiceResult{Document: existing, Receipt: &rec}, nil
		}
	}

	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	if !e.oscu.Available() {
		return nil, ErrDisabled
	}

	pmtCode, err := tax.NormalizePaymentType(req.PaymentMethod)
	if err != nil {
		return nil, err
	}
	if req.Buyer.PIN != "" {
		normPin, err := money.NormalizeKRAPIN(req.Buyer.PIN)
		if err != nil {
			return nil, fmt.Errorf("buyer PIN: %w", err)
		}
		req.Buyer.PIN = normPin
	}

	calc, err := e.policy.CalculateInvoice(tax.InvoiceInput{
		Lines:            req.Lines,
		PaymentMadeCents: req.PaymentMadeCents,
	})
	if err != nil {
		return nil, err
	}
	if calc.TotalAmountCents <= 0 {
		return nil, errors.New("invoice total must be positive")
	}

	invcNo, err := e.store.NextInvoiceNumber(ctx, tid, seller.TIN, seller.BranchID, seller.DeviceSerial)
	if err != nil {
		return nil, err
	}
	trdNo := strings.TrimSpace(req.TraderInvoiceNo)
	if trdNo == "" {
		trdNo = fmt.Sprintf("INV-%s-%05d", money.FormatKRADate(e.now()), invcNo)
	}
	currency := strings.ToUpper(strings.TrimSpace(req.Currency))
	if currency == "" {
		currency = "KES"
	}

	now := e.now().UTC()
	oscuReq := buildOSCUSaleRequest(seller, invcNo, 0, trdNo, tax.ReceiptSale, pmtCode, "", req.Buyer, calc, now, req.Remark)
	reqBytes, err := json.Marshal(oscuReq)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(reqBytes)
	reqHash := hex.EncodeToString(sum[:])
	canonBytes, _ := json.Marshal(calc)

	docID, err := randID("doc")
	if err != nil {
		return nil, err
	}
	doc := &store.FiscalDocument{
		ID:                  docID,
		TenantID:            tid,
		IdempotencyKey:      req.IdempotencyKey,
		DocumentType:        store.DocSale,
		Status:              store.StatusPrepared,
		TIN:                 seller.TIN,
		BranchID:            seller.BranchID,
		DeviceSerial:        seller.DeviceSerial,
		InvoiceNumber:       invcNo,
		TraderInvoiceNumber: trdNo,
		Currency:            currency,
		TotalTaxableCents:   calc.TotalTaxableCents,
		TotalTaxCents:       calc.TotalTaxCents,
		TotalCents:          calc.TotalAmountCents,
		PaymentMadeCents:    req.PaymentMadeCents,
		RequestHash:         reqHash,
		CanonicalSnapshot:   canonBytes,
		RequestSnapshot:     reqBytes,
		CreatedAt:           now,
		UpdatedAt:           now,
	}

	rec := buildReceiptData(receipt.KindTaxInvoice, seller, req.Buyer, trdNo, "", req.Terms, req.DueDate, req.PONumber, currency, string(pmtCode), req.Remark, calc, nil, oscu.EvidenceNone, now)
	recBytes, _ := json.Marshal(rec)
	doc.ReceiptSnapshot = recBytes

	if err := e.store.SaveDocument(ctx, doc); err != nil {
		return nil, err
	}

	return e.submitAndFinalize(ctx, doc, oscuReq, seller, &rec, calc)
}

func (e *Engine) submitAndFinalize(ctx context.Context, doc *store.FiscalDocument, oscuReq *oscu.SaveSaleRequest, seller *store.SellerConfig, rec *receipt.ReceiptData, calc *tax.InvoiceCalculation) (*InvoiceResult, error) {
	doc.AttemptCount++
	doc.Status = store.StatusSubmitting
	doc.UpdatedAt = e.now().UTC()
	_ = e.store.SaveDocument(ctx, doc)

	resp, err := e.oscu.SaveTrnsSalesOsdc(ctx, oscuReq)
	attID, _ := randID("att")
	if err != nil {
		var rej *oscu.RejectionError
		if errors.As(err, &rej) {
			doc.Status = store.StatusRejected
			doc.LastErrorCode = rej.Code
			doc.LastError = rej.Message
			doc.UpdatedAt = e.now().UTC()
			_ = e.store.SaveDocument(ctx, doc)
			_ = e.store.SaveAttempt(ctx, &store.FiscalAttempt{
				ID: attID, TenantID: doc.TenantID, DocumentID: doc.ID,
				AttemptNumber: doc.AttemptCount, Outcome: "REJECTED",
				ErrorCode: rej.Code, ErrorMessage: rej.Message, CreatedAt: e.now().UTC(),
			})
			_, _ = e.audit.Record(ctx, audit.Event{
				TenantID: doc.TenantID, ActorID: "system", Action: "fiscal.rejected",
				ResourceType: "fiscal_document", ResourceID: doc.ID, Outcome: "rejected",
				Details: map[string]any{"invc_no": doc.InvoiceNumber, "code": rej.Code, "msg": rej.Message},
			})
			if e.hooks.OnRejected != nil {
				e.hooks.OnRejected(ctx, doc, rej)
			}
			return &InvoiceResult{Document: doc, Calculation: calc, Receipt: rec}, rej
		}

		// Uncertain transport/network error -> RECONCILIATION_REQUIRED (never blind retry)
		doc.Status = store.StatusReconciliationRequired
		doc.ReconcileRequired = true
		doc.LastErrorCode = "SUBMISSION_UNCONFIRMED"
		doc.LastError = err.Error()
		doc.UpdatedAt = e.now().UTC()
		_ = e.store.SaveDocument(ctx, doc)
		_ = e.store.SaveAttempt(ctx, &store.FiscalAttempt{
			ID: attID, TenantID: doc.TenantID, DocumentID: doc.ID,
			AttemptNumber: doc.AttemptCount, Outcome: "UNKNOWN",
			ErrorCode: "SUBMISSION_UNCONFIRMED", ErrorMessage: err.Error(), CreatedAt: e.now().UTC(),
		})
		_, _ = e.audit.Record(ctx, audit.Event{
			TenantID: doc.TenantID, ActorID: "system", Action: "fiscal.reconcile_required",
			ResourceType: "fiscal_document", ResourceID: doc.ID, Outcome: "unknown",
			Details: map[string]any{"invc_no": doc.InvoiceNumber, "error": err.Error()},
		})
		if e.hooks.OnReconciliationRequired != nil {
			e.hooks.OnReconciliationRequired(ctx, doc, err.Error())
		}
		return &InvoiceResult{Document: doc, Calculation: calc, Receipt: rec}, err
	}

	respBytes, _ := json.Marshal(resp)
	doc.ResponseSnapshot = respBytes

	ev, complete := extractEvidence(seller, doc.InvoiceNumber, resp, e.oscu.EvidenceSource(), e.oscu.Environment())
	doc.Evidence = ev
	doc.EvidenceComplete = complete
	if !complete {
		doc.Status = store.StatusReconciliationRequired
		doc.ReconcileRequired = true
		doc.LastErrorCode = "INCOMPLETE_EVIDENCE"
		doc.LastError = "KRA returned 000 but SCU evidence fields were incomplete"
		doc.UpdatedAt = e.now().UTC()
		_ = e.store.SaveDocument(ctx, doc)
		_ = e.store.SaveAttempt(ctx, &store.FiscalAttempt{
			ID: attID, TenantID: doc.TenantID, DocumentID: doc.ID,
			AttemptNumber: doc.AttemptCount, Outcome: "INCOMPLETE_EVIDENCE",
			ErrorCode: "INCOMPLETE_EVIDENCE", ErrorMessage: doc.LastError, CreatedAt: e.now().UTC(),
		})
		if e.hooks.OnReconciliationRequired != nil {
			e.hooks.OnReconciliationRequired(ctx, doc, doc.LastError)
		}
		return &InvoiceResult{Document: doc, Calculation: calc, Receipt: rec}, errors.New(doc.LastError)
	}

	acceptedAt := e.now().UTC()
	doc.Status = store.StatusAccepted
	doc.ReconcileRequired = false
	doc.LastErrorCode = ""
	doc.LastError = ""
	doc.AcceptedAt = &acceptedAt
	doc.UpdatedAt = acceptedAt

	rec.EvidenceSource = ev.Source
	rec.IsLocalFixture = ev.Source == oscu.EvidenceLocalFixture
	rec.IsTaxInvoice = doc.DocumentType == store.DocSale
	if doc.DocumentType == store.DocCreditNote {
		rec.Kind = receipt.KindCreditNote
	} else {
		rec.Kind = receipt.KindTaxInvoice
	}
	scuDateDisplay := ev.SCUDateTime
	if parsed, perr := money.ParseKRADateTime(ev.SCUDateTime); perr == nil {
		scuDateDisplay = money.FormatSCUDisplay(parsed)
	}
	rec.SCU = &receipt.SCUInfo{
		DateBySCU:            scuDateDisplay,
		ControlUnitNumber:    ev.ControlUnitNumber,
		ControlUnitInvoiceNo: ev.ControlUnitInvoiceNo,
		InternalData:         money.FormatKRABlocks(ev.InternalData),
		ReceiptSignature:     money.FormatKRABlocks(ev.ReceiptSignature),
		VerificationURL:      ev.VerificationURL,
		QRHint:               "Scan the QR code to connect with KRA and verify the document.",
	}
	rec.NormalizeTruthfulness()
	recBytes, _ := json.Marshal(rec)
	doc.ReceiptSnapshot = recBytes

	if err := e.store.SaveDocument(ctx, doc); err != nil {
		return nil, err
	}
	_ = e.store.SaveAttempt(ctx, &store.FiscalAttempt{
		ID: attID, TenantID: doc.TenantID, DocumentID: doc.ID,
		AttemptNumber: doc.AttemptCount, Outcome: "ACCEPTED", CreatedAt: acceptedAt,
	})
	_, _ = e.audit.Record(ctx, audit.Event{
		TenantID: doc.TenantID, ActorID: "system", Action: "fiscal.accepted",
		ResourceType: "fiscal_document", ResourceID: doc.ID,
		Details: map[string]any{
			"invc_no":     doc.InvoiceNumber,
			"cu_invoice":  ev.ControlUnitInvoiceNo,
			"total_cents": doc.TotalCents,
			"source":      ev.Source,
		},
	})

	if doc.DocumentType == store.DocCreditNote {
		if e.hooks.OnCreditNoteAccepted != nil {
			e.hooks.OnCreditNoteAccepted(ctx, doc, rec)
		}
	} else if e.hooks.OnAccepted != nil {
		e.hooks.OnAccepted(ctx, doc, rec)
	}
	e.dispatchOutboundWebhook(ctx, doc)

	return &InvoiceResult{Document: doc, Calculation: calc, Receipt: rec}, nil
}

// CreditNoteRequest issues a full or explicit-line partial Credit Note against an ACCEPTED invoice.
type CreditNoteRequest struct {
	TenantID           string           `json:"tenant_id,omitempty"`
	IdempotencyKey     string           `json:"idempotency_key,omitempty"`
	OriginalDocumentID string           `json:"original_document_id"`
	RefundReasonCode   string           `json:"refund_reason_code,omitempty"`
	TraderInvoiceNo    string           `json:"trader_invoice_no,omitempty"`
	Remark             string           `json:"remark,omitempty"`
	Lines              []tax.PriceInput `json:"lines,omitempty"` // omit for full credit note
}

// IssueCreditNote creates and submits a KRA Credit Note (rcptTyCd="R") linked to orgInvcNo.
func (e *Engine) IssueCreditNote(ctx context.Context, req CreditNoteRequest) (*InvoiceResult, error) {
	tid := e.tenantOrDefault(req.TenantID)
	if req.IdempotencyKey != "" {
		if existing, err := e.store.GetDocumentByIdempotencyKey(ctx, tid, req.IdempotencyKey); err == nil {
			var rec receipt.ReceiptData
			_ = json.Unmarshal(existing.ReceiptSnapshot, &rec)
			return &InvoiceResult{Document: existing, Receipt: &rec}, nil
		}
	}

	orig, err := e.store.GetDocument(ctx, tid, req.OriginalDocumentID)
	if err != nil {
		return nil, ErrOriginalNotAccepted
	}
	if orig.DocumentType != store.DocSale || orig.Status != store.StatusAccepted {
		return nil, ErrOriginalNotAccepted
	}

	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	reasonCode, err := tax.NormalizeRefundReason(req.RefundReasonCode)
	if err != nil {
		return nil, err
	}

	// Calculate remaining creditable balance across prior accepted credit notes
	allDocs, err := e.store.ListDocuments(ctx, store.Filter{TenantID: tid, DocumentType: store.DocCreditNote})
	if err != nil {
		return nil, err
	}
	var alreadyCredited int64
	for _, d := range allDocs {
		if d.OriginalDocumentID == orig.ID && d.Status == store.StatusAccepted {
			alreadyCredited += d.TotalCents
		}
	}

	lines := req.Lines
	if len(lines) == 0 {
		// Full credit: reconstruct lines from original canonical snapshot
		var origCalc tax.InvoiceCalculation
		if err := json.Unmarshal(orig.CanonicalSnapshot, &origCalc); err != nil {
			return nil, fmt.Errorf("decode original snapshot: %w", err)
		}
		for _, l := range origCalc.Lines {
			lines = append(lines, tax.PriceInput{
				ItemCode:           l.ItemCode,
				ClassificationCode: l.ClassificationCode,
				Description:        l.Description,
				PackageUnit:        l.PackageUnit,
				QuantityUnit:       l.QuantityUnit,
				UnitPriceCents:     l.TaxableCents,
				QuantityMilli:      l.QuantityMilli,
				TaxType:            l.TaxType,
				PriceMode:          tax.PriceExclusive,
			})
			// Use 1 unit with TaxableCents if qty != 1000 so line totals match exactly
			if l.QuantityMilli != 1000 {
				lines[len(lines)-1].UnitPriceCents = l.TaxableCents
				lines[len(lines)-1].QuantityMilli = 1000
			}
		}
	}

	calc, err := e.policy.CalculateInvoice(tax.InvoiceInput{Lines: lines})
	if err != nil {
		return nil, err
	}
	if alreadyCredited+calc.TotalAmountCents > orig.TotalCents {
		return nil, fmt.Errorf("%w: remaining=%d requested=%d", ErrCreditExceedsBalance, orig.TotalCents-alreadyCredited, calc.TotalAmountCents)
	}

	invcNo, err := e.store.NextInvoiceNumber(ctx, tid, seller.TIN, seller.BranchID, seller.DeviceSerial)
	if err != nil {
		return nil, err
	}
	trdNo := strings.TrimSpace(req.TraderInvoiceNo)
	if trdNo == "" {
		trdNo = fmt.Sprintf("CN-%s-%05d", money.FormatKRADate(e.now()), invcNo)
	}

	var origRec receipt.ReceiptData
	_ = json.Unmarshal(orig.ReceiptSnapshot, &origRec)

	now := e.now().UTC()
	oscuReq := buildOSCUSaleRequest(seller, invcNo, orig.InvoiceNumber, trdNo, tax.ReceiptCreditNote, tax.PaymentCash, string(reasonCode), origRec.Buyer, calc, now, req.Remark)
	reqBytes, _ := json.Marshal(oscuReq)
	sum := sha256.Sum256(reqBytes)
	canonBytes, _ := json.Marshal(calc)

	docID, err := randID("cn")
	if err != nil {
		return nil, err
	}
	doc := &store.FiscalDocument{
		ID:                  docID,
		TenantID:            tid,
		IdempotencyKey:      req.IdempotencyKey,
		DocumentType:        store.DocCreditNote,
		Status:              store.StatusPrepared,
		TIN:                 seller.TIN,
		BranchID:            seller.BranchID,
		DeviceSerial:        seller.DeviceSerial,
		InvoiceNumber:       invcNo,
		OriginalInvoiceNo:   orig.InvoiceNumber,
		OriginalDocumentID:  orig.ID,
		TraderInvoiceNumber: trdNo,
		Currency:            orig.Currency,
		TotalTaxableCents:   calc.TotalTaxableCents,
		TotalTaxCents:       calc.TotalTaxCents,
		TotalCents:          calc.TotalAmountCents,
		RequestHash:         hex.EncodeToString(sum[:]),
		CanonicalSnapshot:   canonBytes,
		RequestSnapshot:     reqBytes,
		CreatedAt:           now,
		UpdatedAt:           now,
	}

	rec := buildReceiptData(receipt.KindCreditNote, seller, origRec.Buyer, trdNo, orig.TraderInvoiceNumber, "", "", "", orig.Currency, "01", req.Remark, calc, nil, oscu.EvidenceNone, now)
	recBytes, _ := json.Marshal(rec)
	doc.ReceiptSnapshot = recBytes
	if err := e.store.SaveDocument(ctx, doc); err != nil {
		return nil, err
	}

	return e.submitAndFinalize(ctx, doc, oscuReq, seller, &rec, calc)
}

// RetryDocument resubmits a definitely REJECTED document using its frozen invoice number and payload.
// Refuses RECONCILIATION_REQUIRED with ErrBlindRetry.
func (e *Engine) RetryDocument(ctx context.Context, tenantID, docID string) (*InvoiceResult, error) {
	tid := e.tenantOrDefault(tenantID)
	doc, err := e.store.GetDocument(ctx, tid, docID)
	if err != nil {
		return nil, err
	}
	if doc.Status == store.StatusReconciliationRequired || doc.Status == store.StatusManualReview {
		return nil, ErrBlindRetry
	}
	if doc.Status != store.StatusRejected {
		return nil, ErrNotRetryable
	}
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	var oscuReq oscu.SaveSaleRequest
	if err := json.Unmarshal(doc.RequestSnapshot, &oscuReq); err != nil {
		return nil, err
	}
	var calc tax.InvoiceCalculation
	_ = json.Unmarshal(doc.CanonicalSnapshot, &calc)
	var rec receipt.ReceiptData
	_ = json.Unmarshal(doc.ReceiptSnapshot, &rec)

	return e.submitAndFinalize(ctx, doc, &oscuReq, seller, &rec, &calc)
}

// ReconcileDecision records an explicit operator resolution for an uncertain outcome.
type ReconcileDecision struct {
	TenantID   string             `json:"tenant_id,omitempty"`
	DocumentID string             `json:"document_id"`
	Decision   string             `json:"decision"` // NOT_SUBMITTED, OPERATOR_ACCEPTED, REJECTED, UNRESOLVED
	Reason     string             `json:"reason"`
	ActorID    string             `json:"actor_id,omitempty"`
	Evidence   *store.SCUEvidence `json:"evidence,omitempty"`
}

// ReconcileDocument resolves a RECONCILIATION_REQUIRED document safely.
func (e *Engine) ReconcileDocument(ctx context.Context, dec ReconcileDecision) (*store.FiscalDocument, error) {
	tid := e.tenantOrDefault(dec.TenantID)
	if strings.TrimSpace(dec.Reason) == "" {
		return nil, errors.New("reconciliation reason is required")
	}
	doc, err := e.store.GetDocument(ctx, tid, dec.DocumentID)
	if err != nil {
		return nil, err
	}
	switch strings.ToUpper(strings.TrimSpace(dec.Decision)) {
	case "NOT_SUBMITTED":
		doc.Status = store.StatusRejected
		doc.ReconcileRequired = false
		doc.ReconcileReason = dec.Reason
	case "REJECTED":
		doc.Status = store.StatusRejected
		doc.ReconcileRequired = false
		doc.ReconcileReason = dec.Reason
	case "OPERATOR_ACCEPTED":
		if dec.Evidence == nil || strings.TrimSpace(dec.Evidence.ReceiptSignature) == "" || strings.TrimSpace(dec.Evidence.InternalData) == "" {
			return nil, errors.New("OPERATOR_ACCEPTED requires complete SCU evidence")
		}
		doc.Evidence = *dec.Evidence
		doc.Evidence.Source = oscu.EvidenceOperator
		doc.EvidenceComplete = true
		doc.Status = store.StatusAccepted
		doc.ReconcileRequired = false
		doc.ReconcileReason = dec.Reason
		now := e.now().UTC()
		doc.AcceptedAt = &now
	case "UNRESOLVED":
		doc.Status = store.StatusManualReview
		doc.ReconcileRequired = true
		doc.ReconcileReason = dec.Reason
	default:
		return nil, fmt.Errorf("unknown reconciliation decision %q", dec.Decision)
	}
	doc.UpdatedAt = e.now().UTC()
	if err := e.store.SaveDocument(ctx, doc); err != nil {
		return nil, err
	}
	_, _ = e.audit.Record(ctx, audit.Event{
		TenantID: tid, ActorID: dec.ActorID, Action: "fiscal.reconcile",
		ResourceType: "fiscal_document", ResourceID: doc.ID,
		Details: map[string]any{"decision": dec.Decision, "reason": dec.Reason, "status": doc.Status},
	})
	return doc, nil
}

// RenderReceipt renders a stored document in the requested format:
// "json", "pdf", "html", "thermal80", "thermal58", "escpos80", "escpos58".
func (e *Engine) RenderReceipt(ctx context.Context, tenantID, docID, format string) ([]byte, string, error) {
	tid := e.tenantOrDefault(tenantID)
	doc, err := e.store.GetDocument(ctx, tid, docID)
	if err != nil {
		return nil, "", err
	}
	var rec receipt.ReceiptData
	if err := json.Unmarshal(doc.ReceiptSnapshot, &rec); err != nil {
		return nil, "", err
	}
	rec.NormalizeTruthfulness()

	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "json":
		b, err := json.MarshalIndent(rec, "", "  ")
		return b, "application/json", err
	case "pdf":
		b, err := receipt.RenderPDF(rec)
		return b, "application/pdf", err
	case "html":
		h, err := receipt.RenderHTML(rec)
		return []byte(h), "text/html; charset=utf-8", err
	case "thermal", "thermal80":
		t, err := receipt.RenderThermalText(rec, 48)
		return []byte(t), "text/plain; charset=utf-8", err
	case "thermal58":
		t, err := receipt.RenderThermalText(rec, 32)
		return []byte(t), "text/plain; charset=utf-8", err
	case "escpos", "escpos80":
		b, err := receipt.RenderESCPOS(rec, 48)
		return b, "application/octet-stream", err
	case "escpos58":
		b, err := receipt.RenderESCPOS(rec, 32)
		return b, "application/octet-stream", err
	default:
		return nil, "", fmt.Errorf("unsupported receipt format %q (use json, pdf, html, thermal80, thermal58, escpos80, escpos58)", format)
	}
}

// VATReturnReport summarizes iTax VAT3 figures for a tenant over a time range.
type VATReturnReport struct {
	TenantID               string `json:"tenant_id"`
	SaleCount              int    `json:"sale_count"`
	CreditNoteCount        int    `json:"credit_note_count"`
	PurchaseCount          int    `json:"purchase_count"`
	OutputStandardTaxable  int64  `json:"output_standard_taxable_cents"`
	OutputStandardVAT      int64  `json:"output_standard_vat_cents"`
	OutputZeroRated        int64  `json:"output_zero_rated_cents"`
	OutputExempt           int64  `json:"output_exempt_cents"`
	OutputNonVAT           int64  `json:"output_non_vat_cents"`
	OutputReducedTaxable   int64  `json:"output_reduced_taxable_cents"`
	OutputReducedVAT       int64  `json:"output_reduced_vat_cents"`
	TotalOutputVAT         int64  `json:"total_output_vat_cents"`
	InputTaxable           int64  `json:"input_taxable_cents"`
	TotalInputVAT          int64  `json:"total_input_vat_cents"`
	NetVATPayable          int64  `json:"net_vat_payable_cents"`
	CreditCarriedForward   int64  `json:"credit_carried_forward_cents"`
}

// VATReturnSummary computes iTax VAT3 output VAT (sales minus credit notes) and input VAT (purchases).
func (e *Engine) VATReturnSummary(ctx context.Context, tenantID string, from, to *time.Time) (*VATReturnReport, error) {
	tid := e.tenantOrDefault(tenantID)
	docs, err := e.store.ListDocuments(ctx, store.Filter{TenantID: tid, Status: store.StatusAccepted, From: from, To: to})
	if err != nil {
		return nil, err
	}
	purchases, err := e.store.ListPurchases(ctx, store.Filter{TenantID: tid, From: from, To: to})
	if err != nil {
		return nil, err
	}

	rep := &VATReturnReport{TenantID: tid, PurchaseCount: len(purchases)}
	for _, d := range docs {
		var calc tax.InvoiceCalculation
		if len(d.CanonicalSnapshot) > 0 {
			_ = json.Unmarshal(d.CanonicalSnapshot, &calc)
		}
		sign := int64(1)
		if d.DocumentType == store.DocCreditNote {
			sign = -1
			rep.CreditNoteCount++
		} else {
			rep.SaleCount++
		}
		rep.OutputStandardTaxable += sign * calc.BucketB.TaxableCents
		rep.OutputStandardVAT += sign * calc.BucketB.TaxCents
		rep.OutputZeroRated += sign * calc.BucketC.TaxableCents
		rep.OutputExempt += sign * calc.BucketA.TaxableCents
		rep.OutputNonVAT += sign * calc.BucketD.TaxableCents
		rep.OutputReducedTaxable += sign * calc.BucketE.TaxableCents
		rep.OutputReducedVAT += sign * calc.BucketE.TaxCents
	}
	rep.TotalOutputVAT = rep.OutputStandardVAT + rep.OutputReducedVAT

	for _, p := range purchases {
		rep.InputTaxable += p.TaxableCents
		rep.TotalInputVAT += p.TaxCents
	}
	net := rep.TotalOutputVAT - rep.TotalInputVAT
	if net >= 0 {
		rep.NetVATPayable = net
	} else {
		rep.CreditCarriedForward = -net
	}
	return rep, nil
}

// ProcessInboundCallback verifies HMAC-SHA256 signature (fail-closed unless AllowUnauthenticatedInbound),
// deduplicates replay events, and records an audit entry.
func (e *Engine) ProcessInboundCallback(ctx context.Context, tenantID string, body []byte, signatureHeader string) error {
	tid := e.tenantOrDefault(tenantID)
	secret := strings.TrimSpace(e.webhooks.InboundSecret)
	if secret == "" && !e.webhooks.AllowUnauthenticatedInbound {
		return ErrWebhookNotConfigured
	}
	if secret != "" {
		if !verifyHMACSHA256(body, secret, signatureHeader) {
			return ErrInvalidWebhookSig
		}
	}
	sum := sha256.Sum256(body)
	evKey := hex.EncodeToString(sum[:16])
	if has, err := e.store.HasWebhookEvent(ctx, "kra_oscu", evKey); err == nil && has {
		return nil // idempotent replay
	}
	_ = e.store.SaveWebhookEvent(ctx, &store.WebhookRecord{
		ID: evKey, Provider: "kra_oscu", EventKey: evKey, TenantID: tid, ReceivedAt: e.now().UTC(),
	})
	_, _ = e.audit.Record(ctx, audit.Event{
		TenantID: tid, ActorID: "kra_webhook", Action: "webhook.oscu_callback",
		ResourceType: "webhook", ResourceID: evKey,
		Details: map[string]any{"bytes": len(body)},
	})
	return nil
}

func verifyHMACSHA256(body []byte, secret, header string) bool {
	sig := strings.TrimSpace(strings.TrimPrefix(header, "sha256="))
	if sig == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(strings.ToLower(sig)), []byte(expected))
}

func (e *Engine) dispatchOutboundWebhook(ctx context.Context, doc *store.FiscalDocument) {
	if strings.TrimSpace(e.webhooks.OutboundURL) == "" {
		return
	}
	payload, err := json.Marshal(map[string]any{
		"event":        "fiscal.accepted",
		"tenant_id":    doc.TenantID,
		"document_id":  doc.ID,
		"invoice_no":   doc.InvoiceNumber,
		"status":       doc.Status,
		"total_cents":  doc.TotalCents,
		"evidence":     doc.Evidence,
		"timestamp":    e.now().UTC(),
	})
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.webhooks.OutboundURL, bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if e.webhooks.OutboundSecret != "" {
		mac := hmac.New(sha256.New, []byte(e.webhooks.OutboundSecret))
		mac.Write(payload)
		req.Header.Set("X-KTC-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := e.httpClient.Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
}

// ---------------------------------------------------------------------------
// Remaining OSCU v2.0 Master, Purchase & Stock Operations
// ---------------------------------------------------------------------------

func (e *Engine) RegisterItem(ctx context.Context, tenantID string, req oscu.SaveItemRequest) (*oscu.BaseResponse, error) {
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN = seller.TIN
	req.BranchID = seller.BranchID
	if req.OriginNation == "" {
		req.OriginNation = "KE"
	}
	if req.PackageUnit == "" {
		req.PackageUnit = "NT"
	}
	if req.QuantityUnit == "" {
		req.QuantityUnit = "U"
	}
	if req.ItemTypeCode == "" {
		req.ItemTypeCode = "2"
	}
	if req.InsuranceApplYn == "" {
		req.InsuranceApplYn = "N"
	}
	if req.UseYn == "" {
		req.UseYn = "Y"
	}
	if req.RegrID == "" {
		req.RegrID, req.RegrName, req.ModrID, req.ModrName = "system", "system", "system", "system"
	}
	resp, err := e.oscu.SaveItem(ctx, &req)
	if err != nil {
		return nil, err
	}
	_ = e.store.SaveItem(ctx, &store.CatalogItem{
		TenantID: tid, ItemCode: req.ItemCode, ItemClassCode: req.ItemClassCode,
		ItemTypeCode: req.ItemTypeCode, ItemName: req.ItemName, OriginNation: req.OriginNation,
		PackageUnit: req.PackageUnit, QuantityUnit: req.QuantityUnit, TaxType: req.TaxType,
		DefaultPriceCents: int64(req.DefaultPrice), UpdatedAt: e.now().UTC(),
	})
	return resp, nil
}


func (e *Engine) RecordPurchase(ctx context.Context, tenantID string, req oscu.InsertPurchaseRequest) (*oscu.BaseResponse, error) {
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN = seller.TIN
	req.BranchID = seller.BranchID
	if req.RegrID == "" {
		req.RegrID, req.RegrName, req.ModrID, req.ModrName = "system", "system", "system", "system"
	}
	resp, err := e.oscu.InsertTrnsPurchase(ctx, &req)
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(req)
	id, _ := randID("pur")
	_ = e.store.SavePurchase(ctx, &store.PurchaseRecord{
		ID: id, TenantID: tid, SupplierTIN: req.SupplierTIN, SupplierName: req.SupplierName,
		InvoiceNo: req.InvoiceNo, SupplierInvcNo: req.SupplierInvcNo, PurchaseDate: req.PurchaseDate,
		TaxableCents: int64(req.TotalTaxable), TaxCents: int64(req.TotalTax), TotalCents: int64(req.TotalAmount),
		Payload: raw, CreatedAt: e.now().UTC(),
	})
	return resp, nil
}


func (e *Engine) RecordStockIO(ctx context.Context, tenantID string, req oscu.InsertStockIORequest) (*oscu.BaseResponse, error) {
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN = seller.TIN
	req.BranchID = seller.BranchID
	if req.RegrID == "" {
		req.RegrID, req.RegrName, req.ModrID, req.ModrName = "system", "system", "system", "system"
	}
	resp, err := e.oscu.InsertStockIO(ctx, &req)
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(req)
	id, _ := randID("stk")
	_ = e.store.SaveStockMovement(ctx, &store.StockMovement{
		ID: id, TenantID: tid, SARNo: req.SARNo, SARType: req.SARType,
		OccurredDate: req.OccurredDate, TotalCents: int64(req.TotalAmount),
		Payload: raw, CreatedAt: e.now().UTC(),
	})
	return resp, nil
}


func (e *Engine) lastReq(ctx context.Context, tenantID, lastReqDt string) (*oscu.LastReqRequest, error) {
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	if strings.TrimSpace(lastReqDt) == "" {
		lastReqDt = "20260101000000"
	}
	return &oscu.LastReqRequest{TIN: seller.TIN, BranchID: seller.BranchID, LastReqDt: lastReqDt}, nil
}

func (e *Engine) SyncCodes(ctx context.Context, tenantID, lastReqDt string) (*oscu.CodeListResponse, error) {
	req, err := e.lastReq(ctx, tenantID, lastReqDt)
	if err != nil {
		return nil, err
	}
	return e.oscu.SelectCodeList(ctx, req)
}

func (e *Engine) SyncItemClasses(ctx context.Context, tenantID, lastReqDt string) (*oscu.ItemClassListResponse, error) {
	req, err := e.lastReq(ctx, tenantID, lastReqDt)
	if err != nil {
		return nil, err
	}
	return e.oscu.SelectItemClsList(ctx, req)
}

func (e *Engine) ListBranches(ctx context.Context, tenantID, lastReqDt string) (*oscu.BranchListResponse, error) {
	req, err := e.lastReq(ctx, tenantID, lastReqDt)
	if err != nil {
		return nil, err
	}
	return e.oscu.SelectBhfList(ctx, req)
}

func (e *Engine) ListNotices(ctx context.Context, tenantID, lastReqDt string) (*oscu.NoticeListResponse, error) {
	req, err := e.lastReq(ctx, tenantID, lastReqDt)
	if err != nil {
		return nil, err
	}
	return e.oscu.SelectNoticeList(ctx, req)
}

func (e *Engine) VerifyCustomerPIN(ctx context.Context, tenantID, customerPIN string) (*oscu.CustomerLookupResponse, error) {
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	return e.oscu.SelectCustomer(ctx, &oscu.CustomerLookupRequest{TIN: seller.TIN, BranchID: seller.BranchID, CustomerPIN: customerPIN})
}

func (e *Engine) SaveBranchCustomer(ctx context.Context, tenantID string, req oscu.SaveBranchCustomerRequest) (*oscu.BaseResponse, error) {
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN, req.BranchID = seller.TIN, seller.BranchID
	return e.oscu.SaveBhfCustomer(ctx, &req)
}

func (e *Engine) SaveBranchUser(ctx context.Context, tenantID string, req oscu.SaveBranchUserRequest) (*oscu.BaseResponse, error) {
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN, req.BranchID = seller.TIN, seller.BranchID
	return e.oscu.SaveBhfUser(ctx, &req)
}

func (e *Engine) SaveBranchInsurance(ctx context.Context, tenantID string, req oscu.SaveBranchInsuranceRequest) (*oscu.BaseResponse, error) {
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN, req.BranchID = seller.TIN, seller.BranchID
	return e.oscu.SaveBhfInsurance(ctx, &req)
}

func (e *Engine) ListItems(ctx context.Context, tenantID, lastReqDt string) (*oscu.ItemListResponse, error) {
	req, err := e.lastReq(ctx, tenantID, lastReqDt)
	if err != nil {
		return nil, err
	}
	return e.oscu.SelectItemList(ctx, req)
}

func (e *Engine) SaveItemComposition(ctx context.Context, tenantID string, req oscu.SaveItemCompositionRequest) (*oscu.BaseResponse, error) {
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN, req.BranchID = seller.TIN, seller.BranchID
	return e.oscu.SaveItemComposition(ctx, &req)
}

func (e *Engine) ListImportItems(ctx context.Context, tenantID, lastReqDt string) (*oscu.ImportItemListResponse, error) {
	req, err := e.lastReq(ctx, tenantID, lastReqDt)
	if err != nil {
		return nil, err
	}
	return e.oscu.SelectImportItemList(ctx, req)
}

func (e *Engine) UpdateImportItem(ctx context.Context, tenantID string, req oscu.UpdateImportItemRequest) (*oscu.BaseResponse, error) {
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN, req.BranchID = seller.TIN, seller.BranchID
	return e.oscu.UpdateImportItem(ctx, &req)
}

func (e *Engine) FetchSalesList(ctx context.Context, tenantID, lastReqDt string) (*oscu.SalesListResponse, error) {
	req, err := e.lastReq(ctx, tenantID, lastReqDt)
	if err != nil {
		return nil, err
	}
	return e.oscu.SelectTrnsSalesList(ctx, req)
}

func (e *Engine) QuerySaleRecovery(ctx context.Context, invoiceNumber int64) (*oscu.QuerySaleResponse, error) {
	return e.oscu.QuerySaleRecovery(ctx, invoiceNumber)
}

func (e *Engine) FetchSupplierPurchases(ctx context.Context, tenantID, lastReqDt string) (*oscu.PurchaseSalesListResponse, error) {
	req, err := e.lastReq(ctx, tenantID, lastReqDt)
	if err != nil {
		return nil, err
	}
	return e.oscu.SelectTrnsPurchaseSalesList(ctx, req)
}

func (e *Engine) ListStockMovements(ctx context.Context, tenantID, lastReqDt string) (*oscu.StockMoveListResponse, error) {
	req, err := e.lastReq(ctx, tenantID, lastReqDt)
	if err != nil {
		return nil, err
	}
	return e.oscu.SelectStockMoveList(ctx, req)
}

func (e *Engine) SyncStockMaster(ctx context.Context, tenantID string, req oscu.SaveStockMasterRequest) (*oscu.BaseResponse, error) {
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN, req.BranchID = seller.TIN, seller.BranchID
	return e.oscu.SaveStockMaster(ctx, &req)
}

// ---------------------------------------------------------------------------
// Mapping Helpers
// ---------------------------------------------------------------------------

func buildOSCUSaleRequest(
	seller *store.SellerConfig,
	invcNo, orgInvcNo int64,
	trdNo string,
	rcptType tax.ReceiptType,
	pmtType tax.PaymentType,
	rfdReason string,
	buyer receipt.PartyInfo,
	calc *tax.InvoiceCalculation,
	now time.Time,
	remark string,
) *oscu.SaveSaleRequest {
	req := &oscu.SaveSaleRequest{
		TIN:                   seller.TIN,
		BranchID:              seller.BranchID,
		DeviceSerial:          seller.DeviceSerial,
		InvoiceNumber:         invcNo,
		OriginalInvoiceNumber: orgInvcNo,
		TraderInvoiceNumber:   trdNo,
		CustomerPIN:           buyer.PIN,
		CustomerName:          buyer.LegalName,
		SalesType:             string(tax.SalesNormal),
		ReceiptType:           string(rcptType),
		PaymentType:           string(pmtType),
		SalesStatus:           string(tax.SalesStatusApproved),
		ConfirmedAt:           money.FormatKRADateTime(now),
		SalesDate:             money.FormatKRADate(now),
		StockReleaseDate:      money.FormatKRADateTime(now),
		RefundReasonCode:      rfdReason,
		TotalItemCount:        len(calc.Lines),
		TaxableA:              money.Money(calc.BucketA.TaxableCents),
		TaxableB:              money.Money(calc.BucketB.TaxableCents),
		TaxableC:              money.Money(calc.BucketC.TaxableCents),
		TaxableD:              money.Money(calc.BucketD.TaxableCents),
		TaxableE:              money.Money(calc.BucketE.TaxableCents),
		TaxRateA:              calc.BucketA.RatePercent,
		TaxRateB:              calc.BucketB.RatePercent,
		TaxRateC:              calc.BucketC.RatePercent,
		TaxRateD:              calc.BucketD.RatePercent,
		TaxRateE:              calc.BucketE.RatePercent,
		TaxAmountA:            money.Money(calc.BucketA.TaxCents),
		TaxAmountB:            money.Money(calc.BucketB.TaxCents),
		TaxAmountC:            money.Money(calc.BucketC.TaxCents),
		TaxAmountD:            money.Money(calc.BucketD.TaxCents),
		TaxAmountE:            money.Money(calc.BucketE.TaxCents),
		TotalTaxable:          money.Money(calc.TotalTaxableCents),
		TotalTax:              money.Money(calc.TotalTaxCents),
		TotalAmount:           money.Money(calc.TotalAmountCents),
		PurchaserAcceptYn:     "Y",
		Remark:                remark,
		RegrID:                "system",
		RegrName:              "system",
		ModrID:                "system",
		ModrName:              "system",
		Receipt: &oscu.SaleReceiptMeta{
			CustomerPIN:    buyer.PIN,
			CustomerMobile: buyer.Phone,
			TradeName:      seller.TradingName,
			Address:        seller.Address,
			TopMessage:     "Thank you for your business",
			BottomMessage:  "Powered by Kenya Tax Compliance",
			PurchaserAcpt:  "Y",
		},
	}
	for i, l := range calc.Lines {
		itemCode := l.ItemCode
		if itemCode == "" {
			itemCode = fmt.Sprintf("ITEM-%03d", i+1)
		}
		clsCode := l.ClassificationCode
		if clsCode == "" {
			clsCode = "43231500"
		}
		name := l.Description
		if name == "" {
			name = itemCode
		}
		unitPrice := money.MulDivHalfUp(l.TaxableCents, 1000, l.QuantityMilli)
		req.ItemList = append(req.ItemList, oscu.SaleItem{
			ItemSeq:        i + 1,
			ItemCode:       itemCode,
			ItemClassCode:  clsCode,
			ItemName:       name,
			PackageUnit:    l.PackageUnit,
			PackageQty:     money.QtyFromInt(1),
			QuantityUnit:   l.QuantityUnit,
			Quantity:       money.Qty(l.QuantityMilli),
			UnitPrice:      money.Money(unitPrice),
			SupplyAmount:   money.Money(l.TaxableCents),
			DiscountAmount: money.Money(l.DiscountCents),
			TaxCategory:    string(l.TaxType),
			TaxableAmount:  money.Money(l.TaxableCents),
			TaxAmount:      money.Money(l.TaxCents),
			TotalAmount:    money.Money(l.TaxableCents + l.TaxCents),
		})
	}
	if calc.TotalTourismLevyCents > 0 {
		req.ItemList = append(req.ItemList, oscu.SaleItem{
			ItemSeq:       len(req.ItemList) + 1,
			ItemCode:      "CTDL-2PCT",
			ItemClassCode: "90111500",
			ItemName:      "Catering & Tourism Development Levy (2%)",
			PackageUnit:   "NT",
			PackageQty:    money.QtyFromInt(1),
			QuantityUnit:  "U",
			Quantity:      money.QtyFromInt(1),
			UnitPrice:     money.Money(calc.TotalTourismLevyCents),
			SupplyAmount:  money.Money(calc.TotalTourismLevyCents),
			TaxCategory:   "D",
			TaxableAmount: money.Money(calc.TotalTourismLevyCents),
			TaxAmount:     0,
			TotalAmount:   money.Money(calc.TotalTourismLevyCents),
		})
		req.TaxableD += money.Money(calc.TotalTourismLevyCents)
		req.TotalTaxable += money.Money(calc.TotalTourismLevyCents)
		req.TotalItemCount = len(req.ItemList)
	}
	return req
}

func buildReceiptData(
	kind receipt.DocumentKind,
	seller *store.SellerConfig,
	buyer receipt.PartyInfo,
	invcNo, origInvcNo, terms, dueDate, poNo, currency, pmtMethod, remark string,
	calc *tax.InvoiceCalculation,
	scu *receipt.SCUInfo,
	src oscu.EvidenceSource,
	now time.Time,
) receipt.ReceiptData {
	invDate := now.In(money.EATLocation()).Format("02/01/2006")
	if terms == "" {
		terms = "Due on Receipt"
	}
	if dueDate == "" {
		dueDate = invDate
	}
	lines := make([]receipt.ReceiptLine, 0, len(calc.Lines))
	for i, l := range calc.Lines {
		lines = append(lines, receipt.ReceiptLine{
			Seq:            i + 1,
			ItemCode:       l.ItemCode,
			Description:    l.Description,
			QtyDisplay:     money.Qty(l.QuantityMilli).DisplayCompact(),
			Unit:           l.QuantityUnit,
			RateCents:      l.UnitPriceCents,
			DiscountCents:  l.DiscountCents,
			TaxableCents:   l.TaxableCents,
			TaxCode:        string(l.TaxType),
			TaxRatePercent: l.TaxRatePercent,
			TaxCents:       l.TaxCents,
			AmountCents:    l.TotalCents,
		})
	}
	d := receipt.ReceiptData{
		Kind:           kind,
		EvidenceSource: src,
		Seller: receipt.PartyInfo{
			LegalName:   seller.LegalName,
			TradingName: seller.TradingName,
			Address:     seller.Address,
			City:        seller.City,
			PostalCode:  seller.PostalCode,
			Country:     seller.Country,
			PIN:         seller.TIN,
			BranchID:    seller.BranchID,
			Phone:       seller.Phone,
			Email:       seller.Email,
		},
		Buyer: buyer,
		Metadata: receipt.ReceiptMetadata{
			InvoiceNumber:     invcNo,
			OriginalInvoiceNo: origInvcNo,
			InvoiceDate:       invDate,
			Terms:             terms,
			DueDate:           dueDate,
			PONumber:          poNo,
			Currency:          currency,
			PaymentMethod:     pmtMethod,
			Remark:            remark,
		},
		Lines:                lines,
		SubtotalTaxableCents: calc.TotalTaxableCents,
		TotalTaxCents:        calc.TotalTaxCents,
		TotalLeviesCents:     calc.TotalExciseCents + calc.TotalTourismLevyCents,
		TotalCents:           calc.TotalAmountCents,
		PaymentMadeCents:     calc.PaymentMadeCents,
		BalanceDueCents:      calc.BalanceDueCents,
		TaxSummary:           calc.TaxSummary,
		SCU:                  scu,
	}
	d.NormalizeTruthfulness()
	return d
}

func extractEvidence(seller *store.SellerConfig, invcNo int64, resp *oscu.SaveSaleResponse, src oscu.EvidenceSource, env oscu.Environment) (store.SCUEvidence, bool) {
	cuNo := resp.Data.SDCID
	if cuNo == "" {
		cuNo = seller.SDCID
	}
	if cuNo == "" {
		cuNo = "KRACU0400000391"
	}
	cuInv := fmt.Sprintf("%s / %d", cuNo, invcNo)
	qrURL := resp.Data.QRCodeURL
	if qrURL == "" && resp.Data.ReceiptSignature != "" {
		qrURL = oscu.BuildVerificationURL(env, seller.TIN, seller.BranchID, resp.Data.ReceiptSignature)
	}
	ev := store.SCUEvidence{
		Source:               src,
		ControlUnitNumber:    cuNo,
		ControlUnitInvoiceNo: cuInv,
		ReceiptNumber:        resp.Data.ReceiptNumber,
		TotalReceiptNumber:   resp.Data.TotalReceiptNo,
		InternalData:         resp.Data.InternalData,
		ReceiptSignature:     resp.Data.ReceiptSignature,
		SCUDateTime:          resp.Data.SCUDateTime,
		VerificationURL:      qrURL,
		ResultCode:           resp.ResultCode,
		ResultMessage:        resp.ResultMsg,
	}
	complete := strings.TrimSpace(ev.InternalData) != "" &&
		strings.TrimSpace(ev.ReceiptSignature) != "" &&
		strings.TrimSpace(ev.SCUDateTime) != "" &&
		strings.TrimSpace(ev.VerificationURL) != ""
	return ev, complete
}

func randID(prefix string) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b[:]), nil
}
