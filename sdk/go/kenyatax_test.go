package kenyataxsdk

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/api"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/taxhub"
)

func TestGoSDK(t *testing.T) {
	if _, err := NewClient("not-a-url", ""); err == nil {
		t.Fatal("expected error for invalid URL")
	}
	hub, err := taxhub.NewMemoryHub()
	if err != nil {
		t.Fatal(err)
	}
	defer hub.Close()
	srv := httptest.NewServer(api.NewServer(hub))
	defer srv.Close()

	c, err := NewClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	res, err := c.Calculate(ctx, map[string]any{"major_price": 522.0, "tax_type": "B", "price_mode": "inclusive"})
	if err != nil || res["tax_cents"].(float64) != 7200 {
		t.Fatalf("Calculate failed: %v, %+v", err, res)
	}
	sugs, err := c.Suggest(ctx, "unprocessed maize")
	if err != nil || len(sugs["suggestions"].([]any)) == 0 {
		t.Fatalf("Suggest failed: %v", err)
	}
	statutory, err := c.CalculateStatutory(ctx, map[string]any{
		"kind": "cit_for_year", "income_year": 2026, "resident": false, "amount_cents": 1_000_000,
	})
	if err != nil || statutory["tax_cents"] != float64(300_000) {
		t.Fatalf("CalculateStatutory failed: %v, %+v", err, statutory)
	}
}

func TestGoSDKZeroValueMisuse(t *testing.T) {
	ctx := context.Background()
	var zero *Client
	if _, err := zero.Calculate(ctx, map[string]any{}); err == nil {
		t.Error("nil client Calculate should error")
	}
	raw := &Client{} // struct literal instead of NewClient
	if _, err := raw.Calculate(ctx, map[string]any{"major_price": 1.0}); err == nil {
		t.Error("zero client without BaseURL should error")
	}
	raw.BaseURL = "http://127.0.0.1:1/"
	if _, err := raw.Calculate(nil, nil); err == nil {
		t.Error("nil payload should error before dialling")
	}
	if _, err := NewClient("example.com/no-scheme", ""); err == nil || !strings.Contains(err.Error(), "https://") {
		t.Errorf("missing-scheme hint: %v", err)
	}
}
