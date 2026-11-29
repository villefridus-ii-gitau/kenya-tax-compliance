package kenyatax

import (
	"context"
	"fmt"
	"strings"

	"github.com/kenya-tax-compliance/kenya-tax-compliance/engine"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/money"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/oscu"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/store"
)

// ConfigError aggregates all configuration issues in plain English so developers
// fix everything in one pass.
type ConfigError struct {
	Problems []string
}

func (e *ConfigError) Error() string {
	return fmt.Sprintf("kenyatax configuration has %d problem(s):\n - %s", len(e.Problems), strings.Join(e.Problems, "\n - "))
}

// QuickConfig is a simplified setup struct for QuickStart.
type QuickConfig struct {
	Environment   Environment
	ServerURL     string
	TIN           string
	BranchID      string
	DeviceSerial  string
	CmcKey        string
	LegalName     string
	TradingName   string
	Address       string
	City          string
	PostalCode    string
	Dialect       Dialect
	DSN           string
	APIAuthToken  string
	WebhookSecret string
	DefaultTenant string
	Hooks         Hooks
}

// QuickStart validates QuickConfig, opens the store, configures the seller,
// and returns a ready-to-use Client.
func QuickStart(ctx context.Context, q QuickConfig) (*Client, error) {
	var problems []string

	env := q.Environment
	if env == "" {
		env = EnvLocal
	}
	switch env {
	case EnvDisabled, EnvLocal, EnvSandbox, EnvProduction:
	default:
		problems = append(problems, fmt.Sprintf("invalid Environment %q (expected DISABLED, LOCAL, SANDBOX, or PRODUCTION)", q.Environment))
	}

	if q.TIN == "" {
		problems = append(problems, "TIN (seller KRA PIN, e.g. P052296195S) is required")
	} else if err := money.ValidateKRAPIN(q.TIN); err != nil {
		problems = append(problems, err.Error())
	}
	if strings.TrimSpace(q.DeviceSerial) == "" {
		problems = append(problems, "DeviceSerial (KRA eTIMS OSCU device serial) is required")
	}
	if strings.TrimSpace(q.LegalName) == "" && strings.TrimSpace(q.TradingName) == "" {
		problems = append(problems, "LegalName is required")
	}
	if env == EnvSandbox || env == EnvProduction {
		if strings.TrimSpace(q.CmcKey) == "" {
			problems = append(problems, fmt.Sprintf("CmcKey is required for %s environment", env))
		}
		if err := oscu.NewHTTPClient(oscu.ClientConfig{Environment: env, BaseURL: q.ServerURL}).ConfigError(); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if env == EnvProduction && strings.TrimSpace(q.DSN) == "" {
		problems = append(problems, "DSN is required for a persistent production store")
	}
	if len(problems) > 0 {
		return nil, &ConfigError{Problems: problems}
	}

	pin, _ := money.NormalizeKRAPIN(q.TIN)
	bhf := strings.TrimSpace(q.BranchID)
	if bhf == "" {
		bhf = "00"
	}

	client, err := New(ctx, Config{
		Dialect:                       q.Dialect,
		DSN:                           q.DSN,
		AutoMigrate:                   q.DSN != "",
		Environment:                   env,
		ServerURL:                     q.ServerURL,
		TIN:                           pin,
		BranchID:                      bhf,
		DeviceSerial:                  q.DeviceSerial,
		CmcKey:                        q.CmcKey,
		APIAuthToken:                  q.APIAuthToken,
		AllowUnauthenticatedMutations: q.APIAuthToken == "" && env == EnvLocal,
		DefaultTenant:                 q.DefaultTenant,
		Hooks:                         q.Hooks,
		Webhooks: engine.WebhookConfig{
			InboundSecret:               q.WebhookSecret,
			AllowUnauthenticatedInbound: q.WebhookSecret == "" && env == EnvLocal,
		},
	})
	if err != nil {
		return nil, err
	}

	if _, err := client.ConfigureSeller(ctx, store.SellerConfig{
		TenantID:     q.DefaultTenant,
		LegalName:    q.LegalName,
		TradingName:  q.TradingName,
		TIN:          pin,
		BranchID:     bhf,
		DeviceSerial: q.DeviceSerial,
		Address:      q.Address,
		City:         q.City,
		PostalCode:   q.PostalCode,
		Country:      "Kenya",
	}); err != nil {
		_ = client.Close()
		return nil, err
	}
	if env == EnvLocal {
		if _, err := client.InitializeDevice(ctx, q.DefaultTenant); err != nil {
			_ = client.Close()
			return nil, err
		}
	}
	return client, nil
}
