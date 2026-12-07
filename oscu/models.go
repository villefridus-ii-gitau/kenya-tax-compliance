// Package oscu implements the complete Kenya Revenue Authority (KRA) eTIMS
// Online Sales Control Unit (OSCU) v2.0 system-to-system API specification,
// including all 21 endpoints, hardened HTTP transport, and a stateful local simulator.
package oscu

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/fuzzy"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/money"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
)

// Environment selects the KRA OSCU target environment.
type Environment string

const (
	EnvDisabled   Environment = "DISABLED"
	EnvLocal      Environment = "LOCAL"
	EnvSandbox    Environment = "SANDBOX"
	EnvProduction Environment = "PRODUCTION"
)

var environmentAliases = map[string]Environment{
	"": EnvDisabled, "disabled": EnvDisabled, "disable": EnvDisabled, "off": EnvDisabled, "none": EnvDisabled,
	"local": EnvLocal, "localhost": EnvLocal, "simulator": EnvLocal, "sim": EnvLocal,
	"dev": EnvLocal, "development": EnvLocal, "fixture": EnvLocal, "localfixture": EnvLocal,
	"sandbox": EnvSandbox, "sbx": EnvSandbox, "staging": EnvSandbox, "stage": EnvSandbox, "uat": EnvSandbox,
	"production": EnvProduction, "prod": EnvProduction, "live": EnvProduction,
}

// NormalizeEnvironment resolves environment names case- and
// separator-insensitively ("production", "Sandbox", "prod", "LOCAL") plus
// unambiguous misspellings ("sanddbox"). Empty means DISABLED, matching
// NewHTTPClient's default. Unknown values error with a suggestion instead
// of silently selecting an environment the caller did not ask for.
func NormalizeEnvironment(raw string) (Environment, error) {
	key := fuzzy.Key(raw)
	if env, ok := environmentAliases[key]; ok {
		return env, nil
	}
	if len([]rune(key)) >= 4 {
		bestDist := 3
		var winners map[Environment]bool
		for k, env := range environmentAliases {
			if k == "" || len([]rune(k)) < 4 {
				continue
			}
			if d := fuzzy.Levenshtein(key, k); d < bestDist {
				bestDist, winners = d, map[Environment]bool{env: true}
			} else if d == bestDist && winners != nil {
				winners[env] = true
			}
		}
		if len(winners) == 1 {
			for env := range winners {
				return env, nil
			}
		}
	}
	return "", fmt.Errorf("unknown OSCU environment %q (expected DISABLED, LOCAL, SANDBOX, or PRODUCTION)%s",
		raw, fuzzy.DidYouMean(raw, []string{"DISABLED", "LOCAL", "SANDBOX", "PRODUCTION"}))
}

var evidenceSourceAliases = map[string]EvidenceSource{
	"": EvidenceNone, "none": EvidenceNone, "off": EvidenceNone, "disabled": EvidenceNone,
	"provider": EvidenceProvider, "production": EvidenceProvider, "live": EvidenceProvider, "kra": EvidenceProvider,
	"localfixture": EvidenceLocalFixture, "local": EvidenceLocalFixture, "simulator": EvidenceLocalFixture,
	"fixture": EvidenceLocalFixture,
	"sandbox": EvidenceSandbox, "sbx": EvidenceSandbox, "staging": EvidenceSandbox,
	"operator": EvidenceOperator, "manual": EvidenceOperator, "operatoraccepted": EvidenceOperator,
}

// NormalizeEvidenceSource resolves evidence provenance labels
// case-insensitively ("local", "simulator", "production"), plus
// unambiguous misspellings. Unknown values error; callers must not guess
// a provenance stronger than the one supplied.
func NormalizeEvidenceSource(raw string) (EvidenceSource, error) {
	key := fuzzy.Key(raw)
	if src, ok := evidenceSourceAliases[key]; ok {
		return src, nil
	}
	if len([]rune(key)) >= 5 {
		bestDist := 2
		var winners map[EvidenceSource]bool
		for k, src := range evidenceSourceAliases {
			if len([]rune(k)) < 5 {
				continue
			}
			if d := fuzzy.Levenshtein(key, k); d < bestDist {
				bestDist, winners = d, map[EvidenceSource]bool{src: true}
			} else if d == bestDist && winners != nil {
				winners[src] = true
			}
		}
		if len(winners) == 1 {
			for src := range winners {
				return src, nil
			}
		}
	}
	return "", fmt.Errorf("unknown evidence source %q (expected NONE, PROVIDER, LOCAL_FIXTURE, SANDBOX, or OPERATOR)%s",
		raw, fuzzy.DidYouMean(raw, []string{"NONE", "PROVIDER", "LOCAL_FIXTURE", "SANDBOX", "OPERATOR"}))
}

const (
	SandboxBaseURL      = "https://etims-api-sbx.kra.go.ke/etims-api"
	ProductionBaseURL   = "https://etims-api.kra.go.ke/etims-api"
	SandboxVerifyURL    = "https://etims-sbx.kra.go.ke/common/link/etims/receipt/indexEtimsReceiptData"
	ProductionVerifyURL = "https://etims.kra.go.ke/common/link/etims/receipt/indexEtimsReceiptData"

	ResultSuccess = "000"
	ResultNoData  = "001"
)

// All 21 KRA eTIMS OSCU v2.0 endpoint paths.
const (
	PathSelectInitOsdcInfo          = "/selectInitOsdcInfo"
	PathSelectCodeList              = "/selectCodeList"
	PathSelectItemClsList           = "/selectItemClsList"
	PathSelectBhfList               = "/selectBhfList"
	PathSelectNoticeList            = "/selectNoticeList"
	PathSelectCustomer              = "/selectCustomer"
	PathSaveBhfCustomer             = "/saveBhfCustomer"
	PathSaveBhfUser                 = "/saveBhfUser"
	PathSaveBhfInsurance            = "/saveBhfInsurance"
	PathSaveItem                    = "/saveItem"
	PathSelectItemList              = "/selectItemList"
	PathSaveItemComposition         = "/saveItemComposition"
	PathSelectImportItemList        = "/selectImportItemList"
	PathUpdateImportItem            = "/updateImportItem"
	PathSaveTrnsSalesOsdc           = "/saveTrnsSalesOsdc"
	PathSelectTrnsSalesList         = "/selectTrnsSalesList"
	PathSelectTrnsSalesOsdc         = "/selectTrnsSalesOsdc" // gated recovery query
	PathSelectTrnsPurchaseSalesList = "/selectTrnsPurchaseSalesList"
	PathInsertTrnsPurchase          = "/insertTrnsPurchase"
	PathSelectStockMoveList         = "/selectStockMoveList"
	PathInsertStockIO               = "/insertStockIO"
	PathSaveStockMaster             = "/saveStockMaster"
)

// EvidenceSource identifies the provenance of fiscal acceptance evidence.
type EvidenceSource string

const (
	EvidenceNone         EvidenceSource = "NONE"
	EvidenceProvider     EvidenceSource = "PROVIDER"
	EvidenceLocalFixture EvidenceSource = "LOCAL_FIXTURE"
	EvidenceSandbox      EvidenceSource = "SANDBOX"
	EvidenceOperator     EvidenceSource = "OPERATOR"
)

// RejectionError represents a definite business/validation rejection returned by KRA OSCU.
// Transport/timeout errors are NOT RejectionError, allowing callers to distinguish safe retries
// from uncertain outcomes requiring reconciliation.
type RejectionError struct {
	Endpoint string
	Code     string
	Message  string
	Info     tax.ResultCodeInfo
}

func (e *RejectionError) Error() string {
	return fmt.Sprintf("KRA OSCU %s rejected [%s]: %s", e.Endpoint, e.Code, e.Message)
}

// UncertainSaleError carries a provider result that cannot prove whether the
// numbered sale was recorded.
type UncertainSaleError struct {
	Code string
}

func (e *UncertainSaleError) Error() string {
	return fmt.Sprintf("OSCU sale outcome is uncertain (result %s)", e.Code)
}

func (e *UncertainSaleError) Unwrap() error { return ErrProvider }

// BuildVerificationURL builds the official KRA eTIMS QR verification URL.
// The environment is normalized first (so "production" works); anything that
// does not resolve to PRODUCTION uses the sandbox verifier, which can never
// overstate a fixture receipt as a live KRA receipt.
func BuildVerificationURL(env Environment, tin, bhfID, rcptSign string) string {
	if norm, err := NormalizeEnvironment(string(env)); err == nil {
		env = norm
	} else {
		env = EnvSandbox
	}
	base := SandboxVerifyURL
	if env == EnvProduction {
		base = ProductionVerifyURL
	}
	data := strings.ToUpper(strings.TrimSpace(tin)) +
		strings.TrimSpace(bhfID) +
		money.StripKRABlocks(rcptSign)
	verificationURL := base + "?Data=" + url.QueryEscape(data)
	if env == EnvLocal {
		verificationURL += "&mode=LOCAL_FIXTURE"
	}
	return verificationURL
}

// BaseResponse is the common KRA OSCU response envelope.
type BaseResponse struct {
	ResultCode string `json:"resultCd"`
	ResultMsg  string `json:"resultMsg"`
	ResultDate string `json:"resultDt,omitempty"`
}

// ---------------------------------------------------------------------------
// 1. /selectInitOsdcInfo
// ---------------------------------------------------------------------------

type InitOsdcRequest struct {
	TIN          string `json:"tin"`
	BranchID     string `json:"bhfId"`
	DeviceSerial string `json:"dvcSrlNo"`
}

type InitOsdcInfo struct {
	TIN              string `json:"tin"`
	TaxpayerName     string `json:"taxprNm"`
	BusinessActivity string `json:"bsnsActv,omitempty"`
	BranchID         string `json:"bhfId"`
	BranchName       string `json:"bhfNm"`
	BranchOpenDate   string `json:"bhfOpenDt,omitempty"`
	ProvinceName     string `json:"prvncNm,omitempty"`
	DistrictName     string `json:"dstrtNm,omitempty"`
	SectorName       string `json:"sctrNm,omitempty"`
	LocationDesc     string `json:"locDesc,omitempty"`
	HQYn             string `json:"hqYn,omitempty"`
	ManagerName      string `json:"mgrNm,omitempty"`
	ManagerTel       string `json:"mgrTelNo,omitempty"`
	ManagerEmail     string `json:"mgrEmail,omitempty"`
	SDCID            string `json:"sdcId"`
	MRCNo            string `json:"mrcNo"`
	DeviceID         string `json:"dvcId"`
	DeviceSerial     string `json:"dvcSrlNo"`
	CmcKey           string `json:"cmcKey"`
	LastPchsInvcNo   int64  `json:"lastPchsInvcNo"`
	LastSaleRcptNo   int64  `json:"lastSaleRcptNo"`
	LastInvcNo       int64  `json:"lastInvcNo"`
	LastSaleInvcNo   int64  `json:"lastSaleInvcNo"`
	LastTrainInvcNo  int64  `json:"lastTrainInvcNo"`
	LastProfrmInvcNo int64  `json:"lastProfrmInvcNo"`
	LastCopyInvcNo   int64  `json:"lastCopyInvcNo"`
}

type InitOsdcData struct {
	Info InitOsdcInfo `json:"info"`
}

type InitOsdcResponse struct {
	BaseResponse
	Data InitOsdcData `json:"data"`
}

// ---------------------------------------------------------------------------
// 2. /selectCodeList
// ---------------------------------------------------------------------------

type LastReqRequest struct {
	TIN       string `json:"tin"`
	BranchID  string `json:"bhfId"`
	LastReqDt string `json:"lastReqDt"`
}

type CodeClass struct {
	CodeClass   string          `json:"cdCls"`
	Name        string          `json:"cdClsNm"`
	Description string          `json:"cdClsDesc,omitempty"`
	UseYn       string          `json:"useYn,omitempty"`
	Details     []tax.CodeEntry `json:"dtlList"`
}

type CodeListResponse struct {
	BaseResponse
	Data struct {
		ClassList []CodeClass `json:"clsList"`
	} `json:"data"`
}

// ---------------------------------------------------------------------------
// 3. /selectItemClsList
// ---------------------------------------------------------------------------

type ItemClass struct {
	ItemClassCode  string `json:"itemClsCd"`
	ItemClassName  string `json:"itemClsNm"`
	ItemClassLevel int    `json:"itemClsLvl"`
	TaxTypeCode    string `json:"taxTyCd,omitempty"`
	MajorTargetYn  string `json:"mjrTgYn,omitempty"`
	UseYn          string `json:"useYn"`
}

type ItemClassListResponse struct {
	BaseResponse
	Data struct {
		ItemClassList []ItemClass `json:"itemClsList"`
	} `json:"data"`
}

// ---------------------------------------------------------------------------
// 4. /selectBhfList
// ---------------------------------------------------------------------------

type BranchRecord struct {
	TIN          string `json:"tin"`
	BranchID     string `json:"bhfId"`
	BranchName   string `json:"bhfNm"`
	BranchStatus string `json:"bhfSttsCd"`
	ProvinceName string `json:"prvncNm,omitempty"`
	DistrictName string `json:"dstrtNm,omitempty"`
	SectorName   string `json:"sctrNm,omitempty"`
	LocationDesc string `json:"locDesc,omitempty"`
	ManagerName  string `json:"mgrNm,omitempty"`
	ManagerTel   string `json:"mgrTelNo,omitempty"`
	ManagerEmail string `json:"mgrEmail,omitempty"`
	HQYn         string `json:"hqYn"`
}

type BranchListResponse struct {
	BaseResponse
	Data struct {
		BranchList []BranchRecord `json:"bhfList"`
	} `json:"data"`
}

// ---------------------------------------------------------------------------
// 5. /selectNoticeList
// ---------------------------------------------------------------------------

type NoticeRecord struct {
	NoticeNo  int64  `json:"noticeNo"`
	Title     string `json:"title"`
	Contents  string `json:"cont"`
	DetailURL string `json:"dtlUrl,omitempty"`
	RegName   string `json:"regrNm,omitempty"`
	RegDate   string `json:"regDt"`
}

type NoticeListResponse struct {
	BaseResponse
	Data struct {
		NoticeList []NoticeRecord `json:"noticeList"`
	} `json:"data"`
}

// ---------------------------------------------------------------------------
// 6. /selectCustomer
// ---------------------------------------------------------------------------

type CustomerLookupRequest struct {
	TIN         string `json:"tin"`
	BranchID    string `json:"bhfId"`
	CustomerPIN string `json:"custmTin"`
}

type CustomerRecord struct {
	TIN      string `json:"tin"`
	Name     string `json:"taxprNm"`
	Status   string `json:"taxprSttsCd"`
	Province string `json:"prvncNm,omitempty"`
	District string `json:"dstrtNm,omitempty"`
	Sector   string `json:"sctrNm,omitempty"`
	Location string `json:"locDesc,omitempty"`
}

type CustomerLookupResponse struct {
	BaseResponse
	Data struct {
		CustomerList []CustomerRecord `json:"custList"`
	} `json:"data"`
}

// ---------------------------------------------------------------------------
// 7-9. /saveBhfCustomer, /saveBhfUser, /saveBhfInsurance
// ---------------------------------------------------------------------------

type SaveBranchCustomerRequest struct {
	TIN          string `json:"tin"`
	BranchID     string `json:"bhfId"`
	CustomerNo   string `json:"custNo"`
	CustomerPIN  string `json:"custTin"`
	CustomerName string `json:"custNm"`
	Address      string `json:"adrs,omitempty"`
	Phone        string `json:"telNo,omitempty"`
	Email        string `json:"email,omitempty"`
	Fax          string `json:"faxNo,omitempty"`
	UseYn        string `json:"useYn"`
	Remark       string `json:"remark,omitempty"`
	RegrID       string `json:"regrId"`
	RegrName     string `json:"regrNm"`
	ModrID       string `json:"modrId"`
	ModrName     string `json:"modrNm"`
}

type SaveBranchUserRequest struct {
	TIN      string `json:"tin"`
	BranchID string `json:"bhfId"`
	UserID   string `json:"userId"`
	UserName string `json:"userNm"`
	Password string `json:"pwd"`
	Address  string `json:"adrs,omitempty"`
	Contact  string `json:"cntc,omitempty"`
	AuthCode string `json:"authCd,omitempty"`
	UseYn    string `json:"useYn"`
	Remark   string `json:"remark,omitempty"`
	RegrID   string `json:"regrId"`
	RegrName string `json:"regrNm"`
	ModrID   string `json:"modrId"`
	ModrName string `json:"modrNm"`
}

type SaveBranchInsuranceRequest struct {
	TIN           string `json:"tin"`
	BranchID      string `json:"bhfId"`
	InsuranceCode string `json:"isrccCd"`
	InsuranceName string `json:"isrccNm"`
	PremiumRate   int    `json:"isrcRt"`
	UseYn         string `json:"useYn"`
	RegrID        string `json:"regrId"`
	RegrName      string `json:"regrNm"`
	ModrID        string `json:"modrId"`
	ModrName      string `json:"modrNm"`
}

// ---------------------------------------------------------------------------
// 10-14. Item & Import Item Endpoints
// ---------------------------------------------------------------------------

type SaveItemRequest struct {
	TIN             string      `json:"tin"`
	BranchID        string      `json:"bhfId"`
	ItemCode        string      `json:"itemCd"`
	ItemClassCode   string      `json:"itemClsCd"`
	ItemTypeCode    string      `json:"itemTyCd"`
	ItemName        string      `json:"itemNm"`
	ItemStdName     string      `json:"itemStdNm,omitempty"`
	OriginNation    string      `json:"orgnNatCd"`
	PackageUnit     string      `json:"pkgUnitCd"`
	QuantityUnit    string      `json:"qtyUnitCd"`
	TaxType         string      `json:"taxTyCd"`
	BatchNo         string      `json:"btchNo,omitempty"`
	Barcode         string      `json:"bcd,omitempty"`
	DefaultPrice    money.Money `json:"dftPrc"`
	Group1Price     money.Money `json:"grpPrcL1,omitempty"`
	Group2Price     money.Money `json:"grpPrcL2,omitempty"`
	Group3Price     money.Money `json:"grpPrcL3,omitempty"`
	Group4Price     money.Money `json:"grpPrcL4,omitempty"`
	Group5Price     money.Money `json:"grpPrcL5,omitempty"`
	AddInfo         string      `json:"addInfo,omitempty"`
	SafetyQty       money.Qty   `json:"sftyQty,omitempty"`
	InsuranceApplYn string      `json:"isrcAplcbYn"`
	UseYn           string      `json:"useYn"`
	RegrID          string      `json:"regrId"`
	RegrName        string      `json:"regrNm"`
	ModrID          string      `json:"modrId"`
	ModrName        string      `json:"modrNm"`
}

type ItemListResponse struct {
	BaseResponse
	Data struct {
		ItemList []SaveItemRequest `json:"itemList"`
	} `json:"data"`
}

type SaveItemCompositionRequest struct {
	TIN          string    `json:"tin"`
	BranchID     string    `json:"bhfId"`
	ItemCode     string    `json:"itemCd"`
	CompItemCode string    `json:"cpstItemCd"`
	CompQty      money.Qty `json:"cpstQty"`
	RegrID       string    `json:"regrId"`
	RegrName     string    `json:"regrNm"`
}

type ImportItemRecord struct {
	TaskCode        string      `json:"taskCd"`
	DeclarationDate string      `json:"dclDe"`
	ItemSeq         int         `json:"itemSeq"`
	DeclarationNo   string      `json:"dclNo"`
	HSCode          string      `json:"hsCd"`
	ItemName        string      `json:"itemNm"`
	StatusCode      string      `json:"imptItemsttsCd"`
	OriginNation    string      `json:"orgnNatCd"`
	ExportNation    string      `json:"exptNatCd"`
	PkgQty          money.Qty   `json:"pkg"`
	PkgUnit         string      `json:"pkgUnitCd"`
	Qty             money.Qty   `json:"qty"`
	QtyUnit         string      `json:"qtyUnitCd"`
	GrossWeight     money.Qty   `json:"totWt"`
	NetWeight       money.Qty   `json:"netWt"`
	SupplierName    string      `json:"spplrNm"`
	AgentName       string      `json:"agntNm"`
	InvoiceForAmt   money.Money `json:"invcFcurAmt"`
	InvoiceCurrency string      `json:"invcFcurCd"`
	ExchangeRate    money.Money `json:"invcFcurExcrt"`
}

type ImportItemListResponse struct {
	BaseResponse
	Data struct {
		ItemList []ImportItemRecord `json:"itemList"`
	} `json:"data"`
}

type UpdateImportItemRequest struct {
	TIN             string `json:"tin"`
	BranchID        string `json:"bhfId"`
	TaskCode        string `json:"taskCd"`
	DeclarationDate string `json:"dclDe"`
	ItemSeq         int    `json:"itemSeq"`
	HSCode          string `json:"hsCd"`
	ItemClassCode   string `json:"itemClsCd"`
	ItemCode        string `json:"itemCd"`
	StatusCode      string `json:"imptItemsttsCd"`
	Remark          string `json:"remark,omitempty"`
	ModrID          string `json:"modrId"`
	ModrName        string `json:"modrNm"`
}

// ---------------------------------------------------------------------------
// 15-16. /saveTrnsSalesOsdc, /selectTrnsSalesList, /selectTrnsSalesOsdc
// ---------------------------------------------------------------------------

type SaleReceiptMeta struct {
	CustomerPIN    string `json:"custTin,omitempty"`
	CustomerMobile string `json:"custMblNo,omitempty"`
	ReportNo       int64  `json:"rptNo,omitempty"`
	TradeName      string `json:"trdeNm,omitempty"`
	Address        string `json:"adrs,omitempty"`
	TopMessage     string `json:"topMsg,omitempty"`
	BottomMessage  string `json:"btmMsg,omitempty"`
	PurchaserAcpt  string `json:"prchrAcptcYn"`
}

type SaleItem struct {
	ItemSeq         int         `json:"itemSeq"`
	ItemCode        string      `json:"itemCd"`
	ItemClassCode   string      `json:"itemClsCd"`
	ItemName        string      `json:"itemNm"`
	Barcode         string      `json:"bcd,omitempty"`
	PackageUnit     string      `json:"pkgUnitCd"`
	PackageQty      money.Qty   `json:"pkg"`
	QuantityUnit    string      `json:"qtyUnitCd"`
	Quantity        money.Qty   `json:"qty"`
	UnitPrice       money.Money `json:"prc"`
	SupplyAmount    money.Money `json:"splyAmt"`
	DiscountRate    money.Money `json:"dcRt"`
	DiscountAmount  money.Money `json:"dcAmt"`
	InsuranceCode   string      `json:"isrccCd,omitempty"`
	InsuranceName   string      `json:"isrccNm,omitempty"`
	InsuranceRate   int         `json:"isrcRt,omitempty"`
	InsuranceAmount money.Money `json:"isrcAmt,omitempty"`
	TaxCategory     string      `json:"taxTyCd"`
	TaxableAmount   money.Money `json:"taxblAmt"`
	TaxAmount       money.Money `json:"taxAmt"`
	TotalAmount     money.Money `json:"totAmt"`
}

// SaveSaleRequest is the KRA OSCU v2.0 /saveTrnsSalesOsdc payload.
// CmcKey is never stored in persisted snapshots; HTTPClient injects it in headers at send time.
type SaveSaleRequest struct {
	TIN                   string           `json:"tin"`
	BranchID              string           `json:"bhfId"`
	DeviceSerial          string           `json:"dvcSrlNo,omitempty"`
	InvoiceNumber         int64            `json:"invcNo"`
	OriginalInvoiceNumber int64            `json:"orgInvcNo"`
	TraderInvoiceNumber   string           `json:"trdInvcNo"`
	CustomerPIN           string           `json:"custTin,omitempty"`
	CustomerName          string           `json:"custNm,omitempty"`
	SalesType             string           `json:"salesTyCd"`
	ReceiptType           string           `json:"rcptTyCd"`
	PaymentType           string           `json:"pmtTyCd"`
	SalesStatus           string           `json:"salesSttsCd"`
	ConfirmedAt           string           `json:"cfmDt"`
	SalesDate             string           `json:"salesDt"`
	StockReleaseDate      string           `json:"stockRlsDt,omitempty"`
	CancelRequestDate     string           `json:"cnclReqDt,omitempty"`
	CancelDate            string           `json:"cnclDt,omitempty"`
	RefundDate            string           `json:"rfdDt,omitempty"`
	RefundReasonCode      string           `json:"rfdRsnCd,omitempty"`
	TotalItemCount        int              `json:"totItemCnt"`
	TaxableA              money.Money      `json:"taxblAmtA"`
	TaxableB              money.Money      `json:"taxblAmtB"`
	TaxableC              money.Money      `json:"taxblAmtC"`
	TaxableD              money.Money      `json:"taxblAmtD"`
	TaxableE              money.Money      `json:"taxblAmtE"`
	TaxRateA              int              `json:"taxRtA"`
	TaxRateB              int              `json:"taxRtB"`
	TaxRateC              int              `json:"taxRtC"`
	TaxRateD              int              `json:"taxRtD"`
	TaxRateE              int              `json:"taxRtE"`
	TaxAmountA            money.Money      `json:"taxAmtA"`
	TaxAmountB            money.Money      `json:"taxAmtB"`
	TaxAmountC            money.Money      `json:"taxAmtC"`
	TaxAmountD            money.Money      `json:"taxAmtD"`
	TaxAmountE            money.Money      `json:"taxAmtE"`
	TotalTaxable          money.Money      `json:"totTaxblAmt"`
	TotalTax              money.Money      `json:"totTaxAmt"`
	TotalAmount           money.Money      `json:"totAmt"`
	PurchaserAcceptYn     string           `json:"prchrAcptcYn"`
	Remark                string           `json:"remark,omitempty"`
	RegrID                string           `json:"regrId"`
	RegrName              string           `json:"regrNm"`
	ModrID                string           `json:"modrId"`
	ModrName              string           `json:"modrNm"`
	Receipt               *SaleReceiptMeta `json:"receipt,omitempty"`
	ItemList              []SaleItem       `json:"itemList"`
	CmcKey                string           `json:"cmcKey,omitempty"`
}

type SaveSaleData struct {
	ReceiptNumber    int64  `json:"rcptNo"`
	CurrentReceiptNo int64  `json:"curRcptNo"`
	TotalReceiptNo   int64  `json:"totRcptNo"`
	InternalData     string `json:"intrlData"`
	ReceiptSignature string `json:"rcptSign"`
	SCUDateTime      string `json:"sdcDateTime"`
	VSDCPubDate      string `json:"vsdcRcptPbctDate,omitempty"`
	SDCID            string `json:"sdcId,omitempty"`
	MRCNo            string `json:"mrcNo,omitempty"`
	QRCodeURL        string `json:"qrCodeUrl,omitempty"`
}

// UnmarshalJSON accepts the numeric and quoted receipt counts in OSCU responses.
func (d *SaveSaleData) UnmarshalJSON(raw []byte) error {
	type data SaveSaleData
	wire := struct {
		*data
		Receipt       json.Number `json:"rcptNo"`
		Current       json.Number `json:"curRcptNo"`
		Total         json.Number `json:"totRcptNo"`
		LegacyCurrent json.Number `json:"curRcptNo "`
		LegacyTotal   json.Number `json:"totRcptNo "`
	}{data: (*data)(d)}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	if wire.Current == "" {
		wire.Current = wire.LegacyCurrent
	}
	if wire.Total == "" {
		wire.Total = wire.LegacyTotal
	}
	for _, field := range []struct {
		number json.Number
		result *int64
	}{
		{wire.Receipt, &d.ReceiptNumber}, {wire.Current, &d.CurrentReceiptNo}, {wire.Total, &d.TotalReceiptNo},
	} {
		if field.number != "" {
			value, err := field.number.Int64()
			if err != nil || value < 0 {
				return fmt.Errorf("invalid OSCU receipt count")
			}
			*field.result = value
		}
	}
	return nil
}

type SaveSaleResponse struct {
	BaseResponse
	Data SaveSaleData `json:"data"`
}

type SalesListResponse struct {
	BaseResponse
	Data struct {
		SaleList []SaveSaleRequest `json:"saleList"`
	} `json:"data"`
}

type QuerySaleResponse struct {
	BaseResponse
	Status string       `json:"status,omitempty"`
	Data   SaveSaleData `json:"data"`
}

// ---------------------------------------------------------------------------
// 17-18. /selectTrnsPurchaseSalesList & /insertTrnsPurchase
// ---------------------------------------------------------------------------

type PurchaseItem struct {
	ItemSeq       int         `json:"itemSeq"`
	ItemCode      string      `json:"itemCd"`
	ItemClassCode string      `json:"itemClsCd"`
	ItemName      string      `json:"itemNm"`
	Barcode       string      `json:"bcd,omitempty"`
	SupplierItem  string      `json:"spplrItemCd,omitempty"`
	PackageUnit   string      `json:"pkgUnitCd"`
	PackageQty    money.Qty   `json:"pkg"`
	QuantityUnit  string      `json:"qtyUnitCd"`
	Quantity      money.Qty   `json:"qty"`
	UnitPrice     money.Money `json:"prc"`
	SupplyAmount  money.Money `json:"splyAmt"`
	DiscountRate  money.Money `json:"dcRt"`
	DiscountAmt   money.Money `json:"dcAmt"`
	TaxCategory   string      `json:"taxTyCd"`
	TaxableAmount money.Money `json:"taxblAmt"`
	TaxAmount     money.Money `json:"taxAmt"`
	TotalAmount   money.Money `json:"totAmt"`
	ItemExprDate  string      `json:"itemExprDt,omitempty"`
}

type InsertPurchaseRequest struct {
	TIN            string         `json:"tin"`
	BranchID       string         `json:"bhfId"`
	SupplierTIN    string         `json:"spplrTin,omitempty"`
	InvoiceNo      int64          `json:"invcNo"`
	OrgInvoiceNo   int64          `json:"orgInvcNo"`
	SupplierBranch string         `json:"spplrBhfId,omitempty"`
	SupplierName   string         `json:"spplrNm,omitempty"`
	SupplierInvcNo int64          `json:"spplrInvcNo"`
	SupplierSDCID  string         `json:"spplrSdcId,omitempty"`
	SupplierMRCNo  string         `json:"spplrMrcNo,omitempty"`
	ReceiptType    string         `json:"rcptTyCd"`
	PaymentType    string         `json:"pmtTyCd"`
	PurchaseType   string         `json:"pchsTyCd"`
	PurchaseStatus string         `json:"pchsSttsCd"`
	ConfirmedAt    string         `json:"cfmDt"`
	PurchaseDate   string         `json:"pchsDt"`
	WarehouseDate  string         `json:"wrhsDt,omitempty"`
	CancelReqDate  string         `json:"cnclReqDt,omitempty"`
	CancelDate     string         `json:"cnclDt,omitempty"`
	RefundDate     string         `json:"rfdDt,omitempty"`
	TotalItemCount int            `json:"totItemCnt"`
	TaxableA       money.Money    `json:"taxblAmtA"`
	TaxableB       money.Money    `json:"taxblAmtB"`
	TaxableC       money.Money    `json:"taxblAmtC"`
	TaxableD       money.Money    `json:"taxblAmtD"`
	TaxableE       money.Money    `json:"taxblAmtE"`
	TaxRateA       int            `json:"taxRtA"`
	TaxRateB       int            `json:"taxRtB"`
	TaxRateC       int            `json:"taxRtC"`
	TaxRateD       int            `json:"taxRtD"`
	TaxRateE       int            `json:"taxRtE"`
	TaxAmountA     money.Money    `json:"taxAmtA"`
	TaxAmountB     money.Money    `json:"taxAmtB"`
	TaxAmountC     money.Money    `json:"taxAmtC"`
	TaxAmountD     money.Money    `json:"taxAmtD"`
	TaxAmountE     money.Money    `json:"taxAmtE"`
	TotalTaxable   money.Money    `json:"totTaxblAmt"`
	TotalTax       money.Money    `json:"totTaxAmt"`
	TotalAmount    money.Money    `json:"totAmt"`
	Remark         string         `json:"remark,omitempty"`
	RegrID         string         `json:"regrId"`
	RegrName       string         `json:"regrNm"`
	ModrID         string         `json:"modrId"`
	ModrName       string         `json:"modrNm"`
	ItemList       []PurchaseItem `json:"itemList"`
}

type PurchaseSalesListResponse struct {
	BaseResponse
	Data struct {
		SaleList []InsertPurchaseRequest `json:"saleList"`
	} `json:"data"`
}

// ---------------------------------------------------------------------------
// 19-21. /selectStockMoveList, /insertStockIO, /saveStockMaster
// ---------------------------------------------------------------------------

type StockIOItem struct {
	ItemSeq       int         `json:"itemSeq"`
	ItemCode      string      `json:"itemCd"`
	ItemClassCode string      `json:"itemClsCd"`
	ItemName      string      `json:"itemNm"`
	Barcode       string      `json:"bcd,omitempty"`
	PackageUnit   string      `json:"pkgUnitCd"`
	PackageQty    money.Qty   `json:"pkg"`
	QuantityUnit  string      `json:"qtyUnitCd"`
	Quantity      money.Qty   `json:"qty"`
	UnitPrice     money.Money `json:"prc"`
	SupplyAmount  money.Money `json:"splyAmt"`
	DiscountAmt   money.Money `json:"totDcAmt"`
	TaxableAmount money.Money `json:"taxblAmt"`
	TaxCategory   string      `json:"taxTyCd"`
	TaxAmount     money.Money `json:"taxAmt"`
	TotalAmount   money.Money `json:"totAmt"`
	ItemExprDate  string      `json:"itemExprDt,omitempty"`
}

type InsertStockIORequest struct {
	TIN            string        `json:"tin"`
	BranchID       string        `json:"bhfId"`
	SARNo          int64         `json:"sarNo"`
	OrgSARNo       int64         `json:"orgSarNo"`
	RegType        string        `json:"regTyCd"` // M=Manual, A=Automatic
	CustomerTIN    string        `json:"custTin,omitempty"`
	CustomerName   string        `json:"custNm,omitempty"`
	CustomerBranch string        `json:"custBhfId,omitempty"`
	SARType        string        `json:"sarTyCd"`
	OccurredDate   string        `json:"ocrnDt"`
	TotalItemCount int           `json:"totItemCnt"`
	TotalTaxable   money.Money   `json:"totTaxblAmt"`
	TotalTax       money.Money   `json:"totTaxAmt"`
	TotalAmount    money.Money   `json:"totAmt"`
	Remark         string        `json:"remark,omitempty"`
	RegrID         string        `json:"regrId"`
	RegrName       string        `json:"regrNm"`
	ModrID         string        `json:"modrId"`
	ModrName       string        `json:"modrNm"`
	ItemList       []StockIOItem `json:"itemList"`
}

type StockMoveListResponse struct {
	BaseResponse
	Data struct {
		StockList []InsertStockIORequest `json:"stockList"`
	} `json:"data"`
}

type SaveStockMasterRequest struct {
	TIN          string    `json:"tin"`
	BranchID     string    `json:"bhfId"`
	ItemCode     string    `json:"itemCd"`
	RemainingQty money.Qty `json:"rsdQty"`
	RegrID       string    `json:"regrId"`
	RegrName     string    `json:"regrNm"`
	ModrID       string    `json:"modrId"`
	ModrName     string    `json:"modrNm"`
}
