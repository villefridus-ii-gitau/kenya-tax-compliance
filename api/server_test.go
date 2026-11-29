package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kenya-tax-compliance/kenya-tax-compliance/oscu"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/store"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/taxhub"
)

func TestAPIHostMountCalculateInvoiceReceiptAndSecurity(t *testing.T) {
	hub, err := taxhub.NewMemoryHub()
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()

	_, err = hub.Engine.ConfigureSeller(context.Background(), store.SellerConfig{
		LegalName: "ZOHO SOFTWARE SOLUTIONS PRIVATE LTD", TIN: "P052296195S", BranchID: "00", DeviceSerial: "DVC1",
	})
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	if _, err := Mount(mux, hub, MountOptions{Prefix: "/api/tax"}); err != nil {
		t.Fatal(err)
	}

	// Health check
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/tax/health", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("health check failed: %d", rec.Code)
	}

	// Calculate endpoint
	calcBody := `{"major_price":522.00,"tax_type":"B","price_mode":"inclusive","quantity":1}`
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/tax/v1/tax/calculate", strings.NewReader(calcBody)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"tax_cents":7200`) {
		t.Fatalf("calculate failed: %d %s", rec.Code, rec.Body.String())
	}

	// Issue invoice & render PDF + HTML + QR
	invBody := `{"payment_method":"card","payment_made_cents":52200,"buyer":{"legal_name":"Test"},"lines":[{"item_code":"3570100F","description":"Zoho CPaaS","unit_price_cents":52200,"quantity":1,"tax_type":"B","price_mode":"inclusive"}]}`
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/tax/v1/invoices", strings.NewReader(invBody)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create invoice failed: %d %s", rec.Code, rec.Body.String())
	}
	var invRes struct {
		Document struct {
			ID string `json:"id"`
		} `json:"document"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &invRes)

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/tax/v1/invoices/"+invRes.Document.ID+"/receipt?format=pdf", nil))
	if rec.Code != http.StatusOK || !bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF-")) {
		t.Fatalf("receipt pdf failed: %d", rec.Code)
	}

	// Studio UI served
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/tax/ui/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Kenya Tax Compliance Studio") {
		t.Fatalf("UI failed: %d", rec.Code)
	}

	// Fail-closed mutation & webhook check on secured hub
	secHub, err := taxhub.New(context.Background(), taxhub.Config{
		Environment: oscu.EnvLocal,
		APIAuthToken: "secret-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer secHub.Close()
	secSrv := NewServer(secHub)

	rec = httptest.NewRecorder()
	secSrv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/invoices", strings.NewReader(invBody)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without Bearer token, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	secSrv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/webhooks/kra/oscu", strings.NewReader(`{}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when webhook secret not configured, got %d", rec.Code)
	}
}
