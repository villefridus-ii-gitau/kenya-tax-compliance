// Package taxhub wires together Store, Audit, OSCU Transport, Tax Policy, and Fiscal Engine
// for both zero-config local/sandbox use and production SQL/SplitStore deployments.
package taxhub

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kenya-tax-compliance/kenya-tax-compliance/audit"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/engine"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/oscu"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/store"
	sqlstore "github.com/kenya-tax-compliance/kenya-tax-compliance/store/sql"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/tax"
)

// Config configures a TaxHub instance.
type Config struct {
	Dialect        sqlstore.Dialect
	DSN            string
	SharedSQLDB    *stdsql.DB
	TablePrefix    string
	SchemaName     string
	AuditDBDialect sqlstore.Dialect
	AuditDBDSN     string
	AutoMigrate    bool

	Environment          oscu.Environment
	ServerURL            string
	TIN                  string
	BranchID             string
	DeviceSerial         string
	CmcKey               string
	SendCmcKeyInBody     bool
	HTTPTimeout          time.Duration
	RecoveryQueryEnabled bool
	OSCUTransport        oscu.Transport
	HTTPTransport        http.RoundTripper

	Policy   *tax.Policy
	Hooks    engine.Hooks
	Webhooks engine.WebhookConfig

	APIAuthToken                string
	AllowUnauthenticatedMutations bool
	DefaultTenant               string
}

// TaxHub holds the wired components of Kenya Tax Compliance.
type TaxHub struct {
	Config Config
	Store  store.Store
	Audit  *audit.Logger
	OSCU   oscu.Transport
	Policy *tax.Policy
	Engine *engine.Engine
}

// New constructs and migrates a TaxHub according to cfg.
func New(ctx context.Context, cfg Config) (*TaxHub, error) {
	if cfg.DefaultTenant == "" {
		cfg.DefaultTenant = "default"
	}
	if cfg.Environment == "" {
		cfg.Environment = oscu.EnvLocal
	}
	if cfg.Policy == nil {
		cfg.Policy = tax.DefaultPolicy()
	}

	var primary store.Store
	var err error
	switch {
	case cfg.SharedSQLDB != nil:
		primary, err = sqlstore.NewFromStdDB(cfg.SharedSQLDB, sqlstore.Options{
			Dialect: cfg.Dialect, TablePrefix: cfg.TablePrefix, SchemaName: cfg.SchemaName,
		})
	case strings.TrimSpace(cfg.DSN) != "":
		primary, err = sqlstore.Open(cfg.DSN, sqlstore.Options{
			Dialect: cfg.Dialect, TablePrefix: cfg.TablePrefix, SchemaName: cfg.SchemaName,
		})
	default:
		primary = store.NewMemoryStore()
	}
	if err != nil {
		return nil, err
	}

	st := primary
	if strings.TrimSpace(cfg.AuditDBDSN) != "" {
		audDialect := cfg.AuditDBDialect
		if audDialect == "" {
			audDialect = cfg.Dialect
		}
		audStore, err := sqlstore.Open(cfg.AuditDBDSN, sqlstore.Options{
			Dialect: audDialect, TablePrefix: cfg.TablePrefix, SchemaName: cfg.SchemaName,
		})
		if err != nil {
			_ = primary.Close()
			return nil, fmt.Errorf("open audit store: %w", err)
		}
		st = &store.SplitStore{Primary: primary, Audit: audStore}
	}

	if cfg.AutoMigrate || strings.TrimSpace(cfg.DSN) != "" || cfg.SharedSQLDB != nil {
		if err := st.Migrate(ctx); err != nil {
			_ = st.Close()
			return nil, err
		}
	}

	var transport oscu.Transport
	if cfg.OSCUTransport != nil {
		transport = cfg.OSCUTransport
	} else if cfg.Environment == oscu.EnvLocal {
		transport = oscu.NewSimulator()
	} else {
		transport = oscu.NewHTTPClient(oscu.ClientConfig{
			Environment:          cfg.Environment,
			BaseURL:              cfg.ServerURL,
			TIN:                  cfg.TIN,
			BranchID:             cfg.BranchID,
			DeviceSerial:         cfg.DeviceSerial,
			CmcKey:               cfg.CmcKey,
			SendCmcKeyInBody:     cfg.SendCmcKeyInBody,
			HTTPTimeout:          cfg.HTTPTimeout,
			RecoveryQueryEnabled: cfg.RecoveryQueryEnabled,
			HTTPTransport:        cfg.HTTPTransport,
		})
	}

	aud := audit.NewLogger(st)
	eng, err := engine.New(engine.Config{
		Store:         st,
		Audit:         aud,
		OSCU:          transport,
		Policy:        cfg.Policy,
		Hooks:         cfg.Hooks,
		Webhooks:      cfg.Webhooks,
		DefaultTenant: cfg.DefaultTenant,
	})
	if err != nil {
		_ = st.Close()
		return nil, err
	}

	return &TaxHub{
		Config: cfg,
		Store:  st,
		Audit:  aud,
		OSCU:   transport,
		Policy: cfg.Policy,
		Engine: eng,
	}, nil
}

// NewMemoryHub creates a zero-config in-memory TaxHub with local OSCU simulator
// and unauthenticated local mutations enabled for tests and development.
func NewMemoryHub() (*TaxHub, error) {
	return New(context.Background(), Config{
		Environment:                   oscu.EnvLocal,
		AllowUnauthenticatedMutations: true,
		Webhooks: engine.WebhookConfig{
			AllowUnauthenticatedInbound: true,
		},
	})
}

// Close closes the underlying store.
func (h *TaxHub) Close() error {
	if h == nil || h.Store == nil {
		return errors.New("tax hub is not initialized")
	}
	return h.Store.Close()
}
