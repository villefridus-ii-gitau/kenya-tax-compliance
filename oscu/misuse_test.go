package oscu

import (
	"context"
	"strings"
	"testing"
)

func TestNormalizeEnvironmentSpellings(t *testing.T) {
	cases := map[string]Environment{
		"": EnvDisabled, "DISABLED": EnvDisabled, "disabled": EnvDisabled, "off": EnvDisabled,
		"LOCAL": EnvLocal, "local": EnvLocal, "Simulator": EnvLocal, "dev": EnvLocal, "locl": EnvLocal,
		"SANDBOX": EnvSandbox, "sandbox": EnvSandbox, "sbx": EnvSandbox, "staging": EnvSandbox, "sanddbox": EnvSandbox,
		"PRODUCTION": EnvProduction, "production": EnvProduction, "prod": EnvProduction, "live": EnvProduction,
		"Production ": EnvProduction,
	}
	for in, want := range cases {
		got, err := NormalizeEnvironment(in)
		if err != nil || got != want {
			t.Errorf("NormalizeEnvironment(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"banana", "prodution-server-1", "preprod-eu"} {
		if _, err := NormalizeEnvironment(in); err == nil {
			t.Errorf("NormalizeEnvironment(%q) accepted", in)
		}
	}
	if got, err := NormalizeEnvironment("produuction"); err != nil || got != EnvProduction {
		t.Errorf("one-edit production misspelling: %q, %v", got, err)
	}
	if _, err := NormalizeEnvironment("prodocshun"); err == nil {
		t.Error("garbled environment accepted")
	} else if !strings.Contains(err.Error(), "unknown OSCU environment") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestNormalizeEvidenceSourceSpellings(t *testing.T) {
	cases := map[string]EvidenceSource{
		"PROVIDER": EvidenceProvider, "production": EvidenceProvider,
		"local_fixture": EvidenceLocalFixture, "local": EvidenceLocalFixture, "simulator": EvidenceLocalFixture,
		"Sandbox": EvidenceSandbox, "operator": EvidenceOperator, "none": EvidenceNone,
	}
	for in, want := range cases {
		got, err := NormalizeEvidenceSource(in)
		if err != nil || got != want {
			t.Errorf("NormalizeEvidenceSource(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := NormalizeEvidenceSource("banana"); err == nil {
		t.Error("nonsense evidence source accepted")
	}
}

func TestHTTPClientMisuse(t *testing.T) {
	var nilClient *HTTPClient
	if nilClient.Available() {
		t.Error("nil client Available")
	}
	if nilClient.Environment() != EnvDisabled {
		t.Error("nil client Environment")
	}
	if nilClient.ConfigError() == nil {
		t.Error("nil client ConfigError should error")
	}
	if _, err := nilClient.SelectCodeList(nil, &LastReqRequest{}); err == nil {
		t.Error("nil client request should error, not panic")
	}
	// Lowercase/misspelled providers resolve; nonsense is a config error
	// that names the value instead of silently disabling the transport.
	c := NewHTTPClient(ClientConfig{Environment: "sandbox", BaseURL: "https://example.invalid/etims-api", CmcKey: " k "})
	if err := c.ConfigError(); err != nil {
		t.Fatalf("sandbox spelling: %v", err)
	}
	if c.Environment() != EnvSandbox || c.cfg.CmcKey != "k" {
		t.Errorf("normalized env/key: %q %q", c.Environment(), c.cfg.CmcKey)
	}
	bad := NewHTTPClient(ClientConfig{Environment: "banana"})
	if err := bad.ConfigError(); err == nil || !strings.Contains(err.Error(), "banana") {
		t.Errorf("bad env config error: %v", err)
	}
	if bad.Available() {
		t.Error("bad env transport must not be available")
	}
	// Verification URL follows the normalized environment and never
	// upgrades an unknown environment to the production verifier.
	if url := BuildVerificationURL("production", "P052296195S", "00", "ABC"); !strings.Contains(url, "etims.kra.go.ke") {
		t.Errorf("production verify url: %s", url)
	}
	if url := BuildVerificationURL("banana", "P052296195S", "00", "ABC"); strings.Contains(url, "api.kra") || strings.Contains(url, "&mode=") {
		t.Errorf("unknown env must use sandbox verifier: %s", url)
	}
}

func TestSimulatorZeroValueAndNilReceiver(t *testing.T) {
	ctx := context.Background()
	var zero Simulator // &Simulator{} instead of NewSimulator()
	resp, err := zero.SelectInitOsdcInfo(ctx, &InitOsdcRequest{TIN: "P052296195S", BranchID: "00"})
	if err != nil || resp.Data.Info.SDCID == "" {
		t.Fatalf("zero simulator init: %+v %v", resp, err)
	}
	if _, err := zero.SaveItem(ctx, &SaveItemRequest{ItemCode: "I1", ItemClassCode: "43231500"}); err != nil {
		t.Fatalf("zero simulator SaveItem: %v", err)
	}
	if _, err := zero.SaveStockMaster(ctx, &SaveStockMasterRequest{ItemCode: "I1"}); err != nil {
		t.Fatalf("zero simulator SaveStockMaster: %v", err)
	}

	var nilSim *Simulator
	if _, err := nilSim.SelectCodeList(ctx, &LastReqRequest{}); err == nil {
		t.Error("nil simulator should error, not panic")
	}
	nilSim.SetRequireCmcKey(true) // must not panic
	if _, err := nilSim.SaveTrnsSalesOsdc(ctx, &SaveSaleRequest{}); err == nil {
		t.Error("nil simulator sale should error")
	}
}
