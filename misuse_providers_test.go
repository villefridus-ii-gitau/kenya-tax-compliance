package kenyatax_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	ktc "github.com/villefridus-ii-gitau/kenya-tax-compliance"
)

func TestQuickStartForgivesProviderSpellings(t *testing.T) {
	ctx := context.Background()
	client, err := ktc.QuickStart(ctx, ktc.QuickConfig{
		Environment:  ktc.Environment("local"),
		TIN:          "p052-296-195-s",
		BranchID:     "00",
		DeviceSerial: " KRASW001 ",
		LegalName:    " TEST MERCHANT LTD ",
		Dialect:      "sqllite",
	})
	if err != nil {
		t.Fatalf("misspelled-but-unambiguous providers rejected: %v", err)
	}
	defer client.Close()
	if err := client.Close(); err != nil {
		t.Fatalf("double close must be forgiven: %v", err)
	}
}

func TestQuickStartReportsAllProblemsAtOnce(t *testing.T) {
	_, err := ktc.QuickStart(context.Background(), ktc.QuickConfig{
		Environment: ktc.Environment("banana"),
		Dialect:     "sqlserver",
	})
	if err == nil {
		t.Fatal("expected ConfigError")
	}
	var cfgErr *ktc.ConfigError
	if ok := errors.As(err, &cfgErr); !ok {
		t.Fatalf("expected *ConfigError, got %T: %v", err, err)
	}
	joined := strings.Join(cfgErr.Problems, "\n")
	for _, want := range []string{"banana", "sqlserver", "TIN", "DeviceSerial", "LegalName"} {
		if !strings.Contains(joined, want) {
			t.Errorf("problems missing %q:\n%s", want, joined)
		}
	}
}

func TestTaxHubRejectsSilentStoreFallbacks(t *testing.T) {
	ctx := context.Background()
	if _, err := ktc.New(ctx, ktc.Config{Dialect: "postgres"}); err == nil || !strings.Contains(err.Error(), "DSN") {
		t.Errorf("postgres without DSN must not silently use memory: %v", err)
	}
	if _, err := ktc.New(ctx, ktc.Config{Environment: "banana"}); err == nil || !strings.Contains(err.Error(), "banana") {
		t.Errorf("banana environment: %v", err)
	}
	if _, err := ktc.New(ctx, ktc.Config{TIN: "not-a-pin"}); err == nil || !strings.Contains(err.Error(), "TIN") {
		t.Errorf("bad TIN: %v", err)
	}
	if _, err := ktc.New(nil, ktc.Config{}); err != nil {
		t.Errorf("nil context must be forgiven at construction: %v", err)
	}
}
