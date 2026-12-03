package store

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
)

// DocumentStatus represents the durable fiscal document lifecycle state.
type DocumentStatus string

const (
	StatusPrepared               DocumentStatus = "PREPARED"
	StatusSubmitting             DocumentStatus = "SUBMITTING"
	StatusAccepted               DocumentStatus = "ACCEPTED"
	StatusRejected               DocumentStatus = "REJECTED"
	StatusReconciliationRequired DocumentStatus = "RECONCILIATION_REQUIRED"
	StatusManualReview           DocumentStatus = "MANUAL_REVIEW"
)

// DocumentType identifies a fiscal sale or credit note.
type DocumentType string

const (
	DocSale       DocumentType = "SALE"
	DocCreditNote DocumentType = "CREDIT_NOTE"
)

// SellerConfig stores tenant taxpayer, branch, and OSCU device metadata (never cmcKey).
type SellerConfig struct {
	TenantID       string    `json:"tenant_id"`
	LegalName      string    `json:"legal_name"`
	TradingName    string    `json:"trading_name,omitempty"`
	TIN            string    `json:"tin"`
	BranchID       string    `json:"branch_id"`
	BranchName     string    `json:"branch_name,omitempty"`
	DeviceSerial   string    `json:"device_serial"`
	SDCID          string    `json:"sdc_id,omitempty"`
	MRCNo          string    `json:"mrc_no,omitempty"`
	DeviceID       string    `json:"device_id,omitempty"`
	Address        string    `json:"address,omitempty"`
	City           string    `json:"city,omitempty"`
	PostalCode     string    `json:"postal_code,omitempty"`
	Country        string    `json:"country,omitempty"`
	Phone          string    `json:"phone,omitempty"`
	Email          string    `json:"email,omitempty"`
	Initialized    bool      `json:"initialized"`
	LastSaleInvcNo int64     `json:"last_sale_invc_no"`
	LastSaleRcptNo int64     `json:"last_sale_rcpt_no"`
	LastPchsInvcNo int64     `json:"last_pchs_invc_no"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// SCUEvidence captures the cryptographic control-unit evidence returned by KRA OSCU.
type SCUEvidence struct {
	Source               oscu.EvidenceSource `json:"source"`
	ControlUnitNumber    string              `json:"control_unit_number"`
	ControlUnitInvoiceNo string              `json:"control_unit_invoice_no"`
	ReceiptNumber        int64               `json:"receipt_number"`
	TotalReceiptNumber   int64               `json:"total_receipt_number"`
	InternalData         string              `json:"internal_data"`
	ReceiptSignature     string              `json:"receipt_signature"`
	SCUDateTime          string              `json:"scu_datetime"`
	VerificationURL      string              `json:"verification_url"`
	ResultCode           string              `json:"result_code,omitempty"`
	ResultMessage        string              `json:"result_message,omitempty"`
}

// FiscalDocument is an immutable-identity numbered fiscal submission record.
type FiscalDocument struct {
	ID                     string          `json:"id"`
	TenantID               string          `json:"tenant_id"`
	IdempotencyKey         string          `json:"idempotency_key,omitempty"`
	IdempotencyFingerprint string          `json:"idempotency_fingerprint,omitempty"`
	DocumentType           DocumentType    `json:"document_type"`
	Status                 DocumentStatus  `json:"status"`
	TIN                    string          `json:"tin"`
	BranchID               string          `json:"branch_id"`
	DeviceSerial           string          `json:"device_serial"`
	InvoiceNumber          int64           `json:"invoice_number"`
	OriginalInvoiceNo      int64           `json:"original_invoice_no,omitempty"`
	OriginalDocumentID     string          `json:"original_document_id,omitempty"`
	TraderInvoiceNumber    string          `json:"trader_invoice_number"`
	Currency               string          `json:"currency"`
	TotalTaxableCents      int64           `json:"total_taxable_cents"`
	TotalTaxCents          int64           `json:"total_tax_cents"`
	TotalCents             int64           `json:"total_cents"`
	PaymentMadeCents       int64           `json:"payment_made_cents"`
	RequestHash            string          `json:"request_hash"`
	CanonicalSnapshot      json.RawMessage `json:"canonical_snapshot,omitempty"`
	RequestSnapshot        json.RawMessage `json:"request_snapshot,omitempty"`
	ResponseSnapshot       json.RawMessage `json:"response_snapshot,omitempty"`
	ReceiptSnapshot        json.RawMessage `json:"receipt_snapshot,omitempty"`
	Evidence               SCUEvidence     `json:"evidence"`
	EvidenceComplete       bool            `json:"evidence_complete"`
	AttemptCount           int             `json:"attempt_count"`
	LastErrorCode          string          `json:"last_error_code,omitempty"`
	LastError              string          `json:"last_error,omitempty"`
	ReconcileRequired      bool            `json:"reconcile_required"`
	ReconcileReason        string          `json:"reconcile_reason,omitempty"`
	AcceptedAt             *time.Time      `json:"accepted_at,omitempty"`
	CreatedAt              time.Time       `json:"created_at"`
	UpdatedAt              time.Time       `json:"updated_at"`
}

// FiscalAttempt records each submission attempt for auditability.
type FiscalAttempt struct {
	ID            string    `json:"id"`
	TenantID      string    `json:"tenant_id"`
	DocumentID    string    `json:"document_id"`
	AttemptNumber int       `json:"attempt_number"`
	Outcome       string    `json:"outcome"`
	ErrorCode     string    `json:"error_code,omitempty"`
	ErrorMessage  string    `json:"error_message,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

// CatalogItem mirrors an item registered with KRA eTIMS /saveItem.
type CatalogItem struct {
	TenantID          string    `json:"tenant_id"`
	ItemCode          string    `json:"item_code"`
	ItemClassCode     string    `json:"item_class_code"`
	ItemTypeCode      string    `json:"item_type_code"`
	ItemName          string    `json:"item_name"`
	OriginNation      string    `json:"origin_nation"`
	PackageUnit       string    `json:"package_unit"`
	QuantityUnit      string    `json:"quantity_unit"`
	TaxType           string    `json:"tax_type"`
	DefaultPriceCents int64     `json:"default_price_cents"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// PurchaseRecord stores an inbound supplier purchase recorded via /insertTrnsPurchase.
type PurchaseRecord struct {
	ID             string          `json:"id"`
	TenantID       string          `json:"tenant_id"`
	SupplierTIN    string          `json:"supplier_tin,omitempty"`
	SupplierName   string          `json:"supplier_name,omitempty"`
	InvoiceNo      int64           `json:"invoice_no"`
	SupplierInvcNo int64           `json:"supplier_invc_no"`
	PurchaseDate   string          `json:"purchase_date"`
	TaxableCents   int64           `json:"taxable_cents"`
	TaxCents       int64           `json:"tax_cents"`
	TotalCents     int64           `json:"total_cents"`
	Payload        json.RawMessage `json:"payload,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
}

// StockMovement records a stock IO movement synced via /insertStockIO.
type StockMovement struct {
	ID           string          `json:"id"`
	TenantID     string          `json:"tenant_id"`
	SARNo        int64           `json:"sar_no"`
	SARType      string          `json:"sar_type"`
	OccurredDate string          `json:"occurred_date"`
	TotalCents   int64           `json:"total_cents"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	CreatedAt    time.Time       `json:"created_at"`
}

// WebhookRecord stores processed inbound callback IDs for replay protection.
type WebhookRecord struct {
	ID         string    `json:"id"`
	Provider   string    `json:"provider"`
	EventKey   string    `json:"event_key"`
	TenantID   string    `json:"tenant_id,omitempty"`
	ReceivedAt time.Time `json:"received_at"`
}

// AuditEntry is one link in a per-tenant tamper-evident SHA-256 hash chain.
type AuditEntry struct {
	ID              string         `json:"id"`
	TenantID        string         `json:"tenant_id"`
	Sequence        int64          `json:"sequence"`
	Timestamp       time.Time      `json:"timestamp"`
	ActorID         string         `json:"actor_id"`
	Action          string         `json:"action"`
	ResourceType    string         `json:"resource_type"`
	ResourceID      string         `json:"resource_id"`
	Outcome         string         `json:"outcome"`
	RedactedDetails map[string]any `json:"redacted_details,omitempty"`
	PrevHash        string         `json:"prev_hash"`
	EntryHash       string         `json:"entry_hash"`
	HashVersion     int            `json:"hash_version,omitempty"`
}

// UnmarshalJSON preserves exact numeric audit details during store round trips.
func (e *AuditEntry) UnmarshalJSON(data []byte) error {
	type auditEntry AuditEntry
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode((*auditEntry)(e))
}

// Filter scopes list queries across Store implementations.
type Filter struct {
	TenantID           string
	Status             DocumentStatus
	DocumentType       DocumentType
	OriginalDocumentID string
	From               *time.Time
	To                 *time.Time
	Limit              int
	Offset             int // For ListDocuments, skip this many matching records.
}
