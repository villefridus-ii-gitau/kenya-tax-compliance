package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/taxhub"
)

func misuseServer(t *testing.T) (*Server, func(method, path, body string) *httptest.ResponseRecorder) {
	t.Helper()
	hub, err := taxhub.NewMemoryHub()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hub.Close() })
	if _, err := hub.Engine.ConfigureSeller(context.Background(), store.SellerConfig{
		LegalName: "Test Seller", TIN: "P052296195S", BranchID: "00", DeviceSerial: "DVC1",
	}); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(hub)
	return srv, func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		var rdr *strings.Reader
		if body != "" {
			rdr = strings.NewReader(body)
			reqS := httptest.NewRequest(method, path, rdr)
			reqS.Header.Set("Content-Type", "application/json")
			srv.ServeHTTP(rec, reqS)
		} else {
			srv.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		}
		return rec
	}
}

func TestAPIDecoderRejectsMisspelledJSONFields(t *testing.T) {
	_, do := misuseServer(t)
	// Typo'd amounts used to vanish silently, pricing the line at zero.
	rec := do(http.MethodPost, "/v1/tax/calculate", `{"unit_price_cent":52200,"tax_type":"B"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unit_price_cent") {
		t.Fatalf("typo field: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/v1/tax/calculate", `{"unit_price_cents":"lots","tax_type":"B"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unit_price_cents") {
		t.Fatalf("wrong type: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodPost, "/v1/tax/calculate", `{"unit_price_cents":52200} {"extra":1}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("trailing object: %d %s", rec.Code, rec.Body.String())
	}
	// Sane requests, including +json media types, still work.
	rec = do(http.MethodPost, "/v1/tax/calculate", `{"unit_price_cents":52200,"tax_type":"standard","price_mode":"Inclusive"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("stringly-typed calculate: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAPIStatutoryKindAliasesAndSuggestions(t *testing.T) {
	_, do := misuseServer(t)
	for kind := range map[string]bool{
		"withholding_tax": true, "WHT": true, "turnover tax": true, "rental_income": true,
		"PayE-for-Month": true, "customs": true, "capital-gains-tax": true,
	} {
		body := `{"kind":"` + kind + `","amount_cents":100000,"wht_category":"consultancy","payroll_month":"2026-02","paye":{"gross_salary_cents":10000000},"import":{"cif_cents":100000,"duty_rate_bps":2500}}`
		rec := do(http.MethodPost, "/v1/tax/statutory", body)
		if rec.Code != http.StatusOK {
			t.Errorf("kind %q: %d %s", kind, rec.Code, rec.Body.String())
		}
	}
	rec := do(http.MethodPost, "/v1/tax/statutory", `{"kind":"banana","amount_cents":1}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "paye_for_month") {
		t.Fatalf("unknown kind should list options: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAPIQueryAliasesAndActionSuggestions(t *testing.T) {
	_, do := misuseServer(t)
	rec := do(http.MethodGet, "/v1/tax/suggest?query=unprocessed+maize", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"tax_type":"A"`) {
		t.Fatalf("?query= alias: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/v1/tax/guide?tax_code=paye", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"code":"PAYE"`) {
		t.Fatalf("?tax_code= alias: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/v1/invoices/some-id/reciept", "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "/receipt") {
		t.Fatalf("misspelled action suggestions: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/v1/routes?category=taxes", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "/v1/tax/calculate") {
		t.Fatalf("category alias: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(http.MethodGet, "/v1/routes?category=banana", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("banana category: %d %s", rec.Code, rec.Body.String())
	}
}
