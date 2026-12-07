// Package receipt generates print-ready Kenyan KRA eTIMS Tax Invoices, Credit Notes,
// and Payment Receipts in PDF, HTML, Thermal (80mm/58mm), ESC/POS binary, and QR (PNG/SVG/Text).
package receipt

import (
	"errors"
	"strings"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/fuzzy"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
)

// DocumentKind identifies the printed document header.
type DocumentKind string

const (
	KindTaxInvoice DocumentKind = "TAX INVOICE"
	KindCreditNote DocumentKind = "CREDIT NOTE"
	KindReceipt    DocumentKind = "PAYMENT RECEIPT"
)

// PartyInfo holds seller or buyer address and KRA PIN details.
type PartyInfo struct {
	LegalName   string `json:"legal_name"`
	TradingName string `json:"trading_name,omitempty"`
	Address     string `json:"address,omitempty"`
	City        string `json:"city,omitempty"`
	PostalCode  string `json:"postal_code,omitempty"`
	Country     string `json:"country,omitempty"`
	PIN         string `json:"pin,omitempty"`
	BranchID    string `json:"branch_id,omitempty"`
	Phone       string `json:"phone,omitempty"`
	Email       string `json:"email,omitempty"`
}

// ReceiptMetadata holds invoice header dates, terms, and references.
type ReceiptMetadata struct {
	InvoiceNumber     string `json:"invoice_number"`
	OriginalInvoiceNo string `json:"original_invoice_no,omitempty"`
	InvoiceDate       string `json:"invoice_date"`
	Terms             string `json:"terms,omitempty"`
	DueDate           string `json:"due_date,omitempty"`
	PONumber          string `json:"po_number,omitempty"`
	Currency          string `json:"currency"`
	PaymentMethod     string `json:"payment_method,omitempty"`
	Remark            string `json:"remark,omitempty"`
}

// ReceiptLine represents a single line item on the printed invoice/receipt.
type ReceiptLine struct {
	Seq            int    `json:"seq"`
	ItemCode       string `json:"item_code"`
	Description    string `json:"description"`
	QtyDisplay     string `json:"qty_display"`
	Unit           string `json:"unit"`
	RateCents      int64  `json:"rate_cents"`
	DiscountCents  int64  `json:"discount_cents,omitempty"`
	TaxableCents   int64  `json:"taxable_cents"`
	TaxCode        string `json:"tax_code"`
	TaxRatePercent string `json:"tax_rate_percent"`
	TaxCents       int64  `json:"tax_cents"`
	AmountCents    int64  `json:"amount_cents"`
}

// SCUInfo holds the KRA Control Unit fiscal evidence block (page 2 / footer of KRA invoices).
type SCUInfo struct {
	DateBySCU            string `json:"date_by_scu"`
	ControlUnitNumber    string `json:"control_unit_number"`
	ControlUnitInvoiceNo string `json:"control_unit_invoice_no"`
	InternalData         string `json:"internal_data"`
	ReceiptSignature     string `json:"receipt_signature"`
	VerificationURL      string `json:"verification_url"`
	QRHint               string `json:"qr_hint"`
}

// ReceiptData is the complete, printer-ready KRA fiscal document model.
type ReceiptData struct {
	Kind                 DocumentKind        `json:"kind"`
	IsTaxInvoice         bool                `json:"is_tax_invoice"`
	IsLocalFixture       bool                `json:"is_local_fixture"`
	EvidenceSource       oscu.EvidenceSource `json:"evidence_source"`
	Seller               PartyInfo           `json:"seller"`
	Buyer                PartyInfo           `json:"buyer"`
	Metadata             ReceiptMetadata     `json:"metadata"`
	Lines                []ReceiptLine       `json:"lines"`
	SubtotalTaxableCents int64               `json:"subtotal_taxable_cents"`
	TotalTaxCents        int64               `json:"total_tax_cents"`
	TotalLeviesCents     int64               `json:"total_levies_cents,omitempty"`
	TotalCents           int64               `json:"total_cents"`
	PaymentMadeCents     int64               `json:"payment_made_cents"`
	BalanceDueCents      int64               `json:"balance_due_cents"`
	TaxSummary           []tax.TaxSummaryRow `json:"tax_summary"`
	SCU                  *SCUInfo            `json:"scu,omitempty"`
	Notes                []string            `json:"notes,omitempty"`
}

// NormalizeTruthfulness ensures an unaccepted or incomplete-evidence document
// is never labelled as an official TAX INVOICE, and local fixtures are clearly marked.
// Kind and evidence-source spellings are normalized first ("invoice",
// "credit-note", "local", "simulator") so a lowercase fixture label cannot
// quietly drop the LOCAL FIXTURE warning.
func (d *ReceiptData) NormalizeTruthfulness() {
	if norm, err := oscu.NormalizeEvidenceSource(string(d.EvidenceSource)); err == nil {
		d.EvidenceSource = norm
	}
	switch fuzzy.Key(string(d.Kind)) {
	case "taxinvoice", "invoice":
		d.Kind = KindTaxInvoice
	case "creditnote":
		d.Kind = KindCreditNote
	case "paymentreceipt", "receipt":
		d.Kind = KindReceipt
	}
	if d.Metadata.Currency == "" {
		d.Metadata.Currency = "KES"
	}
	if d.SCU != nil && d.SCU.QRHint == "" {
		d.SCU.QRHint = "Scan the QR code to connect with KRA and verify the document."
	}
	if d.EvidenceSource == oscu.EvidenceLocalFixture {
		d.IsLocalFixture = true
	}
	if !d.HasCompleteSCU() {
		d.IsTaxInvoice = false
		if d.Kind == KindTaxInvoice || d.Kind == "" {
			d.Kind = KindReceipt
		}
	}
}

// HasCompleteSCU checks whether all mandatory KRA SCU fields are present.
func (d ReceiptData) HasCompleteSCU() bool {
	if d.SCU == nil {
		return false
	}
	return strings.TrimSpace(d.SCU.ControlUnitNumber) != "" &&
		strings.TrimSpace(d.SCU.ControlUnitInvoiceNo) != "" &&
		strings.TrimSpace(d.SCU.InternalData) != "" &&
		strings.TrimSpace(d.SCU.ReceiptSignature) != "" &&
		strings.TrimSpace(d.SCU.DateBySCU) != "" &&
		strings.TrimSpace(d.SCU.VerificationURL) != ""
}

// ValidateForTaxInvoice returns an error if the receipt lacks complete SCU evidence.
func (d ReceiptData) ValidateForTaxInvoice() error {
	if !d.HasCompleteSCU() {
		return errors.New("tax invoice requires complete KRA SCU evidence (CU number, CU invoice no, internal data, signature, SCU time, QR URL)")
	}
	return nil
}

func (d ReceiptData) displayTitle() string {
	if !d.HasCompleteSCU() && d.Kind == KindCreditNote {
		return "UNCONFIRMED CREDIT NOTE"
	}
	if !d.HasCompleteSCU() && d.Kind == KindReceipt {
		return "PAYMENT RECEIPT (NOT A TAX INVOICE)"
	}
	if d.Kind == "" {
		return string(KindReceipt)
	}
	return string(d.Kind)
}

func (d ReceiptData) fixtureLabel() string {
	if d.IsLocalFixture {
		return "LOCAL FIXTURE - SIMULATED eTIMS EVIDENCE"
	}
	if d.EvidenceSource == oscu.EvidenceSandbox {
		return "KRA SANDBOX - TEST EVIDENCE"
	}
	return ""
}
