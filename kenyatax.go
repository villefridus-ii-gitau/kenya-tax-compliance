// Package kenyatax is the single-import public API for Kenya Tax Compliance.
//
// Use it to calculate invoice totals, submit eTIMS OSCU transactions, or render
// receipts as PDF, HTML, thermal text, and ESC/POS. NewMemoryClient runs the
// local simulator. Production clients use registered devices and a durable
// SQL store. The repository's tax guide explains the bundled statutory presets.
//
//	import ktc "github.com/villefridus-ii-gitau/kenya-tax-compliance"
//
//	client, err := ktc.NewMemoryClient()
//	defer client.Close()
//	res, err := client.QuickInvoice(ctx, ktc.QuickInvoiceRequest{
//		Description: "Service : Zoho CPaaS",
//		PriceCents:  52200,
//		TaxType:     ktc.TaxStandard,
//		PriceMode:   ktc.PriceInclusive,
//		BuyerName:   "Test",
//	})
package kenyatax

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/api"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/audit"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/engine"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/money"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/receipt"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/redaction"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/routes"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
	sqlstore "github.com/villefridus-ii-gitau/kenya-tax-compliance/store/sql"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/taxhub"
)

// ---------------------------------------------------------------------------
// Type aliases for seamless interoperability with sub-packages.
// ---------------------------------------------------------------------------

type (
	Hub    = taxhub.TaxHub
	Config = taxhub.Config

	Money = money.Money
	Qty   = money.Qty

	TaxType                        = tax.TaxType
	PaymentType                    = tax.PaymentType
	ReceiptType                    = tax.ReceiptType
	SalesType                      = tax.SalesType
	SalesStatus                    = tax.SalesStatus
	RefundReasonCode               = tax.RefundReasonCode
	StockIOType                    = tax.StockIOType
	ItemType                       = tax.ItemType
	PriceMode                      = tax.PriceMode
	Policy                         = tax.Policy
	PriceInput                     = tax.PriceInput
	LineCalculation                = tax.LineCalculation
	InvoiceInput                   = tax.InvoiceInput
	InvoiceCalculation             = tax.InvoiceCalculation
	TaxSummaryRow                  = tax.TaxSummaryRow
	WHTCategory                    = tax.WHTCategory
	WHTCalculation                 = tax.WHTCalculation
	WHVATCalculation               = tax.WHVATCalculation
	TOTCalculation                 = tax.TOTCalculation
	MRICalculation                 = tax.MRICalculation
	ExciseInput                    = tax.ExciseInput
	ExciseCalculation              = tax.ExciseCalculation
	BettingGamingExciseInput       = tax.BettingGamingExciseInput
	BettingGamingExciseCalculation = tax.BettingGamingExciseCalculation
	TourismLevyCalc                = tax.TourismLevyCalculation
	SEPTCalculation                = tax.SEPTCalculation
	PAYEInput                      = tax.PAYEInput
	PAYECalculation                = tax.PAYECalculation
	CITCalculation                 = tax.CITCalculation
	ImportDutyInput                = tax.ImportDutyInput
	ImportDutyCalc                 = tax.ImportDutyCalculation
	TaxGuideEntry                  = tax.TaxGuideEntry
	ScheduleItem                   = tax.ScheduleItem
	TaxSuggestion                  = tax.TaxSuggestion
	ResultCodeInfo                 = tax.ResultCodeInfo

	Environment                = oscu.Environment
	EvidenceSource             = oscu.EvidenceSource
	OSCUTransport              = oscu.Transport
	OSCURejectionError         = oscu.RejectionError
	InitOsdcRequest            = oscu.InitOsdcRequest
	InitOsdcResponse           = oscu.InitOsdcResponse
	SaveItemRequest            = oscu.SaveItemRequest
	SaveSaleRequest            = oscu.SaveSaleRequest
	SaveSaleResponse           = oscu.SaveSaleResponse
	InsertPurchaseReq          = oscu.InsertPurchaseRequest
	InsertStockIOReq           = oscu.InsertStockIORequest
	SaveStockMasterReq         = oscu.SaveStockMasterRequest
	CodeListResponse           = oscu.CodeListResponse
	ItemClassListResponse      = oscu.ItemClassListResponse
	BranchListResponse         = oscu.BranchListResponse
	NoticeListResponse         = oscu.NoticeListResponse
	CustomerLookupResponse     = oscu.CustomerLookupResponse
	SaveBranchCustomerRequest  = oscu.SaveBranchCustomerRequest
	SaveBranchUserRequest      = oscu.SaveBranchUserRequest
	SaveBranchInsuranceRequest = oscu.SaveBranchInsuranceRequest
	ItemListResponse           = oscu.ItemListResponse
	SaveItemCompositionRequest = oscu.SaveItemCompositionRequest
	ImportItemListResponse     = oscu.ImportItemListResponse
	UpdateImportItemRequest    = oscu.UpdateImportItemRequest
	SalesListResponse          = oscu.SalesListResponse
	QuerySaleResponse          = oscu.QuerySaleResponse
	PurchaseSalesListResponse  = oscu.PurchaseSalesListResponse
	StockMoveListResponse      = oscu.StockMoveListResponse

	ReceiptData  = receipt.ReceiptData
	ReceiptLine  = receipt.ReceiptLine
	PartyInfo    = receipt.PartyInfo
	SCUInfo      = receipt.SCUInfo
	DocumentKind = receipt.DocumentKind

	SellerConfig      = store.SellerConfig
	FiscalDocument    = store.FiscalDocument
	DocumentStatus    = store.DocumentStatus
	DocumentType      = store.DocumentType
	Filter            = store.Filter
	Dialect           = sqlstore.Dialect
	ChainVerification = audit.ChainVerification

	Hooks             = engine.Hooks
	WebhookConfig     = engine.WebhookConfig
	InvoiceRequest    = engine.InvoiceRequest
	InvoiceResult     = engine.InvoiceResult
	CreditNoteRequest = engine.CreditNoteRequest
	ReconcileDecision = engine.ReconcileDecision
	ReadinessReport   = engine.ReadinessReport
	VATReturnReport   = engine.VATReturnReport

	RouteSpec     = routes.RouteSpec
	MountOptions  = api.MountOptions
	ServerOptions = api.ServerOptions
	Server        = api.Server
)

var (
	ErrNilClient            = errors.New("kenyatax client is not initialized")
	ErrUnsupportedTaxPeriod = tax.ErrUnsupportedTaxPeriod
	ErrInvalidKRAPIN        = money.ErrInvalidKRAPIN
	ErrInvalidKenyanPhone   = money.ErrInvalidKenyanPhone
	ErrBlindRetry           = engine.ErrBlindRetry
	ErrNotRetryable         = engine.ErrNotRetryable
	ErrOriginalNotAccepted  = engine.ErrOriginalNotAccepted
	ErrCreditExceedsBalance = engine.ErrCreditExceedsBalance
	ErrIdempotencyConflict  = engine.ErrIdempotencyConflict
	ErrDuplicateInvoice     = engine.ErrDuplicateInvoice
	ErrSubmissionPending    = engine.ErrSubmissionPending
	ErrSubmissionRejected   = engine.ErrSubmissionRejected
	ErrNotReconcilable      = engine.ErrNotReconcilable
	ErrDeviceNotInitialized = engine.ErrDeviceNotInitialized
	ErrInvalidWebhookSig    = engine.ErrInvalidWebhookSig
	ErrNotFound             = store.ErrNotFound
	ErrInvalidRequest       = engine.ErrInvalidRequest
	ErrNilEngine            = engine.ErrNilEngine
	ErrDisabled             = engine.ErrDisabled
	ErrWebhookNotConfigured = engine.ErrWebhookNotConfigured
	ErrCounterExhausted     = store.ErrCounterExhausted
	ErrOverflow             = money.ErrOverflow
	ErrInvalidDecimal       = money.ErrInvalidDecimal
	ErrInvalidCurrency      = money.ErrInvalidCurrency
)

const (
	TaxExempt    = tax.TaxExempt    // Code A: Exempt (0%, no input VAT)
	TaxStandard  = tax.TaxStandard  // Code B: Standard 16% VAT
	TaxZeroRated = tax.TaxZeroRated // Code C: Zero-Rated (0%, input VAT claimable)
	TaxNonVAT    = tax.TaxNonVAT    // Code D: Non-VAT (0%, out of scope)
	TaxReduced   = tax.TaxReduced   // Code E: Historical 8% VAT

	PriceExclusive = tax.PriceExclusive
	PriceInclusive = tax.PriceInclusive

	EnvDisabled   = oscu.EnvDisabled
	EnvLocal      = oscu.EnvLocal
	EnvSandbox    = oscu.EnvSandbox
	EnvProduction = oscu.EnvProduction

	DialectPostgres  = sqlstore.DialectPostgres
	DialectMySQL     = sqlstore.DialectMySQL
	DialectSQLite    = sqlstore.DialectSQLite
	DialectSQLServer = sqlstore.DialectSQLServer
	DialectOracle    = sqlstore.DialectOracle
)

// ---------------------------------------------------------------------------
// Stateless Pure Helpers (safe to call concurrently with zero setup)
// ---------------------------------------------------------------------------

func FromMajor(major float64) int64                { return money.FromMajor(major) }
func ToMajor(cents int64) float64                  { return money.ToMajor(cents) }
func Format(cents int64, currency string) string   { return money.Format(cents, currency) }
func FormatCompact(cents int64, cur string) string { return money.FormatCompact(cents, cur) }
func ValidateKRAPIN(pin string) error              { return money.ValidateKRAPIN(pin) }
func NormalizeKRAPIN(pin string) (string, error)   { return money.NormalizeKRAPIN(pin) }
func NormalizePhone(raw string) (string, error)    { return money.NormalizeKenyanPhone(raw) }
func NormalizeTaxType(raw string) (TaxType, error) { return tax.NormalizeTaxType(raw) }
func NormalizePaymentType(raw string) (PaymentType, error) {
	return tax.NormalizePaymentType(raw)
}
func NormalizePriceMode(raw string) (PriceMode, error) { return tax.NormalizePriceMode(raw) }
func NormalizeWHTCategory(raw string) (WHTCategory, error) {
	return tax.NormalizeWHTCategory(raw)
}
func NormalizeCurrencyCode(raw string) (string, error) { return money.NormalizeCurrencyCode(raw) }
func NormalizeEnvironment(raw string) (Environment, error) {
	return oscu.NormalizeEnvironment(raw)
}
func NormalizeDialect(raw string) (Dialect, error) { return sqlstore.NormalizeDialect(raw) }
func NormalizeReceiptFormat(raw string) (string, error) {
	return engine.NormalizeReceiptFormat(raw)
}
func DefaultPolicy() *Policy { return tax.DefaultPolicy() }
func CalculatePrice(in PriceInput) (*LineCalculation, error) {
	return tax.CalculatePrice(in)
}
func CalculateInvoice(in InvoiceInput) (*InvoiceCalculation, error) {
	return tax.CalculateInvoice(in)
}
func CalculateVAT(amountCents int64, tt TaxType, mode PriceMode) (taxable, vat, total int64, err error) {
	return tax.CalculateVAT(amountCents, tt, mode)
}
func CalculateWithholdingTax(grossCents int64, cat WHTCategory, resident bool) (*WHTCalculation, error) {
	return tax.CalculateWithholdingTax(grossCents, cat, resident)
}
func CalculateWithholdingVAT(taxableCents int64) (*WHVATCalculation, error) {
	return tax.CalculateWithholdingVAT(taxableCents)
}
func CalculateTurnoverTax(grossCents int64) (*TOTCalculation, error) {
	return tax.CalculateTurnoverTax(grossCents)
}
func CalculateMonthlyRentalIncome(grossCents int64) (*MRICalculation, error) {
	return tax.CalculateMonthlyRentalIncome(grossCents)
}
func CalculateExciseDuty(in ExciseInput) (*ExciseCalculation, error) {
	return tax.CalculateExciseDuty(in)
}

// CalculateBettingGamingExcise applies deposit excise for the transaction date.
func CalculateBettingGamingExcise(in BettingGamingExciseInput) (*BettingGamingExciseCalculation, error) {
	return tax.CalculateBettingGamingExcise(in)
}
func CalculateTourismLevy(amountCents int64, includeVAT bool, mode PriceMode) (*TourismLevyCalc, error) {
	return tax.CalculateTourismLevy(amountCents, includeVAT, mode)
}
func CalculateSEPT(grossCents int64) (*SEPTCalculation, error) {
	return tax.CalculateSEPT(grossCents)
}
func CalculatePAYE(in PAYEInput) (*PAYECalculation, error) {
	return tax.CalculatePAYE(in)
}

// CalculatePAYEForMonth estimates cash-salary payroll for a resident in YYYY-MM.
func CalculatePAYEForMonth(in PAYEInput, payrollMonth string) (*PAYECalculation, error) {
	return tax.CalculatePAYEForMonth(in, payrollMonth)
}

// CalculateCITForYear applies the general corporation tax rate for an income year.
func CalculateCITForYear(taxableProfitCents int64, resident bool, incomeYear int) (*CITCalculation, error) {
	return tax.CalculateCITForYear(taxableProfitCents, resident, incomeYear)
}
func CalculateImportDuties(in ImportDutyInput) (*ImportDutyCalc, error) {
	return tax.CalculateImportDuties(in)
}
func SuggestTax(query string) []TaxSuggestion         { return tax.SuggestTax(query) }
func AllTaxGuides() []TaxGuideEntry                   { return tax.AllTaxGuides() }
func GetTaxGuide(code string) (*TaxGuideEntry, error) { return tax.GetTaxGuide(code) }
func VATScheduleItems(tt TaxType) []ScheduleItem      { return tax.VATScheduleItems(tt) }
func LookupResultCode(code string) ResultCodeInfo     { return tax.LookupResultCode(code) }
func RenderPDF(d ReceiptData) ([]byte, error)         { return receipt.RenderPDF(d) }
func RenderHTML(d ReceiptData) (string, error)        { return receipt.RenderHTML(d) }
func RenderThermal(d ReceiptData, cols int) (string, error) {
	return receipt.RenderThermalText(d, cols)
}
func RenderESCPOS(d ReceiptData, cols int) ([]byte, error) {
	return receipt.RenderESCPOS(d, cols)
}
func GenerateQRPNG(payload string, sizePx int) ([]byte, error) {
	return receipt.GenerateQRPNG(payload, sizePx)
}
func GenerateQRSVG(payload string, modulePx int) (string, error) {
	return receipt.GenerateQRSVG(payload, modulePx)
}
func RedactString(s string) string { return redaction.RedactString(s) }
func Mount(mux *http.ServeMux, hub *Hub, opts MountOptions) (*Server, error) {
	return api.Mount(mux, hub, opts)
}

// ---------------------------------------------------------------------------
// Stateful Client Facade
// ---------------------------------------------------------------------------

// Client is the single-entry facade for stateful KRA eTIMS OSCU & tax compliance flows.
type Client struct {
	Hub *Hub
}

// New creates a Client from a full Config.
func New(ctx context.Context, cfg Config) (*Client, error) {
	hub, err := taxhub.New(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return &Client{Hub: hub}, nil
}

// NewMemoryClient creates a zero-config in-memory Client backed by the local KRA OSCU simulator,
// with a pre-configured demo seller so QuickInvoice works immediately.
func NewMemoryClient() (*Client, error) {
	hub, err := taxhub.NewMemoryHub()
	if err != nil {
		return nil, err
	}
	_, err = hub.Engine.ConfigureSeller(context.Background(), SellerConfig{
		LegalName:    "DEMO KENYA MERCHANT LTD",
		TradingName:  "DEMO MERCHANT",
		TIN:          "P052296195S",
		BranchID:     "00",
		DeviceSerial: "KRASW0001",
		Address:      "Muthangari Drive, Westlands",
		City:         "Nairobi",
		PostalCode:   "00100",
		Country:      "Kenya",
	})
	if err != nil {
		_ = hub.Close()
		return nil, err
	}
	return &Client{Hub: hub}, nil
}

func (c *Client) ok() bool {
	return c != nil && c.Hub != nil && c.Hub.Engine != nil
}

func (c *Client) Close() error {
	if !c.ok() {
		return ErrNilClient
	}
	return c.Hub.Close()
}

func (c *Client) ConfigureSeller(ctx context.Context, s SellerConfig) (*SellerConfig, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.ConfigureSeller(ctx, s)
}

func (c *Client) InitializeDevice(ctx context.Context, tenantID string) (*InitOsdcResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.InitializeDevice(ctx, tenantID)
}

func (c *Client) Readiness(ctx context.Context, tenantID string) (*ReadinessReport, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.Readiness(ctx, tenantID)
}

// QuickInvoiceRequest is the simplest way to issue a KRA fiscal invoice from a price + tax type.
type QuickInvoiceRequest struct {
	TenantID       string
	IdempotencyKey string
	ItemCode       string
	Description    string
	PriceCents     int64
	Quantity       int64
	TaxType        TaxType
	PriceMode      PriceMode
	PaymentMethod  string
	Paid           bool
	BuyerName      string
	BuyerPIN       string
	PONumber       string
}

// QuickInvoice calculates tax, submits to KRA OSCU, and returns the print-ready ReceiptData.
func (c *Client) QuickInvoice(ctx context.Context, req QuickInvoiceRequest) (*InvoiceResult, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	qty := req.Quantity
	if qty == 0 {
		qty = 1
	}
	var paidCents int64
	if req.Paid {
		calc, err := c.Hub.Policy.CalculatePrice(PriceInput{
			UnitPriceCents: req.PriceCents, Quantity: qty, TaxType: req.TaxType, PriceMode: req.PriceMode,
		})
		if err != nil {
			return nil, err
		}
		paidCents = calc.TotalCents
	}
	return c.Hub.Engine.CreateInvoice(ctx, InvoiceRequest{
		TenantID:         req.TenantID,
		IdempotencyKey:   req.IdempotencyKey,
		PaymentMethod:    req.PaymentMethod,
		PaymentMadeCents: paidCents,
		PONumber:         req.PONumber,
		Buyer:            PartyInfo{LegalName: req.BuyerName, PIN: req.BuyerPIN},
		Lines: []PriceInput{{
			ItemCode:       req.ItemCode,
			Description:    req.Description,
			UnitPriceCents: req.PriceCents,
			Quantity:       qty,
			TaxType:        req.TaxType,
			PriceMode:      req.PriceMode,
		}},
	})
}

func (c *Client) CreateInvoice(ctx context.Context, req InvoiceRequest) (*InvoiceResult, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.CreateInvoice(ctx, req)
}

func (c *Client) IssueCreditNote(ctx context.Context, req CreditNoteRequest) (*InvoiceResult, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.IssueCreditNote(ctx, req)
}

func (c *Client) RenderReceipt(ctx context.Context, tenantID, docID, format string) ([]byte, string, error) {
	if !c.ok() {
		return nil, "", ErrNilClient
	}
	return c.Hub.Engine.RenderReceipt(ctx, tenantID, docID, format)
}

func (c *Client) RetryDocument(ctx context.Context, tenantID, docID string) (*InvoiceResult, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.RetryDocument(ctx, tenantID, docID)
}

func (c *Client) ReconcileDocument(ctx context.Context, dec ReconcileDecision) (*FiscalDocument, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.ReconcileDocument(ctx, dec)
}

func (c *Client) VATReturnSummary(ctx context.Context, tenantID string, from, to *time.Time) (*VATReturnReport, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.VATReturnSummary(ctx, tenantID, from, to)
}

func (c *Client) RegisterItem(ctx context.Context, tenantID string, req SaveItemRequest) (*oscu.BaseResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.RegisterItem(ctx, tenantID, req)
}

func (c *Client) RecordPurchase(ctx context.Context, tenantID string, req InsertPurchaseReq) (*oscu.BaseResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.RecordPurchase(ctx, tenantID, req)
}

func (c *Client) RecordStockIO(ctx context.Context, tenantID string, req InsertStockIOReq) (*oscu.BaseResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.RecordStockIO(ctx, tenantID, req)
}

func (c *Client) ProcessInboundCallback(ctx context.Context, tenantID string, body []byte, sig string) error {
	if !c.ok() {
		return ErrNilClient
	}
	return c.Hub.Engine.ProcessInboundCallback(ctx, tenantID, body, sig)
}

func (c *Client) VerifyAuditChain(ctx context.Context, tenantID string) (*ChainVerification, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Audit.VerifyChain(ctx, tenantID)
}

func (c *Client) SyncCodes(ctx context.Context, tenantID, lastReqDt string) (*CodeListResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.SyncCodes(ctx, tenantID, lastReqDt)
}

func (c *Client) SyncItemClasses(ctx context.Context, tenantID, lastReqDt string) (*ItemClassListResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.SyncItemClasses(ctx, tenantID, lastReqDt)
}

func (c *Client) ListBranches(ctx context.Context, tenantID, lastReqDt string) (*BranchListResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.ListBranches(ctx, tenantID, lastReqDt)
}

func (c *Client) ListNotices(ctx context.Context, tenantID, lastReqDt string) (*NoticeListResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.ListNotices(ctx, tenantID, lastReqDt)
}

func (c *Client) VerifyCustomerPIN(ctx context.Context, tenantID, customerPIN string) (*CustomerLookupResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.VerifyCustomerPIN(ctx, tenantID, customerPIN)
}

func (c *Client) SaveBranchCustomer(ctx context.Context, tenantID string, req SaveBranchCustomerRequest) (*oscu.BaseResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.SaveBranchCustomer(ctx, tenantID, req)
}

func (c *Client) SaveBranchUser(ctx context.Context, tenantID string, req SaveBranchUserRequest) (*oscu.BaseResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.SaveBranchUser(ctx, tenantID, req)
}

func (c *Client) SaveBranchInsurance(ctx context.Context, tenantID string, req SaveBranchInsuranceRequest) (*oscu.BaseResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.SaveBranchInsurance(ctx, tenantID, req)
}

func (c *Client) ListItems(ctx context.Context, tenantID, lastReqDt string) (*ItemListResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.ListItems(ctx, tenantID, lastReqDt)
}

func (c *Client) SaveItemComposition(ctx context.Context, tenantID string, req SaveItemCompositionRequest) (*oscu.BaseResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.SaveItemComposition(ctx, tenantID, req)
}

func (c *Client) ListImportItems(ctx context.Context, tenantID, lastReqDt string) (*ImportItemListResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.ListImportItems(ctx, tenantID, lastReqDt)
}

func (c *Client) UpdateImportItem(ctx context.Context, tenantID string, req UpdateImportItemRequest) (*oscu.BaseResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.UpdateImportItem(ctx, tenantID, req)
}

func (c *Client) FetchSalesList(ctx context.Context, tenantID, lastReqDt string) (*SalesListResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.FetchSalesList(ctx, tenantID, lastReqDt)
}

func (c *Client) QuerySaleRecovery(ctx context.Context, invoiceNumber int64) (*QuerySaleResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.QuerySaleRecovery(ctx, invoiceNumber)
}

func (c *Client) FetchSupplierPurchases(ctx context.Context, tenantID, lastReqDt string) (*PurchaseSalesListResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.FetchSupplierPurchases(ctx, tenantID, lastReqDt)
}

func (c *Client) ListStockMovements(ctx context.Context, tenantID, lastReqDt string) (*StockMoveListResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.ListStockMovements(ctx, tenantID, lastReqDt)
}

func (c *Client) SyncStockMaster(ctx context.Context, tenantID string, req SaveStockMasterReq) (*oscu.BaseResponse, error) {
	if !c.ok() {
		return nil, ErrNilClient
	}
	return c.Hub.Engine.SyncStockMaster(ctx, tenantID, req)
}
