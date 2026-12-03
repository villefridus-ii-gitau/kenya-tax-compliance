package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/taxhub"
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
		Environment:  oscu.EnvLocal,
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

func TestDatedStatutoryCalculations(t *testing.T) {
	hub, err := taxhub.NewMemoryHub()
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	srv := NewServer(hub)

	for _, tt := range []struct {
		name, body, field string
		want              int64
		status            int
	}{
		{"dated PAYE", `{"kind":"paye_for_month","payroll_month":"2026-02","paye":{"gross_salary_cents":15000000}}`, "nssf_employee_cents", 648_000, 200},
		{"undated PAYE", `{"kind":"paye","paye":{"gross_salary_cents":15000000}}`, "nssf_employee_cents", 432_000, 200},
		{"dated CIT", `{"kind":"cit_for_year","income_year":2026,"resident":false,"amount_cents":1000000}`, "tax_cents", 300_000, 200},
		{"undated CIT", `{"kind":"cit","amount_cents":1000000}`, "tax_cents", 375_000, 200},
		{"deposit excise", `{"kind":"betting_excise","betting_excise":{"activity":"horse_racing","transaction_date":"2026-07-01","deposit_cents":10000}}`, "excise_cents", 500, 200},
		{"unsupported payroll month", `{"kind":"paye_for_month","payroll_month":"2027-02","paye":{"gross_salary_cents":15000000}}`, "", 0, 400},
		{"missing payroll month", `{"kind":"paye_for_month","paye":{"gross_salary_cents":15000000}}`, "", 0, 400},
		{"missing income year", `{"kind":"cit_for_year","resident":false,"amount_cents":1000000}`, "", 0, 400},
		{"missing residency", `{"kind":"cit_for_year","income_year":2026,"amount_cents":1000000}`, "", 0, 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/tax/statutory", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			srv.ServeHTTP(rec, req)
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.status, rec.Body.String())
			}
			if tt.field == "" {
				return
			}
			var amounts map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &amounts); err != nil {
				t.Fatal(err)
			}
			var got int64
			if err := json.Unmarshal(amounts[tt.field], &got); err != nil || got != tt.want {
				t.Fatalf("%s = %d, want %d: %v", tt.field, got, tt.want, err)
			}
		})
	}
}

func TestFiscalAuthorizationAndTenantScope(t *testing.T) {
	hub, err := taxhub.New(t.Context(), taxhub.Config{APIAuthToken: "fixture-token"})
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	server := NewServerWithOptions(hub, ServerOptions{
		// Observability middleware must not disable bearer authorization.
		Middleware:          func(next http.Handler) http.Handler { return next },
		ResolveTenant:       func(*http.Request) (string, error) { return "merchant-a", nil },
		MaxRequestBodyBytes: 128,
	})
	for _, tc := range []struct {
		method, path, body string
		token              bool
		want               int
	}{
		{http.MethodGet, "/health", "", false, http.StatusOK},
		{http.MethodGet, "/v1/invoices", "", false, http.StatusUnauthorized},
		{http.MethodGet, "/v1/invoices/secret/receipt", "", false, http.StatusUnauthorized},
		{http.MethodGet, "/v1/readiness", "", false, http.StatusUnauthorized},
		{http.MethodGet, "/v1/audit", "", false, http.StatusUnauthorized},
		{http.MethodGet, "/v1/oscu/customer", "", false, http.StatusUnauthorized},
		{http.MethodGet, "/v1/invoices?tenant_id=merchant-b", "", true, http.StatusForbidden},
		{http.MethodGet, "/v1/invoices?tenant_id=merchant-a", "", true, http.StatusOK},
		{http.MethodGet, "/v1/invoices/test/retry", "", true, http.StatusMethodNotAllowed},
		{http.MethodGet, "/v1/oscu/stock-master", "", true, http.StatusMethodNotAllowed},
		{http.MethodPost, "/v1/sellers", `{"tenant_id":"merchant-b"}`, true, http.StatusForbidden},
		{http.MethodPost, "/v1/invoices", "null", true, http.StatusBadRequest},
		{http.MethodPost, "/v1/invoices", "{} {}", true, http.StatusBadRequest},
		{http.MethodPost, "/v1/invoices", "{}" + strings.Repeat(" ", 200), true, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.method+" "+tc.path+"/"+tc.body[:min(len(tc.body), 10)], func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.token {
				req.Header.Set("Authorization", "Bearer fixture-token")
			}
			rec := httptest.NewRecorder()
			server.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}
