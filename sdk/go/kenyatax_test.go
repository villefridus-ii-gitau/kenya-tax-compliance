package kenyataxsdk

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kenya-tax-compliance/kenya-tax-compliance/api"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/taxhub"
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
	// Avoid unused import warning
	_ = http.StatusOK
}
