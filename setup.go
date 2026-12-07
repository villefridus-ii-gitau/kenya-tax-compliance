package kenyatax

import (
	"context"
	"fmt"
	"strings"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/engine"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/money"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
	sqlstore "github.com/villefridus-ii-gitau/kenya-tax-compliance/store/sql"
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
//
// Environment and Dialect provider spellings are forgiven ("prod",
// "production", "PostgreSQL", "pg", "sqlite3", plus unambiguous
// misspellings); every remaining problem is reported together in one
// ConfigError so the caller can fix all of them in a single pass.
func QuickStart(ctx context.Context, q QuickConfig) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var problems []string

	env := q.Environment
	if env == "" {
		env = EnvLocal
	} else if norm, err := oscu.NormalizeEnvironment(string(env)); err != nil {
		problems = append(problems, err.Error())
	} else {
		env = norm
	}

	dialect := q.Dialect
	if dialect != "" {
		norm, err := sqlstore.NormalizeDialect(string(dialect))
		if err != nil {
			problems = append(problems, err.Error())
		} else {
			dialect = norm
		}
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

	deviceSerial := strings.TrimSpace(q.DeviceSerial)
	client, err := New(ctx, Config{
		Dialect:                       dialect,
		DSN:                           q.DSN,
		AutoMigrate:                   q.DSN != "",
		Environment:                   env,
		ServerURL:                     q.ServerURL,
		TIN:                           pin,
		BranchID:                      bhf,
		DeviceSerial:                  deviceSerial,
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
		LegalName:    strings.TrimSpace(q.LegalName),
		TradingName:  strings.TrimSpace(q.TradingName),
		TIN:          pin,
		BranchID:     bhf,
		DeviceSerial: deviceSerial,
		Address:      strings.TrimSpace(q.Address),
		City:         strings.TrimSpace(q.City),
		PostalCode:   strings.TrimSpace(q.PostalCode),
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
