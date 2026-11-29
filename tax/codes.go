// Package tax implements Kenyan KRA eTIMS OSCU v2.0 code classes, statutory tax
// calculators (VAT A-E, WHT, WHVAT, TOT, MRI, Excise, Tourism Levy, SEPT/DST,
// PAYE/NSSF/SHIF/Housing Levy, Import Duties, CIT, CGT), customizable tax policies,
// and an interactive Kenyan Tax Guide & supply classifier.
package tax

import (
	"fmt"
	"strings"
)

// TaxType represents KRA eTIMS Code Class 04 (Taxation Type).
type TaxType string

const (
	// TaxExempt (Code A): VAT-exempt supplies under First Schedule of VAT Act 2013. Rate 0%; input VAT NOT recoverable.
	TaxExempt TaxType = "A"
	// TaxStandard (Code B): Standard VAT rate (16%). Input VAT recoverable.
	TaxStandard TaxType = "B"
	// TaxZeroRated (Code C): Zero-rated supplies under Second Schedule of VAT Act 2013. Rate 0%; input VAT recoverable.
	TaxZeroRated TaxType = "C"
	// TaxNonVAT (Code D): Out-of-scope / Non-VAT supplies. Rate 0%.
	TaxNonVAT TaxType = "D"
	// TaxReduced (Code E): Special / Reduced rate (8% bucket in KRA OSCU Code Class 04).
	TaxReduced TaxType = "E"
)

// PaymentType represents KRA eTIMS Code Class 07 (Payment Method).
type PaymentType string

const (
	PaymentCash           PaymentType = "01"
	PaymentCredit         PaymentType = "02"
	PaymentCashAndCredit  PaymentType = "03"
	PaymentBankCheck      PaymentType = "04"
	PaymentCard           PaymentType = "05"
	PaymentMobileMoney    PaymentType = "06"
	PaymentOther          PaymentType = "07"
)

// ReceiptType represents KRA eTIMS Code Class 37 (Receipt Type).
type ReceiptType string

const (
	ReceiptSale       ReceiptType = "S"
	ReceiptCreditNote ReceiptType = "R"
)

// SalesType represents KRA eTIMS Code Class 14 (Sales Type).
type SalesType string

const (
	SalesNormal   SalesType = "N"
	SalesCopy     SalesType = "C"
	SalesTraining SalesType = "T"
	SalesProforma SalesType = "P"
)

// SalesStatus represents KRA eTIMS Code Class 11 (Sales / Invoice Status).
type SalesStatus string

const (
	SalesStatusWaitApprove SalesStatus = "01"
	SalesStatusApproved    SalesStatus = "02"
	SalesStatusCancelReq   SalesStatus = "03"
	SalesStatusCanceled    SalesStatus = "04"
	SalesStatusCreditNote  SalesStatus = "05"
	SalesStatusTransferred SalesStatus = "06"
)

// RefundReasonCode represents KRA eTIMS Code Class 32 (Credit Note / Refund Reason).
type RefundReasonCode string

const (
	RefundMissingQty       RefundReasonCode = "01"
	RefundMissingData      RefundReasonCode = "02"
	RefundDamaged          RefundReasonCode = "03"
	RefundWasted           RefundReasonCode = "04"
	RefundRawMatShortage   RefundReasonCode = "05"
	RefundRefund           RefundReasonCode = "06"
	RefundOther            RefundReasonCode = "07"
)

// StockIOType represents KRA eTIMS Code Class 12 (Stock In/Out Movement Type).
type StockIOType string

const (
	StockInImport          StockIOType = "01"
	StockInPurchase        StockIOType = "02"
	StockInReturn          StockIOType = "03"
	StockInMovement        StockIOType = "04"
	StockInProcessing      StockIOType = "05"
	StockInAdjustment      StockIOType = "06"
	StockOutSale           StockIOType = "11"
	StockOutReturn         StockIOType = "12"
	StockOutMovement       StockIOType = "13"
	StockOutProcessing     StockIOType = "14"
	StockOutDiscarding     StockIOType = "15"
	StockOutAdjustment     StockIOType = "16"
)

// ItemType represents KRA eTIMS Code Class 24 (Item Type).
type ItemType string

const (
	ItemTypeRawMaterial     ItemType = "1"
	ItemTypeFinishedProduct ItemType = "2"
	ItemTypeService         ItemType = "3"
)

// CodeEntry describes a single KRA eTIMS reference code.
type CodeEntry struct {
	CodeClass   string `json:"cdCls"`
	Code        string `json:"cd"`
	Name        string `json:"cdNm"`
	Description string `json:"cdDesc"`
	UserDfnCd1  string `json:"userDfnCd1,omitempty"`
}

// TaxTypeInfo provides metadata and receipt labels for a KRA VAT category.
type TaxTypeInfo struct {
	Code                TaxType `json:"code"`
	Name                string  `json:"name"`
	SummaryLabel        string  `json:"summary_label"`
	DefaultRateBps      int64   `json:"default_rate_bps"`
	DefaultRatePercent  string  `json:"default_rate_percent"`
	InputVATRecoverable bool    `json:"input_vat_recoverable"`
	LegalBasis          string  `json:"legal_basis"`
	Description         string  `json:"description"`
}

var taxTypeCatalog = map[TaxType]TaxTypeInfo{
	TaxExempt: {
		Code:                TaxExempt,
		Name:                "Exempt",
		SummaryLabel:        "Exempt (A) - Ex",
		DefaultRateBps:      0,
		DefaultRatePercent:  "0%",
		InputVATRecoverable: false,
		LegalBasis:          "VAT Act 2013, First Schedule",
		Description:         "VAT-exempt supplies (0% charged, input VAT cannot be claimed).",
	},
	TaxStandard: {
		Code:                TaxStandard,
		Name:                "General Rate (16%)",
		SummaryLabel:        "General Rate (B) - 16",
		DefaultRateBps:      1600,
		DefaultRatePercent:  "16%",
		InputVATRecoverable: true,
		LegalBasis:          "VAT Act 2013, Section 5(2)(b)",
		Description:         "Standard 16% VAT applied to general taxable goods and services.",
	},
	TaxZeroRated: {
		Code:                TaxZeroRated,
		Name:                "Zero Rate",
		SummaryLabel:        "Zero Rate (C) - 0",
		DefaultRateBps:      0,
		DefaultRatePercent:  "0%",
		InputVATRecoverable: true,
		LegalBasis:          "VAT Act 2013, Second Schedule",
		Description:         "Zero-rated taxable supplies (0% charged, input VAT IS recoverable).",
	},
	TaxNonVAT: {
		Code:                TaxNonVAT,
		Name:                "Non-VAT",
		SummaryLabel:        "Non-VAT (D) - Non-VAT",
		DefaultRateBps:      0,
		DefaultRatePercent:  "0%",
		InputVATRecoverable: false,
		LegalBasis:          "VAT Act 2013 (Out of Scope)",
		Description:         "Transactions outside the scope of VAT (e.g. non-VAT registered businesses, statutory levies, disbursements).",
	},
	TaxReduced: {
		Code:                TaxReduced,
		Name:                "Reduced Rate (8%)",
		SummaryLabel:        "Reduced Rate (E) - 8",
		DefaultRateBps:      800,
		DefaultRatePercent:  "8%",
		InputVATRecoverable: true,
		LegalBasis:          "KRA eTIMS Code Class 04 (Special / Legacy 8% Bucket)",
		Description:         "Special 8% VAT bucket retained in KRA OSCU Code Class 04 (note: petroleum moved to 16% under Finance Act 2023).",
	},
}

// LookupTaxTypeInfo returns metadata for a TaxType.
func LookupTaxTypeInfo(t TaxType) (TaxTypeInfo, bool) {
	info, ok := taxTypeCatalog[t]
	return info, ok
}

// AllTaxTypes returns all five KRA OSCU TaxType definitions in canonical A-E order.
func AllTaxTypes() []TaxTypeInfo {
	return []TaxTypeInfo{
		taxTypeCatalog[TaxExempt],
		taxTypeCatalog[TaxStandard],
		taxTypeCatalog[TaxZeroRated],
		taxTypeCatalog[TaxNonVAT],
		taxTypeCatalog[TaxReduced],
	}
}

// NormalizeTaxType resolves KRA codes ("A".."E") and common human aliases
// ("standard", "16%", "vat", "exempt", "zero-rated", "non-vat", "8%").
func NormalizeTaxType(raw string) (TaxType, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.NewReplacer("-", "_", " ", "_").Replace(s)
	switch s {
	case "A", "EXEMPT", "A_EXEMPT", "VAT_EXEMPT", "EX", "A_EX":
		return TaxExempt, nil
	case "B", "STANDARD", "GENERAL", "16", "16%", "VAT", "B_STANDARD", "B_STANDARD_16", "GENERAL_RATE":
		return TaxStandard, nil
	case "C", "ZERO", "ZERO_RATED", "ZERORATED", "0%", "C_ZERO", "C_ZERO_RATED":
		return TaxZeroRated, nil
	case "D", "NON_VAT", "NONVAT", "OUT_OF_SCOPE", "D_NON_VAT", "D_SPECIAL":
		return TaxNonVAT, nil
	case "E", "REDUCED", "8", "8%", "E_REDUCED", "E_OTHER":
		return TaxReduced, nil
	default:
		return "", fmt.Errorf("unknown KRA tax type %q (expected A=Exempt, B=16%% Standard, C=Zero-Rated, D=Non-VAT, E=8%%)", raw)
	}
}

// NormalizePaymentType resolves KRA payment type codes and common aliases (e.g. "mpesa", "cash", "card").
func NormalizePaymentType(raw string) (PaymentType, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	s = strings.NewReplacer("-", "_", " ", "_").Replace(s)
	switch s {
	case "", "01", "CASH":
		return PaymentCash, nil
	case "02", "CREDIT", "INVOICE", "ON_ACCOUNT":
		return PaymentCredit, nil
	case "03", "CASH_CREDIT", "CASH/CREDIT", "SPLIT":
		return PaymentCashAndCredit, nil
	case "04", "CHEQUE", "CHECK", "BANK_CHECK":
		return PaymentBankCheck, nil
	case "05", "CARD", "DEBIT_CARD", "CREDIT_CARD", "PESALINK", "BANK_TRANSFER":
		return PaymentCard, nil
	case "06", "MPESA", "M_PESA", "MOBILE", "MOBILE_MONEY", "AIRTEL", "AIRTEL_MONEY":
		return PaymentMobileMoney, nil
	case "07", "OTHER":
		return PaymentOther, nil
	default:
		return "", fmt.Errorf("unknown KRA payment type %q (expected 01..07 or cash/credit/cheque/card/mpesa/other)", raw)
	}
}

// NormalizeReceiptType resolves KRA receipt type codes ("S"=Sale, "R"=Refund/Credit Note).
func NormalizeReceiptType(raw string) (ReceiptType, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	switch s {
	case "", "S", "SALE", "INVOICE", "TAX_INVOICE":
		return ReceiptSale, nil
	case "R", "C", "REFUND", "CREDIT", "CREDIT_NOTE":
		return ReceiptCreditNote, nil
	default:
		return "", fmt.Errorf("unknown KRA receipt type %q (expected S=Sale or R=Credit Note)", raw)
	}
}

// NormalizeSalesType resolves KRA sales type codes ("N", "C", "T", "P").
func NormalizeSalesType(raw string) (SalesType, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	switch s {
	case "", "N", "NORMAL":
		return SalesNormal, nil
	case "C", "COPY":
		return SalesCopy, nil
	case "T", "TRAINING":
		return SalesTraining, nil
	case "P", "PROFORMA":
		return SalesProforma, nil
	default:
		return "", fmt.Errorf("unknown KRA sales type %q (expected N, C, T, or P)", raw)
	}
}

// NormalizeSalesStatus resolves KRA sales status codes ("01".."06").
func NormalizeSalesStatus(raw string) (SalesStatus, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	switch s {
	case "01", "WAIT", "PENDING":
		return SalesStatusWaitApprove, nil
	case "", "02", "APPROVED", "CONFIRMED":
		return SalesStatusApproved, nil
	case "03", "CANCEL_REQ":
		return SalesStatusCancelReq, nil
	case "04", "CANCELED", "CANCELLED":
		return SalesStatusCanceled, nil
	case "05", "CREDIT", "CREDIT_NOTE":
		return SalesStatusCreditNote, nil
	case "06", "TRANSFERRED":
		return SalesStatusTransferred, nil
	default:
		return "", fmt.Errorf("unknown KRA sales status %q (expected 01..06)", raw)
	}
}

// NormalizeRefundReason resolves KRA refund reason codes ("01".."07").
func NormalizeRefundReason(raw string) (RefundReasonCode, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	switch s {
	case "01", "MISSING_QTY", "MISSING_QUANTITY":
		return RefundMissingQty, nil
	case "02", "MISSING_DATA":
		return RefundMissingData, nil
	case "03", "DAMAGED":
		return RefundDamaged, nil
	case "04", "WASTED":
		return RefundWasted, nil
	case "05", "RAW_MATERIAL_SHORTAGE":
		return RefundRawMatShortage, nil
	case "", "06", "REFUND", "RETURN":
		return RefundRefund, nil
	case "07", "OTHER":
		return RefundOther, nil
	default:
		return "", fmt.Errorf("unknown KRA refund reason %q (expected 01..07)", raw)
	}
}

// NormalizeStockIOType resolves KRA stock movement codes ("01".."06", "11".."16").
func NormalizeStockIOType(raw string) (StockIOType, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	switch s {
	case "01", "02", "03", "04", "05", "06", "11", "12", "13", "14", "15", "16":
		return StockIOType(s), nil
	case "IMPORT":
		return StockInImport, nil
	case "PURCHASE":
		return StockInPurchase, nil
	case "SALE":
		return StockOutSale, nil
	case "ADJUST_IN":
		return StockInAdjustment, nil
	case "ADJUST_OUT":
		return StockOutAdjustment, nil
	default:
		return "", fmt.Errorf("unknown KRA stock IO type %q", raw)
	}
}

// NormalizeItemType resolves KRA item type codes ("1", "2", "3").
func NormalizeItemType(raw string) (ItemType, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	switch s {
	case "1", "01", "RAW", "RAW_MATERIAL":
		return ItemTypeRawMaterial, nil
	case "", "2", "02", "FINISHED", "PRODUCT", "GOODS":
		return ItemTypeFinishedProduct, nil
	case "3", "03", "SERVICE":
		return ItemTypeService, nil
	default:
		return "", fmt.Errorf("unknown KRA item type %q (expected 1=Raw Material, 2=Finished Product, 3=Service)", raw)
	}
}

// BuiltInCodeList returns standard KRA OSCU v2.0 reference codes for Code Classes
// 04, 07, 10, 11, 12, 14, 17, 24, 32, and 37.
func BuiltInCodeList() []CodeEntry {
	return []CodeEntry{
		// 04: Taxation Type
		{CodeClass: "04", Code: "A", Name: "Exempt", Description: "VAT Exempt (0%, no input claim)", UserDfnCd1: "0"},
		{CodeClass: "04", Code: "B", Name: "Standard 16%", Description: "General VAT Rate 16%", UserDfnCd1: "16"},
		{CodeClass: "04", Code: "C", Name: "Zero-Rated", Description: "Zero-Rated 0% (input claimable)", UserDfnCd1: "0"},
		{CodeClass: "04", Code: "D", Name: "Non-VAT", Description: "Out of VAT scope 0%", UserDfnCd1: "0"},
		{CodeClass: "04", Code: "E", Name: "Reduced 8%", Description: "Reduced VAT Rate 8%", UserDfnCd1: "8"},
		// 07: Payment Type
		{CodeClass: "07", Code: "01", Name: "Cash", Description: "Cash payment"},
		{CodeClass: "07", Code: "02", Name: "Credit", Description: "Credit / On Account"},
		{CodeClass: "07", Code: "03", Name: "Cash/Credit", Description: "Split Cash & Credit"},
		{CodeClass: "07", Code: "04", Name: "Bank Check", Description: "Cheque payment"},
		{CodeClass: "07", Code: "05", Name: "Debit & Credit Card", Description: "Card / Bank transfer"},
		{CodeClass: "07", Code: "06", Name: "Mobile Money", Description: "M-Pesa / Airtel Money"},
		{CodeClass: "07", Code: "07", Name: "Other", Description: "Other payment method"},
		// 10: Quantity Units
		{CodeClass: "10", Code: "U", Name: "Unit", Description: "Single unit / piece"},
		{CodeClass: "10", Code: "NO", Name: "Number", Description: "Number of items"},
		{CodeClass: "10", Code: "KG", Name: "Kilogram", Description: "Weight in kilograms"},
		{CodeClass: "10", Code: "G", Name: "Gram", Description: "Weight in grams"},
		{CodeClass: "10", Code: "L", Name: "Litre", Description: "Volume in litres"},
		{CodeClass: "10", Code: "ML", Name: "Millilitre", Description: "Volume in millilitres"},
		{CodeClass: "10", Code: "M", Name: "Metre", Description: "Length in metres"},
		{CodeClass: "10", Code: "SET", Name: "Set", Description: "Complete set"},
		{CodeClass: "10", Code: "HR", Name: "Hour", Description: "Service hours"},
		{CodeClass: "10", Code: "DAY", Name: "Day", Description: "Service days"},
		{CodeClass: "10", Code: "MON", Name: "Month", Description: "Monthly subscription"},
		{CodeClass: "10", Code: "KWH", Name: "Kilowatt-hour", Description: "Electrical energy"},
		// 11: Sales Status
		{CodeClass: "11", Code: "01", Name: "Wait for Approval", Description: "Pending approval"},
		{CodeClass: "11", Code: "02", Name: "Approved", Description: "Confirmed / Approved sale"},
		{CodeClass: "11", Code: "03", Name: "Cancel Requested", Description: "Cancellation requested"},
		{CodeClass: "11", Code: "04", Name: "Canceled", Description: "Cancelled transaction"},
		{CodeClass: "11", Code: "05", Name: "Credit Note Generated", Description: "Credited transaction"},
		{CodeClass: "11", Code: "06", Name: "Transferred", Description: "Transferred transaction"},
		// 12: Stock IO Type
		{CodeClass: "12", Code: "01", Name: "Import", Description: "Incoming stock from import"},
		{CodeClass: "12", Code: "02", Name: "Purchase", Description: "Incoming stock from local purchase"},
		{CodeClass: "12", Code: "03", Name: "Return (In)", Description: "Incoming stock from customer return"},
		{CodeClass: "12", Code: "04", Name: "Stock Movement (In)", Description: "Incoming branch transfer"},
		{CodeClass: "12", Code: "05", Name: "Processing (In)", Description: "Incoming manufactured stock"},
		{CodeClass: "12", Code: "06", Name: "Adjustment (In)", Description: "Positive stock adjustment"},
		{CodeClass: "12", Code: "11", Name: "Sale", Description: "Outgoing stock from sale"},
		{CodeClass: "12", Code: "12", Name: "Return (Out)", Description: "Outgoing stock return to supplier"},
		{CodeClass: "12", Code: "13", Name: "Stock Movement (Out)", Description: "Outgoing branch transfer"},
		{CodeClass: "12", Code: "14", Name: "Processing (Out)", Description: "Raw material consumed in processing"},
		{CodeClass: "12", Code: "15", Name: "Discarding", Description: "Damaged / expired write-off"},
		{CodeClass: "12", Code: "16", Name: "Adjustment (Out)", Description: "Negative stock adjustment"},
		// 14: Sales Type
		{CodeClass: "14", Code: "N", Name: "Normal", Description: "Normal fiscal sale"},
		{CodeClass: "14", Code: "C", Name: "Copy", Description: "Copy of fiscal receipt"},
		{CodeClass: "14", Code: "T", Name: "Training", Description: "Training mode receipt"},
		{CodeClass: "14", Code: "P", Name: "Proforma", Description: "Proforma invoice"},
		// 17: Package Units
		{CodeClass: "17", Code: "NT", Name: "Net", Description: "Unpackaged / net unit"},
		{CodeClass: "17", Code: "EA", Name: "Each", Description: "Individual item"},
		{CodeClass: "17", Code: "BX", Name: "Box", Description: "Boxed package"},
		{CodeClass: "17", Code: "CT", Name: "Carton", Description: "Carton"},
		{CodeClass: "17", Code: "BG", Name: "Bag", Description: "Bag"},
		{CodeClass: "17", Code: "BT", Name: "Bottle", Description: "Bottle"},
		{CodeClass: "17", Code: "PK", Name: "Packet", Description: "Packet"},
		{CodeClass: "17", Code: "DZ", Name: "Dozen", Description: "Dozen (12 units)"},
		// 24: Item Type
		{CodeClass: "24", Code: "1", Name: "Raw Material", Description: "Raw material"},
		{CodeClass: "24", Code: "2", Name: "Finished Product", Description: "Finished goods"},
		{CodeClass: "24", Code: "3", Name: "Service", Description: "Service"},
		// 32: Refund Reason
		{CodeClass: "32", Code: "01", Name: "Missing Quantity", Description: "Missing quantity"},
		{CodeClass: "32", Code: "02", Name: "Missing Data", Description: "Missing / incorrect invoice data"},
		{CodeClass: "32", Code: "03", Name: "Damaged", Description: "Damaged goods"},
		{CodeClass: "32", Code: "04", Name: "Wasted", Description: "Wasted / spoiled goods"},
		{CodeClass: "32", Code: "05", Name: "Raw Material Shortage", Description: "Raw material shortage"},
		{CodeClass: "32", Code: "06", Name: "Refund", Description: "Customer refund"},
		{CodeClass: "32", Code: "07", Name: "Other", Description: "Other credit note reason"},
		// 37: Receipt Type
		{CodeClass: "37", Code: "S", Name: "Sale", Description: "Sales tax invoice / receipt"},
		{CodeClass: "37", Code: "R", Name: "Credit Note", Description: "Refund / credit note"},
	}
}

// ResultCodeInfo describes a KRA eTIMS OSCU response resultCd.
type ResultCodeInfo struct {
	Code      string `json:"code"`
	Category  string `json:"category"`
	Meaning   string `json:"meaning"`
	Action    string `json:"action"`
	Retryable bool   `json:"retryable"`
}

var resultCodeCatalog = map[string]ResultCodeInfo{
	"000": {Code: "000", Category: "SUCCESS", Meaning: "Request succeeded", Action: "Validate SCU evidence and persist acceptance.", Retryable: false},
	"001": {Code: "001", Category: "NO_DATA", Meaning: "No search result / empty dataset", Action: "Treat as empty list on query endpoints; check error message on mutations.", Retryable: false},
	"891": {Code: "891", Category: "AUTH", Meaning: "Invalid or expired communication key (cmcKey)", Action: "Re-verify cmcKey or re-run /selectInitOsdcInfo.", Retryable: false},
	"892": {Code: "892", Category: "AUTH", Meaning: "Device serial or OSCU registration mismatch", Action: "Check tin, bhfId, and dvcSrlNo against eTIMS portal.", Retryable: false},
	"893": {Code: "893", Category: "AUTH", Meaning: "Communication signature / header validation failed", Action: "Verify tin, bhfId, and cmcKey headers match initialized device.", Retryable: false},
	"894": {Code: "894", Category: "AUTH", Meaning: "Device is inactive or suspended", Action: "Check device status on KRA eTIMS portal.", Retryable: false},
	"899": {Code: "899", Category: "AUTH", Meaning: "General OSCU security / authentication error", Action: "Inspect resultMsg and re-initialize device if needed.", Retryable: false},
	"900": {Code: "900", Category: "VALIDATION", Meaning: "Invalid JSON request format or missing required field", Action: "Fix request schema before retrying with the same invoice number.", Retryable: true},
	"901": {Code: "901", Category: "VALIDATION", Meaning: "Invalid taxpayer PIN or branch ID", Action: "Verify seller KRA PIN and branch bhfId.", Retryable: false},
	"902": {Code: "902", Category: "VALIDATION", Meaning: "Invalid item classification code (itemClsCd)", Action: "Sync /selectItemClsList and use an approved UNSPSC code.", Retryable: true},
	"903": {Code: "903", Category: "VALIDATION", Meaning: "Item code not registered in eTIMS", Action: "Register item via /saveItem before selling.", Retryable: true},
	"910": {Code: "910", Category: "ARITHMETIC", Meaning: "Taxable, tax, or total amount mismatch", Action: "Recompute line-level ROUND_HALF_UP totals and ensure header sums match.", Retryable: true},
	"911": {Code: "911", Category: "SEQUENCE", Meaning: "Duplicate invoice number (invcNo)", Action: "Do NOT reuse already-accepted invcNo; reconcile or allocate next sequence.", Retryable: false},
	"921": {Code: "921", Category: "INVENTORY", Meaning: "Insufficient stock balance for item", Action: "Post opening/incoming stock via /insertStockIO or /saveStockMaster.", Retryable: true},
	"922": {Code: "922", Category: "REFERENCE", Meaning: "Invalid original invoice reference (orgInvcNo) for credit note", Action: "Ensure orgInvcNo exists, is accepted, and has remaining creditable balance.", Retryable: false},
	"999": {Code: "999", Category: "SERVER", Meaning: "KRA eTIMS internal server error", Action: "Treat outcome as uncertain if sale was submitted; reconcile before resubmitting.", Retryable: false},
}

// LookupResultCode returns structured guidance for any KRA OSCU resultCd.
func LookupResultCode(code string) ResultCodeInfo {
	c := strings.TrimSpace(code)
	if info, ok := resultCodeCatalog[c]; ok {
		return info
	}
	if len(c) == 3 && c[0] == '8' {
		return ResultCodeInfo{Code: c, Category: "AUTH", Meaning: "OSCU authentication/device error", Action: "Verify tin, bhfId, dvcSrlNo, and cmcKey.", Retryable: false}
	}
	if len(c) == 3 && c[0] == '9' {
		return ResultCodeInfo{Code: c, Category: "VALIDATION", Meaning: "OSCU business/validation error", Action: "Inspect resultMsg and fix payload.", Retryable: true}
	}
	return ResultCodeInfo{Code: c, Category: "UNKNOWN", Meaning: "Unrecognized KRA result code", Action: "Inspect resultMsg and verify against KRA OSCU specification.", Retryable: false}
}
