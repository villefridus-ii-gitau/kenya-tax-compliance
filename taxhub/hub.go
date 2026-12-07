// Package taxhub wires together Store, Audit, OSCU Transport, Tax Policy, and Fiscal Engine
// for both zero-config local/sandbox use and production SQL/SplitStore deployments.
package taxhub

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/audit"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/engine"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/money"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
	sqlstore "github.com/villefridus-ii-gitau/kenya-tax-compliance/store/sql"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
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
	AutoMigrate    bool // Create or upgrade managed tables during startup.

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

	APIAuthToken                  string
	AllowUnauthenticatedMutations bool
	DefaultTenant                 string
}

// TaxHub holds the wired components of Kenya Tax Compliance.
type TaxHub struct {
	Config Config
	Store  store.Store
	Audit  *audit.Logger
	OSCU   oscu.Transport
	Policy *tax.Policy
	Engine *engine.Engine

	closeOnce *sync.Once
	closeErr  error
}

// New constructs and migrates a TaxHub according to cfg.
//
// Provider spellings are normalized before use: Environment accepts
// "production"/"prod"/"Sandbox"/… and Dialect accepts "PostgreSQL"/"pg"/
// "sqlite3"/… (see oscu.NormalizeEnvironment and sqlstore.NormalizeDialect).
// A misspelled TIN, an unrecognized environment/dialect, or conflicting
// store settings (both SharedSQLDB and DSN) fail here with a specific
// message instead of surfacing later as a mysterious KRA or database error.
func New(ctx context.Context, cfg Config) (*TaxHub, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg.DefaultTenant = strings.TrimSpace(cfg.DefaultTenant)
	if cfg.DefaultTenant == "" {
		cfg.DefaultTenant = "default"
	}
	if err := store.ValidateTenantID(cfg.DefaultTenant); err != nil {
		return nil, err
	}
	if cfg.SharedSQLDB != nil && strings.TrimSpace(cfg.DSN) != "" {
		return nil, errors.New("taxhub config sets both SharedSQLDB and DSN: set only one (SharedSQLDB wraps the host pool; DSN opens a dedicated pool)")
	}
	if cfg.Environment == "" && cfg.OSCUTransport != nil {
		cfg.Environment = cfg.OSCUTransport.Environment()
	}
	if cfg.Environment != "" {
		norm, err := oscu.NormalizeEnvironment(string(cfg.Environment))
		if err != nil {
			return nil, fmt.Errorf("taxhub config: %w", err)
		}
		cfg.Environment = norm
	} else {
		cfg.Environment = oscu.EnvLocal
	}
	if cfg.OSCUTransport != nil {
		transportEnv, err := oscu.NormalizeEnvironment(string(cfg.OSCUTransport.Environment()))
		if err != nil {
			return nil, fmt.Errorf("custom OSCU transport reports an unknown environment %q: %w", cfg.OSCUTransport.Environment(), err)
		}
		if transportEnv != cfg.Environment {
			return nil, fmt.Errorf("custom OSCU transport environment %q must match the hub environment %q", transportEnv, cfg.Environment)
		}
	}
	if strings.TrimSpace(cfg.TIN) != "" {
		pin, err := money.NormalizeKRAPIN(cfg.TIN)
		if err != nil {
			return nil, fmt.Errorf("taxhub config TIN: %w", err)
		}
		cfg.TIN = pin
	}
	cfg.BranchID = strings.TrimSpace(cfg.BranchID)
	cfg.DeviceSerial = strings.TrimSpace(cfg.DeviceSerial)
	cfg.CmcKey = strings.TrimSpace(cfg.CmcKey)
	cfg.ServerURL = strings.TrimSpace(cfg.ServerURL)
	if cfg.Dialect != "" {
		dialect, err := sqlstore.NormalizeDialect(string(cfg.Dialect))
		if err != nil {
			return nil, fmt.Errorf("taxhub config: %w", err)
		}
		cfg.Dialect = dialect
	}
	if cfg.AuditDBDialect != "" {
		dialect, err := sqlstore.NormalizeDialect(string(cfg.AuditDBDialect))
		if err != nil {
			return nil, fmt.Errorf("taxhub audit config: %w", err)
		}
		cfg.AuditDBDialect = dialect
	}
	if (cfg.Dialect == sqlstore.DialectPostgres || cfg.Dialect == sqlstore.DialectMySQL) &&
		cfg.SharedSQLDB == nil && strings.TrimSpace(cfg.DSN) == "" && strings.TrimSpace(cfg.AuditDBDSN) == "" {
		return nil, fmt.Errorf("taxhub config sets dialect %q without a DSN or shared SQL pool: staying silent would fall back to an in-memory store and lose fiscal data; set DSN (or KTC_DB_DSN in the CLI)", cfg.Dialect)
	}
	if cfg.Environment == oscu.EnvProduction && cfg.SharedSQLDB == nil {
		if strings.TrimSpace(cfg.DSN) == "" || sqliteMemory(cfg.Dialect, cfg.DSN) {
			return nil, errors.New("production requires a persistent SQL store")
		}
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
		primary, err = sqlstore.OpenContext(ctx, cfg.DSN, sqlstore.Options{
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
		audStore, err := sqlstore.OpenContext(ctx, cfg.AuditDBDSN, sqlstore.Options{
			Dialect: audDialect, TablePrefix: cfg.TablePrefix, SchemaName: cfg.SchemaName,
		})
		if err != nil {
			_ = primary.Close()
			return nil, fmt.Errorf("open audit store: %w", err)
		}
		st = &store.SplitStore{Primary: primary, Audit: audStore}
	}

	if cfg.AutoMigrate {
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
		httpTransport := oscu.NewHTTPClient(oscu.ClientConfig{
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
		if err := httpTransport.ConfigError(); err != nil {
			_ = st.Close()
			return nil, err
		}
		transport = httpTransport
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
		Config:    cfg,
		Store:     st,
		Audit:     aud,
		OSCU:      transport,
		Policy:    cfg.Policy,
		Engine:    eng,
		closeOnce: &sync.Once{},
	}, nil
}

func sqliteMemory(dialect sqlstore.Dialect, dsn string) bool {
	switch strings.ToLower(strings.TrimSpace(string(dialect))) {
	case "", "sqlite", "sqlite3":
		name, query, _ := strings.Cut(strings.TrimSpace(dsn), "?")
		values, _ := url.ParseQuery(query)
		return name == ":memory:" || name == "file::memory:" || values.Get("mode") == "memory"
	default:
		return false
	}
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

// Close closes the underlying store. It is idempotent: repeated calls
// (e.g. an explicit Close plus a deferred Close) return the first result.
func (h *TaxHub) Close() error {
	if h == nil || h.Store == nil {
		return errors.New("tax hub is not initialized")
	}
	if h.closeOnce == nil {
		return h.Store.Close()
	}
	h.closeOnce.Do(func() { h.closeErr = h.Store.Close() })
	return h.closeErr
}
