package oscu

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/money"
)

func TestAll21OSCUFlowsOverHTTP(t *testing.T) {
	sim := NewSimulator()
	sim.SetRequireCmcKey(true)
	srv := httptest.NewServer(sim)
	defer srv.Close()

	ctx := context.Background()
	client := NewHTTPClient(ClientConfig{
		Environment:          EnvSandbox,
		BaseURL:              srv.URL,
		TIN:                  "P052296195S",
		BranchID:             "00",
		DeviceSerial:         "KRASW001",
		RecoveryQueryEnabled: true,
	})

	// 1. Initialize device (no cmcKey yet)
	initRes, err := client.SelectInitOsdcInfo(ctx, &InitOsdcRequest{
		TIN: "P052296195S", BranchID: "00", DeviceSerial: "KRASW001",
	})
	if err != nil || initRes.Data.Info.CmcKey == "" {
		t.Fatalf("init failed: %v, %+v", err, initRes)
	}

	// Verify missing cmcKey fails with 891
	if _, err := client.SelectCodeList(ctx, &LastReqRequest{TIN: "P052296195S", BranchID: "00", LastReqDt: "20260101000000"}); err == nil {
		t.Fatal("expected 891 when cmcKey is missing")
	}

	// Reconfigure client with received cmcKey
	client = NewHTTPClient(ClientConfig{
		Environment:          EnvSandbox,
		BaseURL:              srv.URL,
		TIN:                  "P052296195S",
		BranchID:             "00",
		DeviceSerial:         "KRASW001",
		CmcKey:               initRes.Data.Info.CmcKey,
		RecoveryQueryEnabled: true,
	})

	lastReq := &LastReqRequest{TIN: "P052296195S", BranchID: "00", LastReqDt: "20260101000000"}
	if codes, err := client.SelectCodeList(ctx, lastReq); err != nil || len(codes.Data.ClassList) == 0 {
		t.Fatalf("SelectCodeList failed: %v", err)
	}
	if cls, err := client.SelectItemClsList(ctx, lastReq); err != nil || len(cls.Data.ItemClassList) == 0 {
		t.Fatalf("SelectItemClsList failed: %v", err)
	}
	if bhf, err := client.SelectBhfList(ctx, lastReq); err != nil || len(bhf.Data.BranchList) == 0 {
		t.Fatalf("SelectBhfList failed: %v", err)
	}
	if notices, err := client.SelectNoticeList(ctx, lastReq); err != nil || len(notices.Data.NoticeList) == 0 {
		t.Fatalf("SelectNoticeList failed: %v", err)
	}
	if cust, err := client.SelectCustomer(ctx, &CustomerLookupRequest{TIN: "P052296195S", BranchID: "00", CustomerPIN: "P051234567X"}); err != nil || len(cust.Data.CustomerList) == 0 {
		t.Fatalf("SelectCustomer failed: %v", err)
	}
	if _, err := client.SaveBhfCustomer(ctx, &SaveBranchCustomerRequest{TIN: "P052296195S", BranchID: "00", CustomerNo: "C001", CustomerPIN: "P051234567X", CustomerName: "Test", UseYn: "Y", RegrID: "sys", RegrName: "sys", ModrID: "sys", ModrName: "sys"}); err != nil {
		t.Fatalf("SaveBhfCustomer failed: %v", err)
	}
	if _, err := client.SaveBhfUser(ctx, &SaveBranchUserRequest{TIN: "P052296195S", BranchID: "00", UserID: "u1", UserName: "Cashier", Password: "pw", UseYn: "Y", RegrID: "sys", RegrName: "sys", ModrID: "sys", ModrName: "sys"}); err != nil {
		t.Fatalf("SaveBhfUser failed: %v", err)
	}
	if _, err := client.SaveBhfInsurance(ctx, &SaveBranchInsuranceRequest{TIN: "P052296195S", BranchID: "00", InsuranceCode: "INS01", InsuranceName: "AIG", PremiumRate: 5, UseYn: "Y", RegrID: "sys", RegrName: "sys", ModrID: "sys", ModrName: "sys"}); err != nil {
		t.Fatalf("SaveBhfInsurance failed: %v", err)
	}

	if _, err := client.SaveItem(ctx, &SaveItemRequest{
		TIN: "P052296195S", BranchID: "00", ItemCode: "3570100F", ItemClassCode: "43231500",
		ItemTypeCode: "3", ItemName: "Zoho CPaaS", OriginNation: "KE", PackageUnit: "NT", QuantityUnit: "U",
		TaxType: "B", DefaultPrice: money.Money(45000), InsuranceApplYn: "N", UseYn: "Y",
		RegrID: "sys", RegrName: "sys", ModrID: "sys", ModrName: "sys",
	}); err != nil {
		t.Fatalf("SaveItem failed: %v", err)
	}
	if items, err := client.SelectItemList(ctx, lastReq); err != nil || len(items.Data.ItemList) != 1 {
		t.Fatalf("SelectItemList failed: %v", err)
	}
	if _, err := client.SaveItemComposition(ctx, &SaveItemCompositionRequest{TIN: "P052296195S", BranchID: "00", ItemCode: "3570100F", CompItemCode: "RAW1", CompQty: money.QtyFromInt(1), RegrID: "sys", RegrName: "sys"}); err != nil {
		t.Fatalf("SaveItemComposition failed: %v", err)
	}
	if imps, err := client.SelectImportItemList(ctx, lastReq); err != nil || len(imps.Data.ItemList) == 0 {
		t.Fatalf("SelectImportItemList failed: %v", err)
	}
	if _, err := client.UpdateImportItem(ctx, &UpdateImportItemRequest{TIN: "P052296195S", BranchID: "00", TaskCode: "IMP-2026-001", DeclarationDate: "20261101", ItemSeq: 1, HSCode: "84713000", ItemClassCode: "43231500", ItemCode: "IMP01", StatusCode: "3", ModrID: "sys", ModrName: "sys"}); err != nil {
		t.Fatalf("UpdateImportItem failed: %v", err)
	}

	// Sale submission
	saleReq := &SaveSaleRequest{
		TIN: "P052296195S", BranchID: "00", InvoiceNumber: 1, TraderInvoiceNumber: "80210033566",
		CustomerName: "Test", SalesType: "N", ReceiptType: "S", PaymentType: "05", SalesStatus: "02",
		ConfirmedAt: "20261101113809", SalesDate: "20261101", TotalItemCount: 1,
		TaxableB: 45000, TaxRateB: 16, TaxAmountB: 7200,
		TotalTaxable: 45000, TotalTax: 7200, TotalAmount: 52200,
		PurchaserAcceptYn: "Y", RegrID: "sys", RegrName: "sys", ModrID: "sys", ModrName: "sys",
		ItemList: []SaleItem{{
			ItemSeq: 1, ItemCode: "3570100F", ItemClassCode: "43231500", ItemName: "Zoho CPaaS",
			PackageUnit: "NT", PackageQty: money.QtyFromInt(1), QuantityUnit: "U", Quantity: money.QtyFromInt(1),
			UnitPrice: 45000, SupplyAmount: 45000, TaxCategory: "B", TaxableAmount: 45000, TaxAmount: 7200, TotalAmount: 52200,
		}},
	}
	saleRes, err := client.SaveTrnsSalesOsdc(ctx, saleReq)
	if err != nil || saleRes.Data.ReceiptSignature == "" {
		t.Fatalf("SaveTrnsSalesOsdc failed: %v, %+v", err, saleRes)
	}
	if salesList, err := client.SelectTrnsSalesList(ctx, lastReq); err != nil || len(salesList.Data.SaleList) != 1 {
		t.Fatalf("SelectTrnsSalesList failed: %v", err)
	}
	if q, err := client.QuerySaleRecovery(ctx, 1); err != nil || q.Data.ReceiptSignature != saleRes.Data.ReceiptSignature {
		t.Fatalf("QuerySaleRecovery failed: %v", err)
	}

	// A duplicate number means the sale needs reconciliation.
	if _, err := client.SaveTrnsSalesOsdc(ctx, saleReq); err == nil {
		t.Fatal("expected duplicate invoice error")
	} else {
		var uncertain *UncertainSaleError
		if !errors.As(err, &uncertain) || uncertain.Code != "911" {
			t.Fatalf("expected uncertain sale result 911, got %v", err)
		}
	}

	// Purchase & Stock
	if _, err := client.InsertTrnsPurchase(ctx, &InsertPurchaseRequest{
		TIN: "P052296195S", BranchID: "00", InvoiceNo: 1, SupplierInvcNo: 55, ReceiptType: "S", PaymentType: "01",
		PurchaseType: "N", PurchaseStatus: "02", ConfirmedAt: "20261101120000", PurchaseDate: "20261101",
		TotalItemCount: 1, TaxableB: 10000, TaxRateB: 16, TaxAmountB: 1600, TotalTaxable: 10000, TotalTax: 1600, TotalAmount: 11600,
		RegrID: "sys", RegrName: "sys", ModrID: "sys", ModrName: "sys",
		ItemList: []PurchaseItem{{ItemSeq: 1, ItemCode: "3570100F", ItemClassCode: "43231500", ItemName: "Input", PackageUnit: "NT", PackageQty: money.QtyFromInt(1), QuantityUnit: "U", Quantity: money.QtyFromInt(1), UnitPrice: 10000, SupplyAmount: 10000, TaxCategory: "B", TaxableAmount: 10000, TaxAmount: 1600, TotalAmount: 11600}},
	}); err != nil {
		t.Fatalf("InsertTrnsPurchase failed: %v", err)
	}
	if pList, err := client.SelectTrnsPurchaseSalesList(ctx, lastReq); err != nil || len(pList.Data.SaleList) != 1 {
		t.Fatalf("SelectTrnsPurchaseSalesList failed: %v", err)
	}
	if _, err := client.InsertStockIO(ctx, &InsertStockIORequest{
		TIN: "P052296195S", BranchID: "00", SARNo: 1, RegType: "M", SARType: "02", OccurredDate: "20261101",
		TotalItemCount: 1, TotalTaxable: 10000, TotalTax: 1600, TotalAmount: 11600,
		RegrID: "sys", RegrName: "sys", ModrID: "sys", ModrName: "sys",
		ItemList: []StockIOItem{{ItemSeq: 1, ItemCode: "3570100F", ItemClassCode: "43231500", ItemName: "Input", PackageUnit: "NT", PackageQty: money.QtyFromInt(1), QuantityUnit: "U", Quantity: money.QtyFromInt(5), UnitPrice: 2000, SupplyAmount: 10000, TaxableAmount: 10000, TaxCategory: "B", TaxAmount: 1600, TotalAmount: 11600}},
	}); err != nil {
		t.Fatalf("InsertStockIO failed: %v", err)
	}
	if sm, err := client.SelectStockMoveList(ctx, lastReq); err != nil || len(sm.Data.StockList) != 1 {
		t.Fatalf("SelectStockMoveList failed: %v", err)
	}
	if _, err := client.SaveStockMaster(ctx, &SaveStockMasterRequest{TIN: "P052296195S", BranchID: "00", ItemCode: "3570100F", RemainingQty: money.QtyFromInt(10), RegrID: "sys", RegrName: "sys", ModrID: "sys", ModrName: "sys"}); err != nil {
		t.Fatalf("SaveStockMaster failed: %v", err)
	}
}

func TestOSCURejectsUntrustedResponses(t *testing.T) {
	const secret = "test-communication-key"
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"oversized", `{"resultCd":"000"}` + strings.Repeat(" ", 200), http.StatusOK},
		{"additional JSON", `{"resultCd":"000"} {}`, http.StatusOK},
		{"missing result", `{"resultMsg":"` + secret + `"}`, http.StatusOK},
		{"error body", secret, http.StatusBadGateway},
		{"ambiguous result", `{"resultCd":"994","resultMsg":"` + secret + `"}`, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("cmcKey") != secret {
					t.Error("missing communication key header")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			client := NewHTTPClient(ClientConfig{
				Environment: EnvSandbox, BaseURL: srv.URL, CmcKey: secret, MaxResponseBytes: 128,
			})
			_, err := client.SaveTrnsSalesOsdc(t.Context(), &SaveSaleRequest{})
			var rejection *RejectionError
			if !errors.Is(err, ErrProvider) || errors.As(err, &rejection) || strings.Contains(err.Error(), secret) {
				t.Fatalf("expected a sanitized, uncertain provider error, got %v", err)
			}
		})
	}
	production := NewHTTPClient(ClientConfig{Environment: EnvProduction, BaseURL: "http://127.0.0.1:9000"})
	if production.Available() || production.ConfigError() == nil {
		t.Fatal("production must reject plaintext OSCU endpoints")
	}
}

func TestDisabledTransportBlocksNetwork(t *testing.T) {
	client := NewHTTPClient(ClientConfig{Environment: EnvDisabled})
	if client.Available() {
		t.Fatal("disabled client should not be available")
	}
	_, err := client.SelectInitOsdcInfo(context.Background(), &InitOsdcRequest{TIN: "P052296195S", BranchID: "00"})
	if err == nil {
		t.Fatal("expected error when disabled")
	}
	// Redirect refusal check
	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/other", http.StatusFound)
	}))
	defer redirSrv.Close()
	sbx := NewHTTPClient(ClientConfig{Environment: EnvSandbox, BaseURL: redirSrv.URL, TIN: "P052296195S", BranchID: "00"})
	if _, err := sbx.SelectInitOsdcInfo(context.Background(), &InitOsdcRequest{TIN: "P052296195S", BranchID: "00"}); err == nil {
		t.Fatal("expected redirect refusal error")
	}
}
