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
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/audit"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/fuzzy"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/httpguard"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/money"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/receipt"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
)

var (
	ErrDisabled             = errors.New("fiscal engine is disabled")
	ErrNilEngine            = errors.New("fiscal engine is not initialized")
	ErrSellerNotConfigured  = errors.New("seller KRA PIN, branch, and device serial must be configured first")
	ErrBlindRetry           = errors.New("cannot blindly retry a document with an unknown outcome; reconcile first")
	ErrNotRetryable         = errors.New("only REJECTED documents can be retried")
	ErrOriginalNotAccepted  = errors.New("credit note requires an ACCEPTED original invoice")
	ErrCreditExceedsBalance = errors.New("credit note amount exceeds remaining uncredited balance")
	ErrInvalidWebhookSig    = errors.New("invalid KRA webhook HMAC signature")
	ErrWebhookNotConfigured = errors.New("webhook secret is not configured")
	ErrDeviceNotInitialized = errors.New("initialize the seller's OSCU device before submitting fiscal documents")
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
	OutboundURL                 string
	OutboundSecret              string
	OutboundTimeout             time.Duration
	InboundSecret               string
	AllowUnauthenticatedInbound bool
}

// Config configures the fiscal Engine.
type Config struct {
	Store         store.Store
	Audit         *audit.Logger
	OSCU          oscu.Transport
	Policy        *tax.Policy
	Hooks         Hooks
	Webhooks      WebhookConfig
	DefaultTenant string
	Now           func() time.Time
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
	fiscalMu      sync.Mutex
}

// New creates an Engine.
func New(cfg Config) (*Engine, error) {
	if store.IsNil(cfg.Store) {
		return nil, errors.New("store is required")
	}
	if cfg.Audit == nil {
		cfg.Audit = audit.NewLogger(cfg.Store)
	}
	if store.IsNil(cfg.OSCU) {
		cfg.OSCU = oscu.NewSimulator()
	}
	if cfg.Policy == nil {
		cfg.Policy = tax.DefaultPolicy()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	cfg.DefaultTenant = strings.TrimSpace(cfg.DefaultTenant)
	if cfg.DefaultTenant == "" {
		cfg.DefaultTenant = "default"
	}
	if err := store.ValidateTenantID(cfg.DefaultTenant); err != nil {
		return nil, err
	}
	cfg.Webhooks.OutboundURL = strings.TrimSpace(cfg.Webhooks.OutboundURL)
	if cfg.Webhooks.OutboundURL != "" {
		if strings.TrimSpace(cfg.Webhooks.OutboundSecret) == "" {
			return nil, errors.New("outbound webhook URL requires a signing secret")
		}
		u, err := httpguard.Endpoint(cfg.Webhooks.OutboundURL, cfg.OSCU.Environment() == oscu.EnvLocal)
		if err != nil {
			return nil, fmt.Errorf("invalid outbound webhook URL: %w", err)
		}
		cfg.Webhooks.OutboundURL = u.String()
	}
	timeout := cfg.Webhooks.OutboundTimeout
	if timeout <= 0 || timeout > 30*time.Second {
		timeout = 5 * time.Second
	}
	return &Engine{
		store:         cfg.Store,
		audit:         cfg.Audit,
		oscu:          cfg.OSCU,
		policy:        cfg.Policy,
		hooks:         cfg.Hooks,
		webhooks:      cfg.Webhooks,
		httpClient:    httpguard.Client(timeout, nil),
		defaultTenant: cfg.DefaultTenant,
		now:           cfg.Now,
	}, nil
}

// Policy returns the active tax policy. Safe on a nil Engine.
func (e *Engine) Policy() *tax.Policy {
	if e == nil {
		return nil
	}
	return e.policy
}

// OSCU returns the configured KRA OSCU transport. Safe on a nil Engine.
func (e *Engine) OSCU() oscu.Transport {
	if e == nil {
		return nil
	}
	return e.oscu
}

// ready guards every exported entry point against a nil/zero Engine and a
// nil context, both common host-application mistakes that would otherwise
// panic deep inside a store or transport call.
func (e *Engine) ready(ctx context.Context) (context.Context, error) {
	if e == nil || store.IsNil(e.store) || store.IsNil(e.oscu) {
		return ctx, ErrNilEngine
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return ctx, nil
}

func (e *Engine) tenantOrDefault(t string) string {
	if strings.TrimSpace(t) == "" {
		return e.defaultTenant
	}
	return strings.TrimSpace(t)
}

func (e *Engine) getSeller(ctx context.Context, tid string) (*store.SellerConfig, error) {
	seller, err := e.store.GetSeller(ctx, tid)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrSellerNotConfigured
	}
	return seller, err
}

// ConfigureSeller saves or updates a tenant's KRA taxpayer, branch, and device configuration.
func (e *Engine) ConfigureSeller(ctx context.Context, s store.SellerConfig) (*store.SellerConfig, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	s.TenantID = e.tenantOrDefault(s.TenantID)
	if err := store.ValidateTenantID(s.TenantID); err != nil {
		return nil, invalidRequest(err)
	}
	pin, err := money.NormalizeKRAPIN(s.TIN)
	if err != nil {
		return nil, invalidRequest(err)
	}
	s.TIN = pin
	s.BranchID = strings.TrimSpace(s.BranchID)
	if s.BranchID == "" {
		s.BranchID = "00"
	}
	s.DeviceSerial = strings.TrimSpace(s.DeviceSerial)
	if s.DeviceSerial == "" {
		return nil, invalidRequest(errors.New("device_serial is required"))
	}
	s.LegalName = strings.TrimSpace(s.LegalName)
	s.TradingName = strings.TrimSpace(s.TradingName)
	s.Address = strings.TrimSpace(s.Address)
	s.City = strings.TrimSpace(s.City)
	s.PostalCode = strings.TrimSpace(s.PostalCode)
	s.Phone = strings.TrimSpace(s.Phone)
	s.Email = strings.TrimSpace(s.Email)
	for field, value := range map[string]string{
		"legal_name": s.LegalName, "trading_name": s.TradingName, "address": s.Address,
		"city": s.City, "postal_code": s.PostalCode, "branch_name": s.BranchName,
		"country": s.Country, "phone": s.Phone, "email": s.Email,
	} {
		if len(value) > 255 {
			return nil, invalidRequest(fmt.Errorf("%s must be at most 255 bytes", field))
		}
	}
	if s.Phone != "" {
		phone, err := money.NormalizeKenyanPhone(s.Phone)
		if err != nil {
			return nil, invalidRequest(fmt.Errorf("phone: %w", err))
		}
		s.Phone = phone
	}
	if s.Email != "" && !strings.Contains(s.Email, "@") {
		return nil, invalidRequest(errors.New("email must contain @"))
	}
	if len(s.BranchID) > 16 || len(s.DeviceSerial) > 96 ||
		strings.ContainsAny(s.BranchID+s.DeviceSerial, "|\x00\r\n") {
		return nil, invalidRequest(errors.New("invalid OSCU branch or device serial"))
	}
	if strings.TrimSpace(s.LegalName) == "" {
		s.LegalName = s.TradingName
	}
	if strings.TrimSpace(s.LegalName) == "" {
		return nil, invalidRequest(errors.New("legal_name is required"))
	}
	if strings.TrimSpace(s.Country) == "" {
		s.Country = "Kenya"
	}
	s.Initialized = false
	s.SDCID, s.MRCNo, s.DeviceID = "", "", ""
	s.LastSaleInvcNo, s.LastSaleRcptNo, s.LastPchsInvcNo = 0, 0, 0
	previous, err := e.store.GetSeller(ctx, s.TenantID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if previous != nil && s.TIN == previous.TIN && s.BranchID == previous.BranchID && s.DeviceSerial == previous.DeviceSerial {
		s.Initialized = previous.Initialized
		s.SDCID, s.MRCNo, s.DeviceID = previous.SDCID, previous.MRCNo, previous.DeviceID
		s.LastSaleInvcNo, s.LastSaleRcptNo, s.LastPchsInvcNo = previous.LastSaleInvcNo, previous.LastSaleRcptNo, previous.LastPchsInvcNo
	}
	s.UpdatedAt = e.now().UTC()
	if err := e.store.SaveSeller(ctx, &s); err != nil {
		return nil, err
	}
	_, err = e.audit.Record(ctx, audit.Event{
		TenantID: s.TenantID, ActorID: "system", Action: "seller.configure",
		ResourceType: "seller", ResourceID: s.TenantID,
		Details: map[string]any{"branch_id": s.BranchID, "device_serial": s.DeviceSerial},
	})
	return &s, err
}

// ReadinessReport summarizes fiscal configuration and document counts for a tenant.
type ReadinessReport struct {
	TenantID               string              `json:"tenant_id"`
	Environment            oscu.Environment    `json:"environment"`
	EvidenceSource         oscu.EvidenceSource `json:"evidence_source"`
	TransportAvailable     bool                `json:"transport_available"`
	SellerConfigured       bool                `json:"seller_configured"`
	DeviceInitialized      bool                `json:"device_initialized"`
	Seller                 *store.SellerConfig `json:"seller,omitempty"`
	AcceptedCount          int                 `json:"accepted_count"`
	RejectedCount          int                 `json:"rejected_count"`
	ReconciliationRequired int                 `json:"reconciliation_required"`
}

// Readiness returns current operational readiness for tenantID.
func (e *Engine) Readiness(ctx context.Context, tenantID string) (*ReadinessReport, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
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
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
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
		case store.StatusPrepared, store.StatusSubmitting:
			if e.now().Sub(d.UpdatedAt) >= staleSubmissionAge {
				rep.ReconciliationRequired++
			}
		}
	}
	return rep, nil
}

// InitializeDevice calls KRA /selectInitOsdcInfo and updates stored seller/SCU metadata
// without ever persisting cmcKey.
func (e *Engine) InitializeDevice(ctx context.Context, tenantID string) (*oscu.InitOsdcResponse, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.getSeller(ctx, tid)
	if err != nil {
		return nil, err
	}
	resp, err := e.oscu.SelectInitOsdcInfo(ctx, &oscu.InitOsdcRequest{
		TIN:          seller.TIN,
		BranchID:     seller.BranchID,
		DeviceSerial: seller.DeviceSerial,
	})
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.ResultCode != oscu.ResultSuccess || strings.TrimSpace(resp.Data.Info.SDCID) == "" {
		return nil, errors.New("OSCU device initialization returned incomplete evidence")
	}
	if (resp.Data.Info.TIN != "" && strings.TrimSpace(resp.Data.Info.TIN) != seller.TIN) ||
		(resp.Data.Info.BranchID != "" && strings.TrimSpace(resp.Data.Info.BranchID) != seller.BranchID) {
		return nil, errors.New("OSCU device initialization returned a different taxpayer or branch")
	}
	seller.Initialized = true
	seller.SDCID = resp.Data.Info.SDCID
	seller.MRCNo = resp.Data.Info.MRCNo
	seller.DeviceID = resp.Data.Info.DeviceID
	if resp.Data.Info.BranchName != "" {
		seller.BranchName = resp.Data.Info.BranchName
	}
	seller.LastSaleInvcNo = max(seller.LastSaleInvcNo, resp.Data.Info.LastInvcNo, resp.Data.Info.LastSaleInvcNo)
	seller.LastSaleRcptNo = resp.Data.Info.LastSaleRcptNo
	seller.LastPchsInvcNo = resp.Data.Info.LastPchsInvcNo
	seller.UpdatedAt = e.now().UTC()
	if err := e.store.SaveSeller(ctx, seller); err != nil {
		return nil, err
	}
	_, err = e.audit.Record(ctx, audit.Event{
		TenantID: tid, ActorID: "system", Action: "device.initialize",
		ResourceType: "device", ResourceID: seller.DeviceSerial,
		Details: map[string]any{"sdc_id": seller.SDCID, "mrc_no": seller.MRCNo},
	})
	return resp, err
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
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(req.TenantID)
	req.TenantID = tid
	if err := validateInvoiceIdentifiers(tid, req.IdempotencyKey, req.TraderInvoiceNo); err != nil {
		return nil, invalidRequest(err)
	}
	fingerprint := ""
	if len(req.Lines) > 0 {
		var err error
		fingerprint, err = fiscalFingerprint(req.IdempotencyKey, req)
		if err != nil {
			return nil, err
		}
	}
	existing, err := findReplay(ctx, e.store, tid, req.IdempotencyKey, fingerprint, store.DocSale)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return replayResult(existing)
	}
	seller, err := e.sellerForSubmission(ctx, tid)
	if err != nil {
		return nil, err
	}

	pmtCode, err := tax.NormalizePaymentType(req.PaymentMethod)
	if err != nil {
		return nil, invalidRequest(err)
	}
	if req.Buyer.PIN != "" {
		normPin, err := money.NormalizeKRAPIN(req.Buyer.PIN)
		if err != nil {
			return nil, invalidRequest(fmt.Errorf("buyer PIN: %w", err))
		}
		req.Buyer.PIN = normPin
	}
	if strings.TrimSpace(req.Buyer.Phone) != "" {
		phone, err := money.NormalizeKenyanPhone(req.Buyer.Phone)
		if err != nil {
			return nil, invalidRequest(fmt.Errorf("buyer phone: %w", err))
		}
		req.Buyer.Phone = phone
	}

	calc, err := e.policy.CalculateInvoice(tax.InvoiceInput{
		Lines:            req.Lines,
		PaymentMadeCents: req.PaymentMadeCents,
	})
	if err != nil {
		return nil, invalidRequest(err)
	}
	if calc.TotalAmountCents <= 0 {
		return nil, invalidRequest(errors.New("invoice total must be positive"))
	}

	invcNo, err := store.AllocateInvoiceNumber(ctx, e.store, tid, seller.TIN, seller.BranchID, seller.DeviceSerial, seller.LastSaleInvcNo)
	if err != nil {
		return nil, err
	}
	trdNo := strings.TrimSpace(req.TraderInvoiceNo)
	if trdNo == "" {
		trdNo = fmt.Sprintf("INV-%s-%05d", money.FormatKRADate(e.now()), invcNo)
	}
	currency, err := money.NormalizeCurrencyCode(req.Currency)
	if err != nil {
		return nil, invalidRequest(fmt.Errorf("currency: %w", err))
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
		ID:                     docID,
		TenantID:               tid,
		IdempotencyKey:         req.IdempotencyKey,
		IdempotencyFingerprint: fingerprint,
		DocumentType:           store.DocSale,
		TIN:                    seller.TIN,
		BranchID:               seller.BranchID,
		DeviceSerial:           seller.DeviceSerial,
		InvoiceNumber:          invcNo,
		TraderInvoiceNumber:    trdNo,
		Currency:               currency,
		TotalTaxableCents:      calc.TotalTaxableCents,
		TotalTaxCents:          calc.TotalTaxCents,
		TotalCents:             calc.TotalAmountCents,
		PaymentMadeCents:       req.PaymentMadeCents,
		RequestHash:            reqHash,
		CanonicalSnapshot:      canonBytes,
		RequestSnapshot:        reqBytes,
		CreatedAt:              now,
		UpdatedAt:              now,
	}

	rec := buildReceiptData(receipt.KindTaxInvoice, seller, req.Buyer, trdNo, "", req.Terms, req.DueDate, req.PONumber, currency, string(pmtCode), req.Remark, calc, nil, oscu.EvidenceNone, now)
	recBytes, _ := json.Marshal(rec)
	doc.ReceiptSnapshot = recBytes

	existing, err = e.claimNewDocument(ctx, doc)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return replayResult(existing)
	}

	return e.submitAndFinalize(ctx, doc, oscuReq, seller, &rec, calc)
}

func (e *Engine) submitAndFinalize(ctx context.Context, doc *store.FiscalDocument, oscuReq *oscu.SaveSaleRequest, seller *store.SellerConfig, rec *receipt.ReceiptData, calc *tax.InvoiceCalculation) (*InvoiceResult, error) {
	claimed := *doc
	resp, err := e.oscu.SaveTrnsSalesOsdc(ctx, oscuReq)
	// A disconnected caller cannot cancel recording a provider outcome.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	var rejection *oscu.RejectionError
	doc.UpdatedAt = e.now().UTC()
	doc.LastErrorCode, doc.LastError = "", ""
	doc.ReconcileRequired = false
	switch {
	case errors.As(err, &rejection) && rejection != nil && oscu.DefiniteSaleRejection(rejection.Code):
		info := tax.LookupResultCode(rejection.Code)
		rejection = &oscu.RejectionError{
			Endpoint: oscu.PathSaveTrnsSalesOsdc, Code: rejection.Code, Message: info.Meaning, Info: info,
		}
		err = rejection
		doc.Status = store.StatusRejected
		doc.LastErrorCode, doc.LastError = rejection.Code, rejection.Message
	case err != nil || resp == nil || resp.ResultCode != oscu.ResultSuccess:
		doc.Status = store.StatusReconciliationRequired
		doc.ReconcileRequired = true
		doc.LastErrorCode, doc.LastError = "SUBMISSION_UNCONFIRMED", ErrSubmissionPending.Error()
		err = errors.Join(ErrSubmissionPending, err)
	default:
		// The typed response contains fiscal evidence and no communication key field.
		safeResponse := *resp
		safeResponse.ResultMsg = tax.LookupResultCode(oscu.ResultSuccess).Meaning
		doc.ResponseSnapshot, _ = json.Marshal(safeResponse)
		doc.Evidence, doc.EvidenceComplete = extractEvidence(seller, doc.InvoiceNumber, &safeResponse, e.oscu.EvidenceSource(), e.oscu.Environment())
		if doc.EvidenceComplete {
			doc.Status = store.StatusAccepted
			acceptedAt := doc.UpdatedAt
			doc.AcceptedAt = &acceptedAt
		} else {
			doc.Status = store.StatusReconciliationRequired
			doc.ReconcileRequired = true
			doc.LastErrorCode, doc.LastError = "INCOMPLETE_EVIDENCE", "OSCU returned incomplete control-unit evidence"
			err = fmt.Errorf("%w: %s", ErrSubmissionPending, doc.LastError)
		}
	}
	finalReceipt := *rec
	applyDocumentEvidence(&finalReceipt, doc)
	doc.ReceiptSnapshot, _ = json.Marshal(&finalReceipt)
	saveErr := e.withFiscalDocuments(persistCtx, doc.TenantID, func(docs store.FiscalDocuments) error {
		current, err := docs.GetDocument(persistCtx, doc.TenantID, doc.ID)
		if err != nil {
			return err
		}
		if current.Status != store.StatusSubmitting || current.AttemptCount != doc.AttemptCount {
			return errors.New("fiscal state changed during submission")
		}
		return docs.SaveDocument(persistCtx, doc)
	})
	if saveErr != nil {
		return &InvoiceResult{Document: &claimed, Calculation: calc, Receipt: rec},
			fmt.Errorf("%w: persist outcome: %w", ErrSubmissionPending, saveErr)
	}

	attemptErr := e.store.SaveAttempt(persistCtx, &store.FiscalAttempt{
		ID: fmt.Sprintf("%s_%d", doc.ID, doc.AttemptCount), TenantID: doc.TenantID, DocumentID: doc.ID,
		AttemptNumber: doc.AttemptCount, Outcome: string(doc.Status), ErrorCode: doc.LastErrorCode,
		ErrorMessage: doc.LastError, CreatedAt: doc.UpdatedAt,
	})
	action := "fiscal." + strings.ToLower(string(doc.Status))
	_, auditErr := e.audit.Record(persistCtx, audit.Event{
		TenantID: doc.TenantID, ActorID: "system", Action: action,
		ResourceType: "fiscal_document", ResourceID: doc.ID,
		Outcome: strings.ToLower(string(doc.Status)),
		Details: map[string]any{
			"invc_no":     doc.InvoiceNumber,
			"total_cents": doc.TotalCents,
			"code":        doc.LastErrorCode,
		},
	})
	var hookErr error
	switch doc.Status {
	case store.StatusAccepted:
		if doc.DocumentType == store.DocCreditNote {
			if e.hooks.OnCreditNoteAccepted != nil {
				hookErr = safeHook("OnCreditNoteAccepted", func() {
					e.hooks.OnCreditNoteAccepted(ctx, doc, &finalReceipt)
				})
			}
		} else if e.hooks.OnAccepted != nil {
			hookErr = safeHook("OnAccepted", func() {
				e.hooks.OnAccepted(ctx, doc, &finalReceipt)
			})
		}
		if webhookErr := e.dispatchOutboundWebhook(ctx, doc); webhookErr != nil {
			_, deliveryAuditErr := e.audit.Record(persistCtx, audit.Event{
				TenantID: doc.TenantID, ActorID: "system", Action: "webhook.delivery_failed",
				ResourceType: "fiscal_document", ResourceID: doc.ID, Outcome: "failed",
				Details: map[string]any{"error": webhookErr.Error()},
			})
			auditErr = errors.Join(auditErr, deliveryAuditErr)
		}
	case store.StatusRejected:
		if e.hooks.OnRejected != nil {
			hookErr = safeHook("OnRejected", func() {
				e.hooks.OnRejected(ctx, doc, rejection)
			})
		}
	case store.StatusReconciliationRequired:
		if e.hooks.OnReconciliationRequired != nil {
			hookErr = safeHook("OnReconciliationRequired", func() {
				e.hooks.OnReconciliationRequired(ctx, doc, doc.LastError)
			})
		}
	}
	return &InvoiceResult{Document: doc, Calculation: calc, Receipt: &finalReceipt}, errors.Join(err, attemptErr, auditErr, hookErr)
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
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(req.TenantID)
	req.TenantID = tid
	if strings.TrimSpace(req.OriginalDocumentID) == "" {
		return nil, invalidRequest(errors.New("original_document_id is required: a credit note must reference the accepted invoice it credits"))
	}
	if err := validateInvoiceIdentifiers(tid, req.IdempotencyKey, req.TraderInvoiceNo); err != nil {
		return nil, invalidRequest(err)
	}
	var fingerprint string
	if req.OriginalDocumentID != "" || len(req.Lines) > 0 {
		var err error
		fingerprint, err = fiscalFingerprint(req.IdempotencyKey, req)
		if err != nil {
			return nil, err
		}
	}
	existing, err := findReplay(ctx, e.store, tid, req.IdempotencyKey, fingerprint, store.DocCreditNote)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return replayResult(existing)
	}

	orig, err := e.store.GetDocument(ctx, tid, req.OriginalDocumentID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrOriginalNotAccepted
	}
	if err != nil {
		return nil, err
	}
	if orig.DocumentType != store.DocSale || orig.Status != store.StatusAccepted {
		return nil, ErrOriginalNotAccepted
	}

	seller, err := e.sellerForSubmission(ctx, tid)
	if err != nil {
		return nil, err
	}
	if !matchesDevice(orig, seller) {
		return nil, errors.New("credit note requires the original invoice's OSCU device")
	}
	reasonCode, err := tax.NormalizeRefundReason(req.RefundReasonCode)
	if err != nil {
		return nil, invalidRequest(err)
	}

	var calc *tax.InvoiceCalculation
	if len(req.Lines) == 0 {
		// Reverse the original cent amounts and rates, even after policy changes.
		calc = new(tax.InvoiceCalculation)
		if err := json.Unmarshal(orig.CanonicalSnapshot, calc); err != nil {
			return nil, fmt.Errorf("decode original snapshot: %w", err)
		}
		calc.PaymentMadeCents, calc.BalanceDueCents = 0, calc.TotalAmountCents
	} else {
		calc, err = e.policy.CalculateInvoice(tax.InvoiceInput{Lines: req.Lines})
		if err != nil {
			return nil, invalidRequest(err)
		}
	}

	invcNo, err := store.AllocateInvoiceNumber(ctx, e.store, tid, seller.TIN, seller.BranchID, seller.DeviceSerial, seller.LastSaleInvcNo)
	if err != nil {
		return nil, err
	}
	trdNo := strings.TrimSpace(req.TraderInvoiceNo)
	if trdNo == "" {
		trdNo = fmt.Sprintf("CN-%s-%05d", money.FormatKRADate(e.now()), invcNo)
	}

	var origRec receipt.ReceiptData
	if err := json.Unmarshal(orig.ReceiptSnapshot, &origRec); err != nil {
		return nil, fmt.Errorf("decode original receipt: %w", err)
	}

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
		ID:                     docID,
		TenantID:               tid,
		IdempotencyKey:         req.IdempotencyKey,
		IdempotencyFingerprint: fingerprint,
		DocumentType:           store.DocCreditNote,
		TIN:                    seller.TIN,
		BranchID:               seller.BranchID,
		DeviceSerial:           seller.DeviceSerial,
		InvoiceNumber:          invcNo,
		OriginalInvoiceNo:      orig.InvoiceNumber,
		OriginalDocumentID:     orig.ID,
		TraderInvoiceNumber:    trdNo,
		Currency:               orig.Currency,
		TotalTaxableCents:      calc.TotalTaxableCents,
		TotalTaxCents:          calc.TotalTaxCents,
		TotalCents:             calc.TotalAmountCents,
		RequestHash:            hex.EncodeToString(sum[:]),
		CanonicalSnapshot:      canonBytes,
		RequestSnapshot:        reqBytes,
		CreatedAt:              now,
		UpdatedAt:              now,
	}

	rec := buildReceiptData(receipt.KindCreditNote, seller, origRec.Buyer, trdNo, orig.TraderInvoiceNumber, "", "", "", orig.Currency, "01", req.Remark, calc, nil, oscu.EvidenceNone, now)
	recBytes, _ := json.Marshal(rec)
	doc.ReceiptSnapshot = recBytes
	existing, err = e.claimNewDocument(ctx, doc)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return replayResult(existing)
	}

	return e.submitAndFinalize(ctx, doc, oscuReq, seller, &rec, calc)
}

// RetryDocument resubmits a definitely REJECTED document using its frozen invoice number and payload.
// Refuses RECONCILIATION_REQUIRED with ErrBlindRetry.
func (e *Engine) RetryDocument(ctx context.Context, tenantID, docID string) (*InvoiceResult, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	if strings.TrimSpace(docID) == "" {
		return nil, invalidRequest(errors.New("document_id is required"))
	}
	var res *InvoiceResult
	var oscuReq oscu.SaveSaleRequest
	seller, sellerErr := e.sellerForSubmission(ctx, tid)
	err = e.withFiscalDocuments(ctx, tid, func(docs store.FiscalDocuments) error {
		doc, err := docs.GetDocument(ctx, tid, docID)
		if err != nil {
			return err
		}
		switch doc.Status {
		case store.StatusPrepared, store.StatusSubmitting, store.StatusReconciliationRequired, store.StatusManualReview:
			return ErrBlindRetry
		case store.StatusRejected:
		default:
			return ErrNotRetryable
		}
		if sellerErr != nil {
			return sellerErr
		}
		if !matchesDevice(doc, seller) {
			return errors.New("retry requires the original OSCU device")
		}
		sum := sha256.Sum256(doc.RequestSnapshot)
		if hex.EncodeToString(sum[:]) != doc.RequestHash {
			return errors.New("stored fiscal request failed integrity verification")
		}
		if err := json.Unmarshal(doc.RequestSnapshot, &oscuReq); err != nil {
			return fmt.Errorf("decode stored OSCU request: %w", err)
		}
		oscuReq.CmcKey = ""
		res, err = storedResult(doc)
		if err != nil {
			return err
		}
		if res.Receipt == nil || res.Calculation == nil {
			return errors.New("stored fiscal document has missing snapshots")
		}
		return e.claimDocument(ctx, docs, doc)
	})
	if err != nil {
		return nil, err
	}
	return e.submitAndFinalize(ctx, res.Document, &oscuReq, seller, res.Receipt, res.Calculation)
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
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(dec.TenantID)
	if strings.TrimSpace(dec.DocumentID) == "" {
		return nil, invalidRequest(errors.New("document_id is required"))
	}
	if strings.TrimSpace(dec.Reason) == "" {
		return nil, invalidRequest(errors.New("reconciliation reason is required"))
	}
	decision, err := normalizeReconcileDecision(dec.Decision)
	if err != nil {
		return nil, invalidRequest(err)
	}
	var doc *store.FiscalDocument
	err = e.withFiscalDocuments(ctx, tid, func(docs store.FiscalDocuments) error {
		var err error
		doc, err = docs.GetDocument(ctx, tid, dec.DocumentID)
		if err != nil {
			return err
		}
		now := e.now().UTC()
		switch doc.Status {
		case store.StatusReconciliationRequired, store.StatusManualReview:
		case store.StatusPrepared, store.StatusSubmitting:
			if now.Sub(doc.UpdatedAt) < staleSubmissionAge {
				return ErrNotReconcilable
			}
		default:
			return ErrNotReconcilable
		}
		switch decision {
		case "NOT_SUBMITTED": // includes the "REJECTED" spelling
			doc.Status = store.StatusRejected
			doc.ReconcileRequired = false
		case "OPERATOR_ACCEPTED":
			if dec.Evidence == nil || !completeEvidence(*dec.Evidence) {
				return invalidRequest(errors.New("OPERATOR_ACCEPTED requires complete SCU evidence"))
			}
			doc.Evidence = *dec.Evidence
			doc.Evidence.Source = oscu.EvidenceOperator
			switch e.oscu.Environment() {
			case oscu.EnvLocal:
				doc.Evidence.Source = oscu.EvidenceLocalFixture
			case oscu.EnvSandbox:
				doc.Evidence.Source = oscu.EvidenceSandbox
			}
			doc.EvidenceComplete = true
			doc.Status = store.StatusAccepted
			doc.ReconcileRequired = false
			doc.AcceptedAt = &now
			doc.LastErrorCode, doc.LastError = "", ""
		case "UNRESOLVED":
			doc.Status = store.StatusManualReview
			doc.ReconcileRequired = true
		default:
			return invalidRequest(fmt.Errorf("unknown reconciliation decision %q", decision))
		}
		doc.ReconcileReason, doc.UpdatedAt = dec.Reason, now
		if len(doc.ReceiptSnapshot) > 0 {
			var rec receipt.ReceiptData
			if err := json.Unmarshal(doc.ReceiptSnapshot, &rec); err != nil {
				return fmt.Errorf("decode stored receipt: %w", err)
			}
			applyDocumentEvidence(&rec, doc)
			doc.ReceiptSnapshot, _ = json.Marshal(&rec)
		}
		return docs.SaveDocument(ctx, doc)
	})
	if err != nil {
		return nil, err
	}
	actorID := strings.TrimSpace(dec.ActorID)
	if actorID == "" {
		actorID = "system"
	}
	_, err = e.audit.Record(ctx, audit.Event{
		TenantID: tid, ActorID: actorID, Action: "fiscal.reconcile",
		ResourceType: "fiscal_document", ResourceID: doc.ID,
		Details: map[string]any{"decision": decision, "reason": dec.Reason, "status": doc.Status},
	})
	return doc, err
}

// normalizeReconcileDecision resolves operator decision spellings
// ("not submitted", "operator_accepted", "Accepted", "manual review")
// to canonical decisions, with a suggestion for near misses.
func normalizeReconcileDecision(raw string) (string, error) {
	switch fuzzy.Key(raw) {
	case "notsubmitted", "rejected", "notsent", "neversubmitted", "undelivered":
		return "NOT_SUBMITTED", nil
	case "operatoraccepted", "accepted", "operatoraccept", "manuallyaccepted", "confirmed":
		return "OPERATOR_ACCEPTED", nil
	case "unresolved", "manualreview", "review", "pending", "needsreview":
		return "UNRESOLVED", nil
	}
	return "", fmt.Errorf("unknown reconciliation decision %q (expected NOT_SUBMITTED, OPERATOR_ACCEPTED, REJECTED, or UNRESOLVED)%s",
		raw, fuzzy.DidYouMean(raw, []string{"NOT_SUBMITTED", "OPERATOR_ACCEPTED", "REJECTED", "UNRESOLVED"}))
}

// NormalizeReceiptFormat resolves receipt format spellings to a canonical
// format: json, pdf, html, thermal80, thermal58, escpos80, or escpos58.
// Case, separators, and millimetre suffixes are forgiven ("Thermal-58",
// "80mm", "ESC/POS", "htm").
func NormalizeReceiptFormat(raw string) (string, error) {
	switch fuzzy.Key(raw) {
	case "", "json":
		return "json", nil
	case "pdf":
		return "pdf", nil
	case "html", "htm":
		return "html", nil
	case "thermal", "thermal80", "80mm", "thermal80mm", "text", "thermaltext":
		return "thermal80", nil
	case "thermal58", "58mm", "thermal58mm":
		return "thermal58", nil
	case "escpos", "escpos80", "80mmescpos", "escpos80mm":
		return "escpos80", nil
	case "escpos58", "58mmescpos", "escpos58mm":
		return "escpos58", nil
	}
	return "", fmt.Errorf("unsupported receipt format %q (use json, pdf, html, thermal80, thermal58, escpos80, escpos58)%s",
		raw, fuzzy.DidYouMean(raw, []string{"json", "pdf", "html", "thermal80", "thermal58", "escpos80", "escpos58"}))
}

// normalizeLastReqDt accepts the timestamp shapes callers actually paste
// (KRA compact digits, an 8-digit date, "2006-01-02 15:04:05", RFC 3339)
// and returns KRA's YYYYMMDDHHMMSS in East Africa Time.
func normalizeLastReqDt(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "20000101000000", nil
	}
	eat := money.EATLocation()
	if len(s) == 14 {
		if _, err := time.ParseInLocation("20060102150405", s, eat); err == nil {
			return s, nil
		}
	}
	if len(s) == 8 {
		if t, err := time.ParseInLocation("20060102", s, eat); err == nil {
			return t.Format("20060102150405"), nil
		}
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, eat); err == nil {
			return t.Format("20060102150405"), nil
		}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.In(eat).Format("20060102150405"), nil
	}
	return "", fmt.Errorf("last_req_dt %q is not a recognized date/time (expected YYYYMMDDHHMMSS or YYYYMMDD, YYYY-MM-DD[ HH:MM:SS], or RFC 3339, East Africa Time)", raw)
}

// safeHook runs a host callback; a panicking hook is reported as an error
// on the (already persisted) fiscal result instead of crashing the caller.
func safeHook(name string, fn func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s hook panicked: %v", name, r)
		}
	}()
	fn()
	return nil
}

// RenderReceipt renders a stored document in the requested format:
// "json", "pdf", "html", "thermal80", "thermal58", "escpos80", "escpos58".
func (e *Engine) RenderReceipt(ctx context.Context, tenantID, docID, format string) ([]byte, string, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, "", ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	if strings.TrimSpace(docID) == "" {
		return nil, "", invalidRequest(errors.New("document_id is required"))
	}
	format, err = NormalizeReceiptFormat(format)
	if err != nil {
		return nil, "", invalidRequest(err)
	}
	doc, err := e.store.GetDocument(ctx, tid, docID)
	if err != nil {
		return nil, "", err
	}
	var rec receipt.ReceiptData
	if err := json.Unmarshal(doc.ReceiptSnapshot, &rec); err != nil {
		return nil, "", err
	}
	applyDocumentEvidence(&rec, doc)

	switch format {
	case "json":
		b, err := json.MarshalIndent(rec, "", "  ")
		return b, "application/json", err
	case "pdf":
		b, err := receipt.RenderPDF(rec)
		return b, "application/pdf", err
	case "html":
		h, err := receipt.RenderHTML(rec)
		return []byte(h), "text/html; charset=utf-8", err
	case "thermal80":
		t, err := receipt.RenderThermalText(rec, 48)
		return []byte(t), "text/plain; charset=utf-8", err
	case "thermal58":
		t, err := receipt.RenderThermalText(rec, 32)
		return []byte(t), "text/plain; charset=utf-8", err
	case "escpos80":
		b, err := receipt.RenderESCPOS(rec, 48)
		return b, "application/octet-stream", err
	case "escpos58":
		b, err := receipt.RenderESCPOS(rec, 32)
		return b, "application/octet-stream", err
	}
	return nil, "", invalidRequest(fmt.Errorf("unsupported receipt format %q", format))
}

// VATReturnReport summarizes iTax VAT3 figures for a tenant over a time range.
type VATReturnReport struct {
	TenantID              string `json:"tenant_id"`
	SaleCount             int    `json:"sale_count"`
	CreditNoteCount       int    `json:"credit_note_count"`
	PurchaseCount         int    `json:"purchase_count"`
	OutputStandardTaxable int64  `json:"output_standard_taxable_cents"`
	OutputStandardVAT     int64  `json:"output_standard_vat_cents"`
	OutputZeroRated       int64  `json:"output_zero_rated_cents"`
	OutputExempt          int64  `json:"output_exempt_cents"`
	OutputNonVAT          int64  `json:"output_non_vat_cents"`
	OutputReducedTaxable  int64  `json:"output_reduced_taxable_cents"`
	OutputReducedVAT      int64  `json:"output_reduced_vat_cents"`
	TotalOutputVAT        int64  `json:"total_output_vat_cents"`
	InputTaxable          int64  `json:"input_taxable_cents"`
	TotalInputVAT         int64  `json:"total_input_vat_cents"`
	NetVATPayable         int64  `json:"net_vat_payable_cents"`
	CreditCarriedForward  int64  `json:"credit_carried_forward_cents"`
}

// VATReturnSummary computes iTax VAT3 output VAT (sales minus credit notes) and input VAT (purchases).
func (e *Engine) VATReturnSummary(ctx context.Context, tenantID string, from, to *time.Time) (*VATReturnReport, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	if from != nil && to != nil && from.After(*to) {
		return nil, invalidRequest(errors.New("from date must not be after to date"))
	}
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
		if err := json.Unmarshal(d.CanonicalSnapshot, &calc); err != nil {
			return nil, fmt.Errorf("decode fiscal document %s for VAT report: %w", d.ID, err)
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
	ctx, err := e.ready(ctx)
	if err != nil {
		return ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	if err := store.ValidateTenantID(tid); err != nil {
		return invalidRequest(err)
	}
	if len(body) == 0 {
		return invalidRequest(errors.New("webhook body is empty"))
	}
	secret := strings.TrimSpace(e.webhooks.InboundSecret)
	if secret == "" && !(e.webhooks.AllowUnauthenticatedInbound && e.oscu.Environment() == oscu.EnvLocal) {
		return ErrWebhookNotConfigured
	}
	if secret != "" {
		if !verifyHMACSHA256(body, secret, signatureHeader) {
			return ErrInvalidWebhookSig
		}
	}
	sum := sha256.Sum256(body)
	if tid == e.defaultTenant {
		// Preserve replay detection for callbacks recorded before tenant-scoped keys.
		if exists, err := e.store.HasWebhookEvent(ctx, "kra_oscu", hex.EncodeToString(sum[:16])); err != nil || exists {
			return err
		}
	}
	tenantHash := sha256.Sum256([]byte(tid))
	evKey := hex.EncodeToString(tenantHash[:]) + "." + hex.EncodeToString(sum[:])
	return e.audit.RecordWebhook(ctx, &store.WebhookRecord{
		ID: evKey, Provider: "kra_oscu", EventKey: evKey, TenantID: tid, ReceivedAt: e.now().UTC(),
	}, audit.Event{
		TenantID: tid, ActorID: "kra_webhook", Action: "webhook.oscu_callback",
		ResourceType: "webhook", ResourceID: evKey,
		Details: map[string]any{"bytes": len(body)},
	})
}

func verifyHMACSHA256(body []byte, secret, header string) bool {
	sig := strings.TrimSpace(header)
	if len(sig) >= len("sha256=") && strings.EqualFold(sig[:len("sha256=")], "sha256=") {
		sig = strings.TrimSpace(sig[len("sha256="):])
	}
	if sig == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := mac.Sum(nil)
	// Accept hex (any case) and the base64 shapes other webhook
	// signers emit; compare raw MAC bytes in constant time.
	if raw, err := hex.DecodeString(sig); err == nil {
		return hmac.Equal(raw, expected)
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if raw, err := enc.DecodeString(sig); err == nil && hmac.Equal(raw, expected) {
			return true
		}
	}
	return false
}

func (e *Engine) dispatchOutboundWebhook(ctx context.Context, doc *store.FiscalDocument) error {
	if strings.TrimSpace(e.webhooks.OutboundURL) == "" {
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"event":       "fiscal.accepted",
		"tenant_id":   doc.TenantID,
		"document_id": doc.ID,
		"invoice_no":  doc.InvoiceNumber,
		"status":      doc.Status,
		"total_cents": doc.TotalCents,
		"evidence":    doc.Evidence,
		"timestamp":   e.now().UTC(),
	})
	if err != nil {
		return errors.New("could not encode fiscal webhook")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.webhooks.OutboundURL, bytes.NewReader(payload))
	if err != nil {
		return errors.New("could not construct fiscal webhook")
	}
	req.Header.Set("Content-Type", "application/json")
	mac := hmac.New(sha256.New, []byte(e.webhooks.OutboundSecret))
	mac.Write(payload)
	req.Header.Set("X-KTC-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return errors.New("could not deliver fiscal webhook")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP status %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	return nil
}

// ---------------------------------------------------------------------------
// Remaining OSCU v2.0 Master, Purchase & Stock Operations
// ---------------------------------------------------------------------------

func (e *Engine) RegisterItem(ctx context.Context, tenantID string, req oscu.SaveItemRequest) (*oscu.BaseResponse, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.getSeller(ctx, tid)
	if err != nil {
		return nil, err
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
	if strings.TrimSpace(req.ItemCode) == "" || strings.TrimSpace(req.ItemClassCode) == "" {
		return nil, invalidRequest(errors.New("item_code and item_class_code are required"))
	}
	if req.TaxType != "" {
		norm, err := tax.NormalizeTaxType(req.TaxType)
		if err != nil {
			return nil, invalidRequest(err)
		}
		req.TaxType = string(norm)
	}
	if req.ItemTypeCode != "" {
		norm, err := tax.NormalizeItemType(req.ItemTypeCode)
		if err != nil {
			return nil, invalidRequest(err)
		}
		req.ItemTypeCode = string(norm)
	}
	resp, err := e.oscu.SaveItem(ctx, &req)
	if err != nil {
		return nil, err
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err = e.store.SaveItem(writeCtx, &store.CatalogItem{
		TenantID: tid, ItemCode: req.ItemCode, ItemClassCode: req.ItemClassCode,
		ItemTypeCode: req.ItemTypeCode, ItemName: req.ItemName, OriginNation: req.OriginNation,
		PackageUnit: req.PackageUnit, QuantityUnit: req.QuantityUnit, TaxType: req.TaxType,
		DefaultPriceCents: int64(req.DefaultPrice), UpdatedAt: e.now().UTC(),
	})
	return resp, err
}

func (e *Engine) RecordPurchase(ctx context.Context, tenantID string, req oscu.InsertPurchaseRequest) (*oscu.BaseResponse, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.getSeller(ctx, tid)
	if err != nil {
		return nil, err
	}
	req.TIN = seller.TIN
	req.BranchID = seller.BranchID
	if req.RegrID == "" {
		req.RegrID, req.RegrName, req.ModrID, req.ModrName = "system", "system", "system", "system"
	}
	if req.InvoiceNo <= 0 {
		return nil, invalidRequest(errors.New("invoice_no must be positive"))
	}
	resp, err := e.oscu.InsertTrnsPurchase(ctx, &req)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return resp, err
	}
	id, err := randID("pur")
	if err != nil {
		return resp, err
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err = e.store.SavePurchase(writeCtx, &store.PurchaseRecord{
		ID: id, TenantID: tid, SupplierTIN: req.SupplierTIN, SupplierName: req.SupplierName,
		InvoiceNo: req.InvoiceNo, SupplierInvcNo: req.SupplierInvcNo, PurchaseDate: req.PurchaseDate,
		TaxableCents: int64(req.TotalTaxable), TaxCents: int64(req.TotalTax), TotalCents: int64(req.TotalAmount),
		Payload: raw, CreatedAt: e.now().UTC(),
	})
	return resp, err
}

func (e *Engine) RecordStockIO(ctx context.Context, tenantID string, req oscu.InsertStockIORequest) (*oscu.BaseResponse, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.getSeller(ctx, tid)
	if err != nil {
		return nil, err
	}
	req.TIN = seller.TIN
	req.BranchID = seller.BranchID
	if req.RegrID == "" {
		req.RegrID, req.RegrName, req.ModrID, req.ModrName = "system", "system", "system", "system"
	}
	if req.SARNo <= 0 {
		return nil, invalidRequest(errors.New("sar_no must be positive"))
	}
	resp, err := e.oscu.InsertStockIO(ctx, &req)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return resp, err
	}
	id, err := randID("stk")
	if err != nil {
		return resp, err
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err = e.store.SaveStockMovement(writeCtx, &store.StockMovement{
		ID: id, TenantID: tid, SARNo: req.SARNo, SARType: req.SARType,
		OccurredDate: req.OccurredDate, TotalCents: int64(req.TotalAmount),
		Payload: raw, CreatedAt: e.now().UTC(),
	})
	return resp, err
}

func (e *Engine) lastReq(ctx context.Context, tenantID, lastReqDt string) (*oscu.LastReqRequest, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, err
	}
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.getSeller(ctx, tid)
	if err != nil {
		return nil, err
	}
	normalized, err := normalizeLastReqDt(lastReqDt)
	if err != nil {
		return nil, invalidRequest(err)
	}
	lastReqDt = normalized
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
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	pin, err := money.NormalizeKRAPIN(customerPIN)
	if err != nil {
		return nil, invalidRequest(err)
	}
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.getSeller(ctx, tid)
	if err != nil {
		return nil, err
	}
	return e.oscu.SelectCustomer(ctx, &oscu.CustomerLookupRequest{TIN: seller.TIN, BranchID: seller.BranchID, CustomerPIN: pin})
}

func (e *Engine) SaveBranchCustomer(ctx context.Context, tenantID string, req oscu.SaveBranchCustomerRequest) (*oscu.BaseResponse, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN, req.BranchID = seller.TIN, seller.BranchID
	if strings.TrimSpace(req.CustomerNo) == "" {
		return nil, invalidRequest(errors.New("customer_no is required"))
	}
	return e.oscu.SaveBhfCustomer(ctx, &req)
}

func (e *Engine) SaveBranchUser(ctx context.Context, tenantID string, req oscu.SaveBranchUserRequest) (*oscu.BaseResponse, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN, req.BranchID = seller.TIN, seller.BranchID
	if strings.TrimSpace(req.UserID) == "" {
		return nil, invalidRequest(errors.New("user_id is required"))
	}
	return e.oscu.SaveBhfUser(ctx, &req)
}

func (e *Engine) SaveBranchInsurance(ctx context.Context, tenantID string, req oscu.SaveBranchInsuranceRequest) (*oscu.BaseResponse, error) {
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN, req.BranchID = seller.TIN, seller.BranchID
	if strings.TrimSpace(req.InsuranceCode) == "" {
		return nil, invalidRequest(errors.New("insurance_code is required"))
	}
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
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN, req.BranchID = seller.TIN, seller.BranchID
	if strings.TrimSpace(req.ItemCode) == "" || strings.TrimSpace(req.CompItemCode) == "" {
		return nil, invalidRequest(errors.New("item_code and composition item_code are required"))
	}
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
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN, req.BranchID = seller.TIN, seller.BranchID
	if strings.TrimSpace(req.TaskCode) == "" {
		return nil, invalidRequest(errors.New("task_code is required"))
	}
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
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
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
	ctx, err := e.ready(ctx)
	if err != nil {
		return nil, ErrNilEngine
	}
	tid := e.tenantOrDefault(tenantID)
	seller, err := e.store.GetSeller(ctx, tid)
	if err != nil {
		return nil, ErrSellerNotConfigured
	}
	req.TIN, req.BranchID = seller.TIN, seller.BranchID
	if strings.TrimSpace(req.ItemCode) == "" {
		return nil, invalidRequest(errors.New("item_code is required"))
	}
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
	cuInv := fmt.Sprintf("%s / %d", cuNo, invcNo)
	qrURL := resp.Data.QRCodeURL
	if qrURL == "" && resp.Data.ReceiptSignature != "" {
		qrURL = oscu.BuildVerificationURL(env, seller.TIN, seller.BranchID, resp.Data.ReceiptSignature)
	}
	receiptNo := resp.Data.ReceiptNumber
	if receiptNo == 0 {
		receiptNo = resp.Data.CurrentReceiptNo
	}
	ev := store.SCUEvidence{
		Source:               src,
		ControlUnitNumber:    cuNo,
		ControlUnitInvoiceNo: cuInv,
		ReceiptNumber:        receiptNo,
		TotalReceiptNumber:   resp.Data.TotalReceiptNo,
		InternalData:         resp.Data.InternalData,
		ReceiptSignature:     resp.Data.ReceiptSignature,
		SCUDateTime:          resp.Data.SCUDateTime,
		VerificationURL:      qrURL,
		ResultCode:           resp.ResultCode,
		ResultMessage:        resp.ResultMsg,
	}
	complete := (src == oscu.EvidenceProvider || src == oscu.EvidenceLocalFixture || src == oscu.EvidenceSandbox) && completeEvidence(ev)
	return ev, complete
}

func randID(prefix string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b[:]), nil
}
