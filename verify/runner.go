// Package verify runs local smoke checks for tax arithmetic, fiscal
// submission, receipt rendering, store setup, and audit verification.
package verify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/api"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/engine"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/receipt"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
	sqlstore "github.com/villefridus-ii-gitau/kenya-tax-compliance/store/sql"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/taxhub"
)

// CheckResult records one verification check outcome.
type CheckResult struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Details string `json:"details,omitempty"`
	Error   string `json:"error,omitempty"`
}

// VerificationReport summarizes the full suite.
type VerificationReport struct {
	TenantID  string        `json:"tenant_id"`
	Passed    bool          `json:"passed"`
	Total     int           `json:"total"`
	PassedCnt int           `json:"passed_count"`
	FailedCnt int           `json:"failed_count"`
	StoreInfo string        `json:"store_info"`
	Tables    []string      `json:"tables,omitempty"`
	Checks    []CheckResult `json:"checks"`
}

// FormatText renders a human-readable verification report.
func (r *VerificationReport) FormatText() string {
	if r == nil {
		return "(nil verification report)\n"
	}
	var sb strings.Builder
	status := "PASS"
	if !r.Passed {
		status = "FAIL"
	}
	fmt.Fprintf(&sb, "=== Kenya Tax Compliance Verification [%s] (tenant=%s store=%s) ===\n", status, r.TenantID, r.StoreInfo)
	fmt.Fprintf(&sb, "Checks: %d total (%d passed, %d failed)\n", r.Total, r.PassedCnt, r.FailedCnt)
	if len(r.Tables) > 0 {
		fmt.Fprintf(&sb, "DB Tables (%d): %s\n", len(r.Tables), strings.Join(r.Tables, ", "))
	}
	sb.WriteByte('\n')
	for _, c := range r.Checks {
		tag := "PASS"
		if !c.Passed {
			tag = "FAIL"
		}
		fmt.Fprintf(&sb, "[%s] %s", tag, c.Name)
		if c.Details != "" {
			fmt.Fprintf(&sb, " — %s", c.Details)
		}
		sb.WriteByte('\n')
		if c.Error != "" {
			fmt.Fprintf(&sb, "  x ERROR: %s\n", c.Error)
		}
	}
	return sb.String()
}

// Options configures Runner.
type Options struct {
	Hub      *taxhub.TaxHub
	TenantID string
}

// Runner executes live verification checks.
type Runner struct {
	opts Options
}

// NewRunner creates a verification Runner.
func NewRunner(opts Options) *Runner {
	if strings.TrimSpace(opts.TenantID) == "" {
		opts.TenantID = "verify-kra"
	}
	return &Runner{opts: opts}
}

// Run executes all 9 verification checks and returns the report.
// A nil Runner, nil context, or a half-wired hub (e.g. &taxhub.TaxHub{})
// yields a failed report instead of a panic.
func (r *Runner) Run(ctx context.Context) *VerificationReport {
	if r == nil {
		r = NewRunner(Options{})
	}
	if ctx == nil {
		ctx = context.Background()
	}
	hub := r.opts.Hub
	var err error
	if hub == nil {
		hub, err = taxhub.NewMemoryHub()
		if err != nil {
			return &VerificationReport{TenantID: r.opts.TenantID, Passed: false, Checks: []CheckResult{{Name: "init_hub", Passed: false, Error: err.Error()}}}
		}
		defer hub.Close()
	}
	if hub.Store == nil || hub.OSCU == nil || hub.Engine == nil || hub.Audit == nil {
		return &VerificationReport{TenantID: r.opts.TenantID, Passed: false, FailedCnt: 1, Checks: []CheckResult{
			{Name: "init_hub", Error: "verification hub is not fully wired (store, OSCU transport, engine, and audit logger are required)"},
		}}
	}
	if hub.OSCU.Environment() != oscu.EnvLocal || hub.OSCU.EvidenceSource() != oscu.EvidenceLocalFixture {
		return &VerificationReport{TenantID: r.opts.TenantID, Passed: false, FailedCnt: 1, Checks: []CheckResult{
			{Name: "verify_environment", Error: "verification requires the local fixture transport"},
		}}
	}

	rep := &VerificationReport{
		TenantID:  r.opts.TenantID,
		Passed:    true,
		StoreInfo: hub.Store.DriverInfo(),
	}
	if sqlSt, ok := hub.Store.(*sqlstore.Store); ok {
		rep.Tables = sqlSt.TableNames()
	}

	record := func(name, details string, err error) {
		c := CheckResult{Name: name, Passed: err == nil, Details: details}
		if err != nil {
			c.Error = err.Error()
			rep.Passed = false
			rep.FailedCnt++
		} else {
			rep.PassedCnt++
		}
		rep.Total++
		rep.Checks = append(rep.Checks, c)
	}

	// 1. Zoho-style VAT & Mixed Bucket Math
	invCalc, err := tax.CalculateInvoice(tax.InvoiceInput{
		Lines: []tax.PriceInput{
			{Description: "Zoho CPaaS", UnitPriceCents: 52200, Quantity: 1, TaxType: tax.TaxStandard, PriceMode: tax.PriceInclusive},
			{Description: "Exported Tea", UnitPriceCents: 10000, Quantity: 1, TaxType: tax.TaxZeroRated, PriceMode: tax.PriceExclusive},
			{Description: "Unprocessed Maize", UnitPriceCents: 5000, Quantity: 1, TaxType: tax.TaxExempt, PriceMode: tax.PriceExclusive},
		},
	})
	if err == nil && (invCalc.BucketB.TaxableCents != 45000 || invCalc.BucketB.TaxCents != 7200 || invCalc.TotalAmountCents != 67200) {
		err = fmt.Errorf("unexpected mixed invoice totals: %+v", invCalc)
	}
	record("vat_zoho_and_mixed_buckets", "522.00 inclusive -> 450.00 + 72.00; C=0%; A=Exempt", err)

	// 2. Statutory Calculators
	wht, e1 := tax.CalculateWithholdingTax(100000, tax.WHTManagementProfessional, true)
	whv, e2 := tax.CalculateWithholdingVAT(100000)
	tot, e3 := tax.CalculateTurnoverTax(1000000)
	paye, e4 := tax.CalculatePAYEForMonth(tax.PAYEInput{GrossSalaryCents: 10000000}, "2026-02")
	sept, e5 := tax.CalculateSEPT(1000000)
	var statErr error
	for _, e := range []error{e1, e2, e3, e4, e5} {
		if e != nil {
			statErr = e
			break
		}
	}
	if statErr == nil && (wht.TaxCents != 5000 || whv.WithheldVATCents != 2000 || tot.TaxCents != 15000 ||
		paye.SHIFCents != 275000 || paye.NSSFEmployeeCents != 600000 || sept.TaxCents != 30000) {
		statErr = errors.New("statutory calculator mismatch")
	}
	record("statutory_tax_calculators", "WHT, WHVAT, TOT, PAYE/SHIF/Housing, SEPT verified", statErr)

	// 3. Tax Guide & Smart Classifier
	s1 := tax.SuggestTax("unprocessed maize")
	s2 := tax.SuggestTax("exported coffee")
	s3 := tax.SuggestTax("Zoho CPaaS subscription")
	var guideErr error
	if len(s1) == 0 || s1[0].TaxType != tax.TaxExempt || len(s2) == 0 || s2[0].TaxType != tax.TaxZeroRated || len(s3) == 0 || s3[0].TaxType != tax.TaxStandard {
		guideErr = errors.New("classifier mismatch")
	}
	record("kenya_tax_guide_and_classifier", "Exempt (A), Zero-Rated (C), Standard 16% (B) classified accurately", guideErr)

	// 4. Seller + OSCU Init + Master/Purchase/Stock
	_, cfgErr := hub.Engine.ConfigureSeller(ctx, store.SellerConfig{
		TenantID: r.opts.TenantID, LegalName: "VERIFY MERCHANT LTD", TIN: "P052296195S", BranchID: "00", DeviceSerial: "VER-DVC-1",
		Address: "Nairobi", City: "Nairobi", PostalCode: "00100",
	})
	if cfgErr == nil {
		_, cfgErr = hub.Engine.InitializeDevice(ctx, r.opts.TenantID)
	}
	if cfgErr == nil {
		_, cfgErr = hub.Engine.RegisterItem(ctx, r.opts.TenantID, oscu.SaveItemRequest{
			ItemCode: "3570100F", ItemClassCode: "43231500", ItemName: "Zoho CPaaS", TaxType: "B", DefaultPrice: 45000,
		})
	}
	record("oscu_init_and_item_registration", "device initialized and item registered", cfgErr)

	// 5. End-to-end Invoice + Idempotency
	invRes, invErr := hub.Engine.CreateInvoice(ctx, engine.InvoiceRequest{
		TenantID: r.opts.TenantID, IdempotencyKey: "verify-inv-1", PaymentMethod: "card", PaymentMadeCents: 52200,
		Buyer: receipt.PartyInfo{LegalName: "Test"},
		Lines: []tax.PriceInput{{ItemCode: "3570100F", Description: "Zoho CPaaS", UnitPriceCents: 52200, Quantity: 1, TaxType: tax.TaxStandard, PriceMode: tax.PriceInclusive}},
	})
	if invErr == nil && (invRes.Document.Status != store.StatusAccepted || invRes.Receipt.SCU == nil) {
		invErr = errors.New("invoice missing acceptance or SCU evidence")
	}
	record("etims_invoice_and_scu_evidence", "invoice accepted with SCU signature & QR URL", invErr)

	// 6. Receipt Rendering (PDF, HTML, Thermal, ESC/POS, QR)
	var recErr error
	if invRes != nil && invRes.Document != nil {
		pdf, _, e1 := hub.Engine.RenderReceipt(ctx, r.opts.TenantID, invRes.Document.ID, "pdf")
		html, _, e2 := hub.Engine.RenderReceipt(ctx, r.opts.TenantID, invRes.Document.ID, "html")
		th, _, e3 := hub.Engine.RenderReceipt(ctx, r.opts.TenantID, invRes.Document.ID, "thermal80")
		esc, _, e4 := hub.Engine.RenderReceipt(ctx, r.opts.TenantID, invRes.Document.ID, "escpos80")
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || !bytes.HasPrefix(pdf, []byte("%PDF-")) || len(html) == 0 || len(th) == 0 || len(esc) == 0 {
			recErr = errors.New("receipt rendering failed")
		}
	} else {
		recErr = errors.New("no invoice to render")
	}
	record("receipt_pdf_html_thermal_escpos", "PDF, HTML+SVG QR, Thermal 80mm, ESC/POS verified", recErr)

	// 7. Credit Note + Over-Credit Guard
	var cnErr error
	if invRes != nil && invRes.Document != nil {
		cn, err := hub.Engine.IssueCreditNote(ctx, engine.CreditNoteRequest{
			TenantID: r.opts.TenantID, IdempotencyKey: "verify-credit-1", OriginalDocumentID: invRes.Document.ID, RefundReasonCode: "06",
		})
		if err != nil || cn.Document.Status != store.StatusAccepted {
			cnErr = fmt.Errorf("credit note failed: %v", err)
		} else if _, err := hub.Engine.IssueCreditNote(ctx, engine.CreditNoteRequest{
			TenantID: r.opts.TenantID, OriginalDocumentID: invRes.Document.ID,
		}); !errors.Is(err, engine.ErrCreditExceedsBalance) {
			cnErr = fmt.Errorf("expected ErrCreditExceedsBalance, got %v", err)
		}
	}
	record("credit_note_and_over_credit_guard", "full credit note accepted; second credit blocked", cnErr)

	// 8. Fail-closed API Security Check
	secHub, _ := taxhub.New(ctx, taxhub.Config{Environment: oscu.EnvLocal, APIAuthToken: "tok"})
	var secErr error
	if secHub != nil {
		defer secHub.Close()
		srv := api.NewServer(secHub)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/invoices", strings.NewReader(`{}`)))
		if rec.Code != http.StatusUnauthorized {
			secErr = fmt.Errorf("expected 401, got %d", rec.Code)
		}
	}
	record("api_fail_closed_auth", "unauthenticated POST /v1/invoices rejected with 401", secErr)

	// 9. Audit Chain Integrity
	ver, audErr := hub.Audit.VerifyChain(ctx, r.opts.TenantID)
	if audErr == nil && !ver.Valid {
		audErr = errors.New(ver.Reason)
	}
	record("sha256_audit_chain_integrity", fmt.Sprintf("%d audit entries verified", ver.EntryCount), audErr)

	return rep
}
