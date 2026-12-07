package oscu

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/money"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
)

// Simulator is a full, thread-safe local KRA eTIMS OSCU v2.0 simulator implementing
// all 21 endpoints. It implements both Transport and http.Handler.
type Simulator struct {
	mu             sync.RWMutex
	now            func() time.Time
	sdcID          string
	mrcNo          string
	dvcID          string
	cmcKey         string
	requireCmcKey  bool
	requireItemReg bool
	initialized    bool
	lastSaleInvcNo int64
	lastSaleRcptNo int64
	totRcptNo      int64
	lastPchsInvcNo int64
	branches       map[string]BranchRecord
	customers      map[string]SaveBranchCustomerRequest
	users          map[string]SaveBranchUserRequest
	insurances     map[string]SaveBranchInsuranceRequest
	items          map[string]SaveItemRequest
	compositions   []SaveItemCompositionRequest
	importItems    map[string]ImportItemRecord
	sales          map[int64]SaveSaleRequest
	saleResponses  map[int64]SaveSaleData
	creditedByOrig map[int64]int64
	purchases      []InsertPurchaseRequest
	stockMovements []InsertStockIORequest
	stockMaster    map[string]money.Qty

	// Fault injection for testing
	nextError              error
	nextRejection          *RejectionError
	nextIncompleteEvidence bool
}

// NewSimulator creates a ready-to-use local KRA OSCU v2.0 simulator.
func NewSimulator() *Simulator {
	s := &Simulator{
		now:            time.Now,
		sdcID:          "KRACU0400000391",
		mrcNo:          "KRA0010000391",
		dvcID:          "DVC-LOCAL-001",
		cmcKey:         "LOCAL-SIM-CMC-KEY-0001",
		branches:       make(map[string]BranchRecord),
		customers:      make(map[string]SaveBranchCustomerRequest),
		users:          make(map[string]SaveBranchUserRequest),
		insurances:     make(map[string]SaveBranchInsuranceRequest),
		items:          make(map[string]SaveItemRequest),
		importItems:    make(map[string]ImportItemRecord),
		sales:          make(map[int64]SaveSaleRequest),
		saleResponses:  make(map[int64]SaveSaleData),
		creditedByOrig: make(map[int64]int64),
		stockMaster:    make(map[string]money.Qty),
	}
	s.importItems["IMP-2026-001:1"] = ImportItemRecord{
		TaskCode:        "IMP-2026-001",
		DeclarationDate: "20261101",
		ItemSeq:         1,
		DeclarationNo:   "26MBAIM0001234",
		HSCode:          "84713000",
		ItemName:        "Imported Enterprise Server",
		StatusCode:      "2",
		OriginNation:    "US",
		ExportNation:    "AE",
		PkgQty:          money.QtyFromInt(1),
		PkgUnit:         "CT",
		Qty:             money.QtyFromInt(2),
		QtyUnit:         "U",
		SupplierName:    "Global Tech Export LLC",
		InvoiceForAmt:   money.Money(250000),
		InvoiceCurrency: "USD",
		ExchangeRate:    money.Money(12950),
	}
	return s
}

// clock returns the simulator time, defaulting for a zero-value Simulator.
func (s *Simulator) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// initLocked lazily initializes maps/clock so a zero-value Simulator{}
// (instead of NewSimulator()) works. Caller must hold s.mu (write lock).
func (s *Simulator) initLocked() {
	if s.now == nil {
		s.now = time.Now
	}
	if s.branches == nil {
		s.branches = make(map[string]BranchRecord)
	}
	if s.customers == nil {
		s.customers = make(map[string]SaveBranchCustomerRequest)
	}
	if s.users == nil {
		s.users = make(map[string]SaveBranchUserRequest)
	}
	if s.insurances == nil {
		s.insurances = make(map[string]SaveBranchInsuranceRequest)
	}
	if s.items == nil {
		s.items = make(map[string]SaveItemRequest)
	}
	if s.importItems == nil {
		s.importItems = make(map[string]ImportItemRecord)
	}
	if s.sales == nil {
		s.sales = make(map[int64]SaveSaleRequest)
	}
	if s.saleResponses == nil {
		s.saleResponses = make(map[int64]SaveSaleData)
	}
	if s.creditedByOrig == nil {
		s.creditedByOrig = make(map[int64]int64)
	}
	if s.stockMaster == nil {
		s.stockMaster = make(map[string]money.Qty)
	}
	if s.sdcID == "" {
		s.sdcID = "KRACU0400000391"
	}
	if s.mrcNo == "" {
		s.mrcNo = "KRA0010000391"
	}
	if s.dvcID == "" {
		s.dvcID = "DVC-LOCAL-001"
	}
	if s.cmcKey == "" {
		s.cmcKey = "LOCAL-SIM-CMC-KEY-0001"
	}
}

var errNilSimulator = errors.New("OSCU simulator is not initialized")

func (s *Simulator) Name() string                   { return "KRA_ETIMS_OSCU_LOCAL_SIMULATOR" }
func (s *Simulator) Environment() Environment       { return EnvLocal }
func (s *Simulator) EvidenceSource() EvidenceSource { return EvidenceLocalFixture }
func (s *Simulator) Available() bool                { return true }

// SetRequireCmcKey enforces header/key validation when served over HTTP.
func (s *Simulator) SetRequireCmcKey(v bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requireCmcKey = v
}

// SetRequireItemRegistration enforces KRA error 903 if an item was not saved via /saveItem.
func (s *Simulator) SetRequireItemRegistration(v bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requireItemReg = v
}

// SetNextError injects a transport-level error on the next request.
func (s *Simulator) SetNextError(err error) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextError = err
}

// SetNextRejection injects a KRA business rejection on the next request.
func (s *Simulator) SetNextRejection(code, msg string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextRejection = &RejectionError{Endpoint: PathSaveTrnsSalesOsdc, Code: code, Message: msg, Info: tax.LookupResultCode(code)}
}

// SetIncompleteEvidence causes the next sale acceptance to omit rcptSign (tests reconciliation).
func (s *Simulator) SetIncompleteEvidence(v bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextIncompleteEvidence = v
}

func (s *Simulator) popFault(endpoint string) error {
	if s.nextError != nil {
		err := s.nextError
		s.nextError = nil
		return err
	}
	if s.nextRejection != nil {
		rej := *s.nextRejection
		s.nextRejection = nil
		if rej.Endpoint == "" {
			rej.Endpoint = endpoint
		}
		return &rej
	}
	return nil
}

func (s *Simulator) okHeader() BaseResponse {
	return BaseResponse{
		ResultCode: ResultSuccess,
		ResultMsg:  "It is succeeded (LOCAL_FIXTURE — not KRA conformance evidence)",
		ResultDate: money.FormatKRADateTime(s.clock()),
	}
}

func reject(endpoint, code, msg string) error {
	return &RejectionError{
		Endpoint: endpoint,
		Code:     code,
		Message:  msg,
		Info:     tax.LookupResultCode(code),
	}
}

func (s *Simulator) SelectInitOsdcInfo(_ context.Context, req *InitOsdcRequest) (*InitOsdcResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.Lock()
	s.initLocked()
	defer s.mu.Unlock()
	if err := s.popFault(PathSelectInitOsdcInfo); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, reject(PathSelectInitOsdcInfo, "900", "request is required")
	}
	pin, err := money.NormalizeKRAPIN(req.TIN)
	if err != nil {
		return nil, reject(PathSelectInitOsdcInfo, "901", err.Error())
	}
	bhf := strings.TrimSpace(req.BranchID)
	if bhf == "" {
		bhf = "00"
	}
	s.initialized = true
	s.branches[bhf] = BranchRecord{
		TIN: pin, BranchID: bhf, BranchName: "Headquarters", BranchStatus: "01",
		ProvinceName: "Nairobi", DistrictName: "Westlands", HQYn: "Y",
	}
	return &InitOsdcResponse{
		BaseResponse: s.okHeader(),
		Data: InitOsdcData{
			Info: InitOsdcInfo{
				TIN:              pin,
				TaxpayerName:     "LOCAL TAXPAYER (" + pin + ")",
				BusinessActivity: "Software & General Trading",
				BranchID:         bhf,
				BranchName:       "Headquarters",
				BranchOpenDate:   "20240101",
				ProvinceName:     "Nairobi",
				DistrictName:     "Westlands",
				HQYn:             "Y",
				SDCID:            s.sdcID,
				MRCNo:            s.mrcNo,
				DeviceID:         s.dvcID,
				DeviceSerial:     req.DeviceSerial,
				CmcKey:           s.cmcKey,
				LastPchsInvcNo:   s.lastPchsInvcNo,
				LastSaleRcptNo:   s.lastSaleRcptNo,
				LastInvcNo:       s.lastSaleInvcNo,
				LastSaleInvcNo:   s.lastSaleInvcNo,
			},
		},
	}, nil
}

func (s *Simulator) SelectCodeList(_ context.Context, _ *LastReqRequest) (*CodeListResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	entries := tax.BuiltInCodeList()
	byClass := map[string][]tax.CodeEntry{}
	var order []string
	for _, e := range entries {
		if _, ok := byClass[e.CodeClass]; !ok {
			order = append(order, e.CodeClass)
		}
		byClass[e.CodeClass] = append(byClass[e.CodeClass], e)
	}
	var resp CodeListResponse
	resp.BaseResponse = s.okHeader()
	for _, cls := range order {
		resp.Data.ClassList = append(resp.Data.ClassList, CodeClass{
			CodeClass: cls, Name: "Code Class " + cls, UseYn: "Y", Details: byClass[cls],
		})
	}
	return &resp, nil
}

func (s *Simulator) SelectItemClsList(_ context.Context, _ *LastReqRequest) (*ItemClassListResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var resp ItemClassListResponse
	resp.BaseResponse = s.okHeader()
	resp.Data.ItemClassList = []ItemClass{
		{ItemClassCode: "43231500", ItemClassName: "Business function specific software", ItemClassLevel: 4, TaxTypeCode: "B", UseYn: "Y"},
		{ItemClassCode: "50221100", ItemClassName: "Cereals (unprocessed)", ItemClassLevel: 4, TaxTypeCode: "A", UseYn: "Y"},
		{ItemClassCode: "50201700", ItemClassName: "Coffee and tea", ItemClassLevel: 4, TaxTypeCode: "C", UseYn: "Y"},
		{ItemClassCode: "85101500", ItemClassName: "Healthcare services", ItemClassLevel: 4, TaxTypeCode: "A", UseYn: "Y"},
		{ItemClassCode: "90111500", ItemClassName: "Hotels and lodging", ItemClassLevel: 4, TaxTypeCode: "B", UseYn: "Y"},
	}
	return &resp, nil
}

func (s *Simulator) SelectBhfList(_ context.Context, req *LastReqRequest) (*BranchListResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var resp BranchListResponse
	resp.BaseResponse = s.okHeader()
	for _, b := range s.branches {
		resp.Data.BranchList = append(resp.Data.BranchList, b)
	}
	if len(resp.Data.BranchList) == 0 && req != nil {
		resp.Data.BranchList = append(resp.Data.BranchList, BranchRecord{
			TIN: req.TIN, BranchID: req.BranchID, BranchName: "Main Branch", BranchStatus: "01", HQYn: "Y",
		})
	}
	return &resp, nil
}

func (s *Simulator) SelectNoticeList(_ context.Context, _ *LastReqRequest) (*NoticeListResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var resp NoticeListResponse
	resp.BaseResponse = s.okHeader()
	resp.Data.NoticeList = []NoticeRecord{
		{NoticeNo: 1, Title: "eTIMS OSCU v2.0 Local Simulator Active", Contents: "Local fixture mode is active. No data is transmitted to KRA.", RegName: "SYSTEM", RegDate: money.FormatKRADateTime(s.clock())},
	}
	return &resp, nil
}

func (s *Simulator) SelectCustomer(_ context.Context, req *CustomerLookupRequest) (*CustomerLookupResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if req == nil {
		return nil, reject(PathSelectCustomer, "900", "request is required")
	}
	pin, err := money.NormalizeKRAPIN(req.CustomerPIN)
	if err != nil {
		return nil, reject(PathSelectCustomer, "901", err.Error())
	}
	var resp CustomerLookupResponse
	resp.BaseResponse = s.okHeader()
	resp.Data.CustomerList = []CustomerRecord{
		{TIN: pin, Name: "Verified Taxpayer " + pin, Status: "A", Province: "Nairobi", District: "Westlands"},
	}
	return &resp, nil
}

func (s *Simulator) SaveBhfCustomer(_ context.Context, req *SaveBranchCustomerRequest) (*BaseResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.Lock()
	s.initLocked()
	defer s.mu.Unlock()
	if req == nil || strings.TrimSpace(req.CustomerNo) == "" {
		return nil, reject(PathSaveBhfCustomer, "900", "custNo is required")
	}
	s.customers[req.CustomerNo] = *req
	h := s.okHeader()
	return &h, nil
}

func (s *Simulator) SaveBhfUser(_ context.Context, req *SaveBranchUserRequest) (*BaseResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.Lock()
	s.initLocked()
	defer s.mu.Unlock()
	if req == nil || strings.TrimSpace(req.UserID) == "" {
		return nil, reject(PathSaveBhfUser, "900", "userId is required")
	}
	s.users[req.UserID] = *req
	h := s.okHeader()
	return &h, nil
}

func (s *Simulator) SaveBhfInsurance(_ context.Context, req *SaveBranchInsuranceRequest) (*BaseResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.Lock()
	s.initLocked()
	defer s.mu.Unlock()
	if req == nil || strings.TrimSpace(req.InsuranceCode) == "" {
		return nil, reject(PathSaveBhfInsurance, "900", "isrccCd is required")
	}
	s.insurances[req.InsuranceCode] = *req
	h := s.okHeader()
	return &h, nil
}

func (s *Simulator) SaveItem(_ context.Context, req *SaveItemRequest) (*BaseResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.Lock()
	s.initLocked()
	defer s.mu.Unlock()
	if req == nil || strings.TrimSpace(req.ItemCode) == "" || strings.TrimSpace(req.ItemClassCode) == "" {
		return nil, reject(PathSaveItem, "900", "itemCd and itemClsCd are required")
	}
	s.items[req.ItemCode] = *req
	h := s.okHeader()
	return &h, nil
}

func (s *Simulator) SelectItemList(_ context.Context, _ *LastReqRequest) (*ItemListResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var resp ItemListResponse
	resp.BaseResponse = s.okHeader()
	for _, item := range s.items {
		resp.Data.ItemList = append(resp.Data.ItemList, item)
	}
	return &resp, nil
}

func (s *Simulator) SaveItemComposition(_ context.Context, req *SaveItemCompositionRequest) (*BaseResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.Lock()
	s.initLocked()
	defer s.mu.Unlock()
	if req == nil || strings.TrimSpace(req.ItemCode) == "" || strings.TrimSpace(req.CompItemCode) == "" {
		return nil, reject(PathSaveItemComposition, "900", "itemCd and cpstItemCd are required")
	}
	s.compositions = append(s.compositions, *req)
	h := s.okHeader()
	return &h, nil
}

func (s *Simulator) SelectImportItemList(_ context.Context, _ *LastReqRequest) (*ImportItemListResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var resp ImportItemListResponse
	resp.BaseResponse = s.okHeader()
	for _, item := range s.importItems {
		resp.Data.ItemList = append(resp.Data.ItemList, item)
	}
	return &resp, nil
}

func (s *Simulator) UpdateImportItem(_ context.Context, req *UpdateImportItemRequest) (*BaseResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if req == nil || strings.TrimSpace(req.TaskCode) == "" {
		return nil, reject(PathUpdateImportItem, "900", "taskCd is required")
	}
	key := fmt.Sprintf("%s:%d", req.TaskCode, req.ItemSeq)
	if rec, ok := s.importItems[key]; ok {
		rec.StatusCode = req.StatusCode
		s.importItems[key] = rec
	}
	h := s.okHeader()
	return &h, nil
}

func (s *Simulator) SaveTrnsSalesOsdc(_ context.Context, req *SaveSaleRequest) (*SaveSaleResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.Lock()
	s.initLocked()
	defer s.mu.Unlock()
	if err := s.popFault(PathSaveTrnsSalesOsdc); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, reject(PathSaveTrnsSalesOsdc, "900", "request is nil")
	}
	if _, err := money.NormalizeKRAPIN(req.TIN); err != nil {
		return nil, reject(PathSaveTrnsSalesOsdc, "901", err.Error())
	}
	if req.InvoiceNumber <= 0 {
		return nil, reject(PathSaveTrnsSalesOsdc, "900", "invcNo must be positive")
	}
	if _, exists := s.sales[req.InvoiceNumber]; exists {
		return nil, reject(PathSaveTrnsSalesOsdc, "911", fmt.Sprintf("duplicate invoice number %d", req.InvoiceNumber))
	}
	if len(req.ItemList) == 0 || req.TotalItemCount != len(req.ItemList) {
		return nil, reject(PathSaveTrnsSalesOsdc, "900", "totItemCnt must match itemList length")
	}

	var sumTaxable, sumTax, sumTotal int64
	for _, it := range req.ItemList {
		if s.requireItemReg {
			if _, ok := s.items[it.ItemCode]; !ok {
				return nil, reject(PathSaveTrnsSalesOsdc, "903", fmt.Sprintf("item %q not registered", it.ItemCode))
			}
		}
		if it.TaxableAmount+it.TaxAmount != it.TotalAmount {
			return nil, reject(PathSaveTrnsSalesOsdc, "910", fmt.Sprintf("line %d: taxblAmt + taxAmt != totAmt", it.ItemSeq))
		}
		sumTaxable += int64(it.TaxableAmount)
		sumTax += int64(it.TaxAmount)
		sumTotal += int64(it.TotalAmount)
	}
	if sumTaxable != int64(req.TotalTaxable) || sumTax != int64(req.TotalTax) || sumTotal != int64(req.TotalAmount) {
		return nil, reject(PathSaveTrnsSalesOsdc, "910", "header totals do not reconcile with itemList sums")
	}

	if req.ReceiptType == "R" || req.ReceiptType == "C" {
		orig, ok := s.sales[req.OriginalInvoiceNumber]
		if !ok {
			return nil, reject(PathSaveTrnsSalesOsdc, "922", fmt.Sprintf("original invoice %d not found", req.OriginalInvoiceNumber))
		}
		already := s.creditedByOrig[req.OriginalInvoiceNumber]
		if already+int64(req.TotalAmount) > int64(orig.TotalAmount) {
			return nil, reject(PathSaveTrnsSalesOsdc, "922", "credit amount exceeds remaining original invoice balance")
		}
		s.creditedByOrig[req.OriginalInvoiceNumber] = already + int64(req.TotalAmount)
	}

	s.lastSaleInvcNo = req.InvoiceNumber
	s.lastSaleRcptNo++
	s.totRcptNo++

	now := s.clock()
	stamp := money.FormatKRADateTime(now)
	raw, _ := json.Marshal(req)
	sum := sha256.Sum256(raw)
	b32 := strings.TrimRight(base32.StdEncoding.EncodeToString(sum[:]), "=")
	intrlData := b32[:26]
	rcptSign := b32[26:42]
	if s.nextIncompleteEvidence {
		s.nextIncompleteEvidence = false
		rcptSign = ""
	}

	data := SaveSaleData{
		ReceiptNumber:    s.lastSaleRcptNo,
		CurrentReceiptNo: req.InvoiceNumber,
		TotalReceiptNo:   s.totRcptNo,
		InternalData:     intrlData,
		ReceiptSignature: rcptSign,
		SCUDateTime:      stamp,
		VSDCPubDate:      stamp,
		SDCID:            s.sdcID,
		MRCNo:            s.mrcNo,
		QRCodeURL:        BuildVerificationURL(EnvLocal, req.TIN, req.BranchID, rcptSign),
	}

	stored := *req
	stored.CmcKey = ""
	s.sales[req.InvoiceNumber] = stored
	s.saleResponses[req.InvoiceNumber] = data

	return &SaveSaleResponse{
		BaseResponse: s.okHeader(),
		Data:         data,
	}, nil
}

func (s *Simulator) SelectTrnsSalesList(_ context.Context, _ *LastReqRequest) (*SalesListResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var resp SalesListResponse
	resp.BaseResponse = s.okHeader()
	for _, sale := range s.sales {
		resp.Data.SaleList = append(resp.Data.SaleList, sale)
	}
	return &resp, nil
}

func (s *Simulator) QuerySaleRecovery(_ context.Context, invoiceNumber int64) (*QuerySaleResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	data, ok := s.saleResponses[invoiceNumber]
	if !ok {
		return nil, reject(PathSelectTrnsSalesOsdc, "001", "invoice not found")
	}
	return &QuerySaleResponse{
		BaseResponse: s.okHeader(),
		Status:       "ACCEPTED",
		Data:         data,
	}, nil
}

func (s *Simulator) SelectTrnsPurchaseSalesList(_ context.Context, _ *LastReqRequest) (*PurchaseSalesListResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var resp PurchaseSalesListResponse
	resp.BaseResponse = s.okHeader()
	resp.Data.SaleList = append(resp.Data.SaleList, s.purchases...)
	return &resp, nil
}

func (s *Simulator) InsertTrnsPurchase(_ context.Context, req *InsertPurchaseRequest) (*BaseResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if req == nil || req.InvoiceNo <= 0 {
		return nil, reject(PathInsertTrnsPurchase, "900", "positive invcNo is required")
	}
	s.lastPchsInvcNo = req.InvoiceNo
	s.purchases = append(s.purchases, *req)
	h := s.okHeader()
	return &h, nil
}

func (s *Simulator) SelectStockMoveList(_ context.Context, _ *LastReqRequest) (*StockMoveListResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var resp StockMoveListResponse
	resp.BaseResponse = s.okHeader()
	resp.Data.StockList = append(resp.Data.StockList, s.stockMovements...)
	return &resp, nil
}

func (s *Simulator) InsertStockIO(_ context.Context, req *InsertStockIORequest) (*BaseResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.Lock()
	s.initLocked()
	defer s.mu.Unlock()
	if req == nil || req.SARNo <= 0 {
		return nil, reject(PathInsertStockIO, "900", "positive sarNo is required")
	}
	s.stockMovements = append(s.stockMovements, *req)
	for _, it := range req.ItemList {
		if strings.HasPrefix(req.SARType, "0") {
			s.stockMaster[it.ItemCode] += it.Quantity
		} else {
			s.stockMaster[it.ItemCode] -= it.Quantity
		}
	}
	h := s.okHeader()
	return &h, nil
}

func (s *Simulator) SaveStockMaster(_ context.Context, req *SaveStockMasterRequest) (*BaseResponse, error) {
	if s == nil {
		return nil, errNilSimulator
	}
	s.mu.Lock()
	s.initLocked()
	defer s.mu.Unlock()
	if req == nil || strings.TrimSpace(req.ItemCode) == "" {
		return nil, reject(PathSaveStockMaster, "900", "itemCd is required")
	}
	s.stockMaster[req.ItemCode] = req.RemainingQty
	h := s.okHeader()
	return &h, nil
}

// ServeHTTP exposes all 21 KRA OSCU v2.0 endpoints over HTTP for realistic integration testing.
func (s *Simulator) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s == nil {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"resultCd":"999","resultMsg":"simulator is not initialized"}`))
		return
	}
	path := r.URL.Path
	if idx := strings.LastIndex(path, "/"); idx >= 0 {
		path = path[idx:]
	}

	if path == PathSelectTrnsSalesOsdc && r.Method == http.MethodGet {
		invcStr := r.URL.Query().Get("invcNo")
		invcNo, _ := strconv.ParseInt(invcStr, 10, 64)
		res, err := s.QuerySaleRecovery(r.Context(), invcNo)
		writeSimResult(w, res, err)
		return
	}

	s.mu.RLock()
	needKey := s.requireCmcKey
	expectedKey := s.cmcKey
	s.mu.RUnlock()

	if needKey && path != PathSelectInitOsdcInfo {
		if r.Header.Get("cmcKey") != expectedKey {
			writeSimResult(w, nil, reject(path, "891", "invalid or missing cmcKey header"))
			return
		}
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		http.Error(w, `{"resultCd":"900","resultMsg":"read body failed"}`, http.StatusBadRequest)
		return
	}

	switch path {
	case PathSelectInitOsdcInfo:
		var req InitOsdcRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SelectInitOsdcInfo(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSelectCodeList:
		var req LastReqRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SelectCodeList(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSelectItemClsList:
		var req LastReqRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SelectItemClsList(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSelectBhfList:
		var req LastReqRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SelectBhfList(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSelectNoticeList:
		var req LastReqRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SelectNoticeList(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSelectCustomer:
		var req CustomerLookupRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SelectCustomer(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSaveBhfCustomer:
		var req SaveBranchCustomerRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SaveBhfCustomer(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSaveBhfUser:
		var req SaveBranchUserRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SaveBhfUser(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSaveBhfInsurance:
		var req SaveBranchInsuranceRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SaveBhfInsurance(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSaveItem:
		var req SaveItemRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SaveItem(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSelectItemList:
		var req LastReqRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SelectItemList(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSaveItemComposition:
		var req SaveItemCompositionRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SaveItemComposition(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSelectImportItemList:
		var req LastReqRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SelectImportItemList(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathUpdateImportItem:
		var req UpdateImportItemRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.UpdateImportItem(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSaveTrnsSalesOsdc:
		var req SaveSaleRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SaveTrnsSalesOsdc(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSelectTrnsSalesList:
		var req LastReqRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SelectTrnsSalesList(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSelectTrnsPurchaseSalesList:
		var req LastReqRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SelectTrnsPurchaseSalesList(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathInsertTrnsPurchase:
		var req InsertPurchaseRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.InsertTrnsPurchase(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSelectStockMoveList:
		var req LastReqRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SelectStockMoveList(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathInsertStockIO:
		var req InsertStockIORequest
		_ = json.Unmarshal(body, &req)
		res, err := s.InsertStockIO(r.Context(), &req)
		writeSimResult(w, res, err)
	case PathSaveStockMaster:
		var req SaveStockMasterRequest
		_ = json.Unmarshal(body, &req)
		res, err := s.SaveStockMaster(r.Context(), &req)
		writeSimResult(w, res, err)
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprintf(w, `{"resultCd":"900","resultMsg":"unknown OSCU endpoint %q"}`, path)
	}
}

func writeSimResult(w http.ResponseWriter, res any, err error) {
	if err != nil {
		if rej, ok := err.(*RejectionError); ok {
			_ = json.NewEncoder(w).Encode(BaseResponse{
				ResultCode: rej.Code,
				ResultMsg:  rej.Message,
			})
			return
		}
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(BaseResponse{ResultCode: "999", ResultMsg: err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(res)
}
