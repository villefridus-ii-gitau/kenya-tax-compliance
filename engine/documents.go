package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/httpguard"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/money"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/receipt"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
)

var (
	ErrInvalidRequest      = errors.New("invalid fiscal request")
	ErrIdempotencyConflict = errors.New("idempotency key was used for a different fiscal request")
	ErrDuplicateInvoice    = errors.New("trader invoice number already exists for this tenant")
	ErrSubmissionPending   = errors.New("fiscal submission requires confirmation")
	ErrSubmissionRejected  = errors.New("fiscal submission was rejected")
	ErrNotReconcilable     = errors.New("document is not in a state that can be reconciled")
)

func invalidRequest(err error) error {
	return fmt.Errorf("%w: %w", ErrInvalidRequest, err)
}

// A regular OSCU HTTP call can run for up to one minute. Give its final
// persistence time to finish before an operator can resolve an abandoned claim.
const staleSubmissionAge = 2 * time.Minute

func validateInvoiceIdentifiers(tenant, key, trader string) error {
	if err := store.ValidateTenantID(tenant); err != nil {
		return err
	}
	if len(key) > 255 || strings.TrimSpace(key) != key || strings.ContainsRune(key, 0) {
		return errors.New("idempotency key must be at most 255 bytes without surrounding whitespace")
	}
	if len(strings.TrimSpace(trader)) > 50 || strings.ContainsRune(trader, 0) {
		return errors.New("trader invoice number must be at most 50 bytes")
	}
	return nil
}

func (e *Engine) sellerForSubmission(ctx context.Context, tenant string) (*store.SellerConfig, error) {
	if !e.oscu.Available() {
		return nil, ErrDisabled
	}
	if transport, ok := e.oscu.(*oscu.HTTPClient); ok {
		if err := transport.SubmissionReady(); err != nil {
			return nil, err
		}
	}
	seller, err := e.getSeller(ctx, tenant)
	if err != nil {
		return nil, err
	}
	if e.oscu.Environment() != oscu.EnvLocal && !seller.Initialized {
		return nil, ErrDeviceNotInitialized
	}
	return seller, nil
}

func matchesDevice(doc *store.FiscalDocument, seller *store.SellerConfig) bool {
	return doc.TIN == seller.TIN && doc.BranchID == seller.BranchID && doc.DeviceSerial == seller.DeviceSerial
}

func (e *Engine) withFiscalDocuments(ctx context.Context, tenantID string, fn func(store.FiscalDocuments) error) error {
	if tx, ok := store.FiscalTransactorFor(e.store); ok {
		return tx.WithFiscalDocuments(ctx, tenantID, fn)
	}
	e.fiscalMu.Lock()
	defer e.fiscalMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn(e.store)
}

func fiscalFingerprint(key string, req any) (string, error) {
	if key == "" {
		return "", nil
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("encode fiscal request: %w", err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func findReplay(ctx context.Context, docs store.FiscalDocuments, tenantID, key, fingerprint string, kind store.DocumentType) (*store.FiscalDocument, error) {
	if key == "" {
		return nil, nil
	}
	doc, err := docs.GetDocumentByIdempotencyKey(ctx, tenantID, key)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if doc.DocumentType != kind || (doc.IdempotencyFingerprint != "" && fingerprint != "" && doc.IdempotencyFingerprint != fingerprint) {
		return nil, ErrIdempotencyConflict
	}
	return doc, nil
}

func replayResult(doc *store.FiscalDocument) (*InvoiceResult, error) {
	res, err := storedResult(doc)
	if err != nil {
		return nil, err
	}
	switch doc.Status {
	case store.StatusAccepted:
		return res, nil
	case store.StatusRejected:
		return res, ErrSubmissionRejected
	default:
		return res, ErrSubmissionPending
	}
}

func storedResult(doc *store.FiscalDocument) (*InvoiceResult, error) {
	res := &InvoiceResult{Document: doc}
	if len(doc.CanonicalSnapshot) > 0 {
		var calc tax.InvoiceCalculation
		if err := json.Unmarshal(doc.CanonicalSnapshot, &calc); err != nil {
			return nil, fmt.Errorf("decode stored calculation: %w", err)
		}
		res.Calculation = &calc
	}
	if len(doc.ReceiptSnapshot) > 0 {
		var rec receipt.ReceiptData
		if err := json.Unmarshal(doc.ReceiptSnapshot, &rec); err != nil {
			return nil, fmt.Errorf("decode stored receipt: %w", err)
		}
		applyDocumentEvidence(&rec, doc)
		res.Receipt = &rec
	}
	return res, nil
}

func (e *Engine) claimNewDocument(ctx context.Context, doc *store.FiscalDocument) (*store.FiscalDocument, error) {
	var replay *store.FiscalDocument
	err := e.withFiscalDocuments(ctx, doc.TenantID, func(docs store.FiscalDocuments) error {
		var err error
		replay, err = findReplay(ctx, docs, doc.TenantID, doc.IdempotencyKey, doc.IdempotencyFingerprint, doc.DocumentType)
		if err != nil || replay != nil {
			return err
		}
		if _, err := docs.GetDocumentByTraderInvoiceNo(ctx, doc.TenantID, doc.TraderInvoiceNumber); err == nil {
			return ErrDuplicateInvoice
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return e.claimDocument(ctx, docs, doc)
	})
	return replay, err
}

func (e *Engine) claimDocument(ctx context.Context, docs store.FiscalDocuments, doc *store.FiscalDocument) error {
	if doc.DocumentType == store.DocCreditNote {
		if err := checkCreditBalance(ctx, docs, doc); err != nil {
			return err
		}
	}
	doc.AttemptCount++
	doc.Status = store.StatusSubmitting
	doc.ReconcileRequired = false
	doc.UpdatedAt = e.now().UTC()
	if err := docs.SaveDocument(ctx, doc); err != nil {
		return fmt.Errorf("record fiscal submission: %w", err)
	}
	return nil
}

func checkCreditBalance(ctx context.Context, docs store.FiscalDocuments, credit *store.FiscalDocument) error {
	orig, err := docs.GetDocument(ctx, credit.TenantID, credit.OriginalDocumentID)
	if errors.Is(err, store.ErrNotFound) {
		return ErrOriginalNotAccepted
	}
	if err != nil {
		return err
	}
	if orig.DocumentType != store.DocSale || orig.Status != store.StatusAccepted {
		return ErrOriginalNotAccepted
	}
	prior, err := docs.ListDocuments(ctx, store.Filter{
		TenantID: credit.TenantID, DocumentType: store.DocCreditNote, OriginalDocumentID: orig.ID,
	})
	if err != nil {
		return err
	}
	remaining := orig.TotalCents
	for _, doc := range prior {
		// Exclude other originals even when a third-party store ignores the new filter.
		if doc.DocumentType != store.DocCreditNote || doc.OriginalDocumentID != orig.ID || doc.ID == credit.ID || doc.Status == store.StatusRejected {
			continue
		}
		if doc.TotalCents < 0 || doc.TotalCents > remaining {
			return ErrCreditExceedsBalance
		}
		remaining -= doc.TotalCents
	}
	if credit.TotalCents <= 0 || credit.TotalCents > remaining {
		return fmt.Errorf("%w: remaining=%d requested=%d", ErrCreditExceedsBalance, remaining, credit.TotalCents)
	}
	return nil
}

func applyDocumentEvidence(rec *receipt.ReceiptData, doc *store.FiscalDocument) {
	rec.SCU = nil
	rec.EvidenceSource = oscu.EvidenceNone
	rec.IsTaxInvoice = false
	rec.IsLocalFixture = false
	if doc.Status == store.StatusAccepted && doc.EvidenceComplete && completeEvidence(doc.Evidence) {
		ev := doc.Evidence
		rec.EvidenceSource = ev.Source
		rec.IsLocalFixture = ev.Source == oscu.EvidenceLocalFixture
		rec.IsTaxInvoice = doc.DocumentType == store.DocSale
		rec.Kind = receipt.KindTaxInvoice
		if doc.DocumentType == store.DocCreditNote {
			rec.Kind = receipt.KindCreditNote
		}
		parsed, _ := money.ParseKRADateTime(ev.SCUDateTime)
		rec.SCU = &receipt.SCUInfo{
			DateBySCU:            money.FormatSCUDisplay(parsed),
			ControlUnitNumber:    ev.ControlUnitNumber,
			ControlUnitInvoiceNo: ev.ControlUnitInvoiceNo,
			InternalData:         money.FormatKRABlocks(ev.InternalData),
			ReceiptSignature:     money.FormatKRABlocks(ev.ReceiptSignature),
			VerificationURL:      ev.VerificationURL,
			QRHint:               "Scan the QR code to connect with KRA and verify the document.",
		}
	}
	rec.NormalizeTruthfulness()
}

func completeEvidence(ev store.SCUEvidence) bool {
	if strings.TrimSpace(ev.ControlUnitNumber) == "" ||
		strings.TrimSpace(ev.ControlUnitInvoiceNo) == "" ||
		money.StripKRABlocks(ev.InternalData) == "" ||
		money.StripKRABlocks(ev.ReceiptSignature) == "" ||
		len(strings.TrimSpace(ev.SCUDateTime)) != 14 {
		return false
	}
	if _, err := httpguard.Endpoint(ev.VerificationURL, false); err != nil {
		return false
	}
	_, err := money.ParseKRADateTime(ev.SCUDateTime)
	return err == nil
}
