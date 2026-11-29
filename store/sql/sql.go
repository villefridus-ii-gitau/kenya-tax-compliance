// Package sql implements store.Store over relational SQL databases
// (SQLite, PostgreSQL, MySQL/MariaDB, SQL Server, Oracle) with configurable
// table prefixes for safe shared-database mounting.
package sql

import (
	"context"
	stdsql "database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/kenya-tax-compliance/kenya-tax-compliance/store"
)

// Dialect selects the SQL database engine.
type Dialect string

const (
	DialectPostgres  Dialect = "postgres"
	DialectMySQL     Dialect = "mysql"
	DialectSQLite    Dialect = "sqlite"
	DialectSQLServer Dialect = "sqlserver"
	DialectOracle    Dialect = "oracle"
)

// Options configures SQL Store dialect, table prefix, and optional schema.
type Options struct {
	Dialect     Dialect
	TablePrefix string
	SchemaName  string
}

// Store implements store.Store and store.AtomicAuditAppender over *sql.DB.
type Store struct {
	db     *stdsql.DB
	opts   Options
	ownsDB bool
}

var safeIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func normalizeOptions(opts Options) (Options, error) {
	if opts.Dialect == "" {
		opts.Dialect = DialectSQLite
	}
	switch strings.ToLower(strings.TrimSpace(string(opts.Dialect))) {
	case "postgres", "postgresql":
		opts.Dialect = DialectPostgres
	case "mysql":
		opts.Dialect = DialectMySQL
	case "sqlite", "sqlite3":
		opts.Dialect = DialectSQLite
	case "sqlserver", "mssql":
		opts.Dialect = DialectSQLServer
	case "oracle":
		opts.Dialect = DialectOracle
	default:
		return opts, fmt.Errorf("unsupported SQL dialect %q", opts.Dialect)
	}
	if opts.TablePrefix == "" {
		opts.TablePrefix = "ktc_"
	}
	if !safeIdent.MatchString(opts.TablePrefix) {
		return opts, fmt.Errorf("invalid table prefix %q", opts.TablePrefix)
	}
	if opts.SchemaName != "" && !safeIdent.MatchString(opts.SchemaName) {
		return opts, fmt.Errorf("invalid schema name %q", opts.SchemaName)
	}
	return opts, nil
}

// Open opens a dedicated SQL database connection for the configured dialect and DSN.
func Open(dsn string, opts Options) (*Store, error) {
	norm, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}
	driverName := string(norm.Dialect)
	if norm.Dialect == DialectSQLite && !hasDriver("sqlite") && hasDriver("sqlite3") {
		driverName = "sqlite3"
	}
	if !hasDriver(driverName) {
		return nil, fmt.Errorf("SQL driver %q is not registered (import _ \"github.com/kenya-tax-compliance/kenya-tax-compliance/store/sql/drivers\")", driverName)
	}
	db, err := stdsql.Open(driverName, dsn)
	if err != nil {
		return nil, err
	}
	if norm.Dialect == DialectSQLite {
		// Prevent SQLITE_BUSY under concurrent -race operations.
		db.SetMaxOpenConns(1)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping %s: %w", norm.Dialect, err)
	}
	return &Store{db: db, opts: norm, ownsDB: true}, nil
}

// NewFromStdDB wraps a host application's existing *sql.DB (shared DB mode).
func NewFromStdDB(db *stdsql.DB, opts Options) (*Store, error) {
	if db == nil {
		return nil, errors.New("sql.DB is required")
	}
	norm, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, opts: norm, ownsDB: false}, nil
}

func hasDriver(name string) bool {
	for _, d := range stdsql.Drivers() {
		if d == name {
			return true
		}
	}
	return false
}

func (s *Store) tbl(name string) string {
	t := s.opts.TablePrefix + name
	if s.opts.SchemaName != "" && s.opts.Dialect == DialectPostgres {
		return s.opts.SchemaName + "." + t
	}
	return t
}

func (s *Store) ph(idx int) string {
	switch s.opts.Dialect {
	case DialectPostgres:
		return fmt.Sprintf("$%d", idx)
	case DialectSQLServer:
		return fmt.Sprintf("@p%d", idx)
	case DialectOracle:
		return fmt.Sprintf(":%d", idx)
	default:
		return "?"
	}
}

func (s *Store) rebind(query string) string {
	if s.opts.Dialect == DialectMySQL || s.opts.Dialect == DialectSQLite {
		return query
	}
	var b strings.Builder
	idx := 1
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			b.WriteString(s.ph(idx))
			idx++
		} else {
			b.WriteByte(query[i])
		}
	}
	return b.String()
}

func (s *Store) Close() error {
	if s.ownsDB && s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *Store) DriverInfo() string {
	return fmt.Sprintf("sql:%s(prefix=%s)", s.opts.Dialect, s.opts.TablePrefix)
}

// TableNames returns the 9 managed SQL table names.
func (s *Store) TableNames() []string {
	bases := []string{
		"sellers", "invoice_counters", "documents", "attempts",
		"items", "purchases", "stock_movements", "webhooks", "audit_log",
	}
	out := make([]string, len(bases))
	for i, b := range bases {
		out[i] = s.tbl(b)
	}
	return out
}

func (s *Store) Migrate(ctx context.Context) error {
	if s.opts.SchemaName != "" && s.opts.Dialect == DialectPostgres {
		if _, err := s.db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS "+s.opts.SchemaName); err != nil {
			return err
		}
	}
	stmts := []string{
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			tenant_id VARCHAR(128) PRIMARY KEY,
			tin VARCHAR(32) NOT NULL,
			branch_id VARCHAR(16) NOT NULL,
			device_serial VARCHAR(128) NOT NULL,
			payload TEXT NOT NULL,
			updated_at VARCHAR(64) NOT NULL
		)`, s.tbl("sellers")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			counter_key VARCHAR(255) PRIMARY KEY,
			last_no BIGINT NOT NULL
		)`, s.tbl("invoice_counters")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id VARCHAR(128) NOT NULL,
			tenant_id VARCHAR(128) NOT NULL,
			idempotency_key VARCHAR(255),
			trader_invoice_no VARCHAR(128),
			document_type VARCHAR(32) NOT NULL,
			status VARCHAR(48) NOT NULL,
			invoice_number BIGINT NOT NULL,
			payload TEXT NOT NULL,
			created_at VARCHAR(64) NOT NULL,
			PRIMARY KEY (tenant_id, id)
		)`, s.tbl("documents")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id VARCHAR(128) PRIMARY KEY,
			tenant_id VARCHAR(128) NOT NULL,
			document_id VARCHAR(128) NOT NULL,
			attempt_number INT NOT NULL,
			payload TEXT NOT NULL,
			created_at VARCHAR(64) NOT NULL
		)`, s.tbl("attempts")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			tenant_id VARCHAR(128) NOT NULL,
			item_code VARCHAR(128) NOT NULL,
			payload TEXT NOT NULL,
			updated_at VARCHAR(64) NOT NULL,
			PRIMARY KEY (tenant_id, item_code)
		)`, s.tbl("items")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id VARCHAR(128) PRIMARY KEY,
			tenant_id VARCHAR(128) NOT NULL,
			payload TEXT NOT NULL,
			created_at VARCHAR(64) NOT NULL
		)`, s.tbl("purchases")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id VARCHAR(128) PRIMARY KEY,
			tenant_id VARCHAR(128) NOT NULL,
			payload TEXT NOT NULL,
			created_at VARCHAR(64) NOT NULL
		)`, s.tbl("stock_movements")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			provider VARCHAR(64) NOT NULL,
			event_key VARCHAR(255) NOT NULL,
			tenant_id VARCHAR(128),
			received_at VARCHAR(64) NOT NULL,
			PRIMARY KEY (provider, event_key)
		)`, s.tbl("webhooks")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id VARCHAR(128) NOT NULL,
			tenant_id VARCHAR(128) NOT NULL,
			seq BIGINT NOT NULL,
			entry_hash VARCHAR(128) NOT NULL,
			payload TEXT NOT NULL,
			created_at VARCHAR(64) NOT NULL,
			PRIMARY KEY (tenant_id, seq)
		)`, s.tbl("audit_log")),
	}
	for _, stmt := range stmts {
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	return nil
}

func (s *Store) NextInvoiceNumber(ctx context.Context, tenantID, tin, branchID, deviceSerial string) (int64, error) {
	key := tenantID + "|" + tin + "|" + branchID + "|" + deviceSerial
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var current int64
	err = tx.QueryRowContext(ctx, s.rebind(fmt.Sprintf(`SELECT last_no FROM %s WHERE counter_key = ?`, s.tbl("invoice_counters"))), key).Scan(&current)
	if errors.Is(err, stdsql.ErrNoRows) {
		current = 1
		if _, err := tx.ExecContext(ctx, s.rebind(fmt.Sprintf(`INSERT INTO %s (counter_key, last_no) VALUES (?, ?)`, s.tbl("invoice_counters"))), key, current); err != nil {
			return 0, err
		}
	} else if err != nil {
		return 0, err
	} else {
		current++
		if _, err := tx.ExecContext(ctx, s.rebind(fmt.Sprintf(`UPDATE %s SET last_no = ? WHERE counter_key = ?`, s.tbl("invoice_counters"))), current, key); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return current, nil
}

func (s *Store) SaveSeller(ctx context.Context, sc *store.SellerConfig) error {
	raw, err := json.Marshal(sc)
	if err != nil {
		return err
	}
	now := sc.UpdatedAt.UTC().Format(time.RFC3339Nano)
	del := fmt.Sprintf(`DELETE FROM %s WHERE tenant_id = ?`, s.tbl("sellers"))
	if _, err := s.db.ExecContext(ctx, s.rebind(del), sc.TenantID); err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (tenant_id, tin, branch_id, device_serial, payload, updated_at) VALUES (?, ?, ?, ?, ?, ?)`, s.tbl("sellers"))
	_, err = s.db.ExecContext(ctx, s.rebind(ins), sc.TenantID, sc.TIN, sc.BranchID, sc.DeviceSerial, string(raw), now)
	return err
}

func (s *Store) GetSeller(ctx context.Context, tenantID string) (*store.SellerConfig, error) {
	var raw string
	q := fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id = ?`, s.tbl("sellers"))
	err := s.db.QueryRowContext(ctx, s.rebind(q), tenantID).Scan(&raw)
	if errors.Is(err, stdsql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var out store.SellerConfig
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Store) SaveDocument(ctx context.Context, d *store.FiscalDocument) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	del := fmt.Sprintf(`DELETE FROM %s WHERE tenant_id = ? AND id = ?`, s.tbl("documents"))
	if _, err := tx.ExecContext(ctx, s.rebind(del), d.TenantID, d.ID); err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, idempotency_key, trader_invoice_no, document_type, status, invoice_number, payload, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, s.tbl("documents"))
	if _, err := tx.ExecContext(ctx, s.rebind(ins),
		d.ID, d.TenantID, d.IdempotencyKey, d.TraderInvoiceNumber,
		string(d.DocumentType), string(d.Status), d.InvoiceNumber,
		string(raw), d.CreatedAt.UTC().Format(time.RFC3339Nano),
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) scanDocRow(q string, args ...any) (*store.FiscalDocument, error) {
	var raw string
	err := s.db.QueryRow(s.rebind(q), args...).Scan(&raw)
	if errors.Is(err, stdsql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var out store.FiscalDocument
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Store) GetDocument(ctx context.Context, tenantID, id string) (*store.FiscalDocument, error) {
	return s.scanDocRowCtx(ctx, fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id = ? AND id = ?`, s.tbl("documents")), tenantID, id)
}

func (s *Store) GetDocumentByIdempotencyKey(ctx context.Context, tenantID, key string) (*store.FiscalDocument, error) {
	return s.scanDocRowCtx(ctx, fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id = ? AND idempotency_key = ?`, s.tbl("documents")), tenantID, key)
}

func (s *Store) GetDocumentByTraderInvoiceNo(ctx context.Context, tenantID, trdInvcNo string) (*store.FiscalDocument, error) {
	return s.scanDocRowCtx(ctx, fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id = ? AND trader_invoice_no = ?`, s.tbl("documents")), tenantID, trdInvcNo)
}

func (s *Store) scanDocRowCtx(ctx context.Context, q string, args ...any) (*store.FiscalDocument, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, s.rebind(q), args...).Scan(&raw)
	if errors.Is(err, stdsql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var out store.FiscalDocument
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Store) ListDocuments(ctx context.Context, f store.Filter) ([]*store.FiscalDocument, error) {
	var conds []string
	var args []any
	if f.TenantID != "" {
		conds = append(conds, "tenant_id = ?")
		args = append(args, f.TenantID)
	}
	if f.Status != "" {
		conds = append(conds, "status = ?")
		args = append(args, string(f.Status))
	}
	if f.DocumentType != "" {
		conds = append(conds, "document_type = ?")
		args = append(args, string(f.DocumentType))
	}
	q := fmt.Sprintf(`SELECT payload FROM %s`, s.tbl("documents"))
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	q += " ORDER BY created_at DESC"
	rows, err := s.db.QueryContext(ctx, s.rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*store.FiscalDocument
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var d store.FiscalDocument
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			return nil, err
		}
		if f.From != nil && d.CreatedAt.Before(*f.From) {
			continue
		}
		if f.To != nil && d.CreatedAt.After(*f.To) {
			continue
		}
		out = append(out, &d)
		if f.Limit > 0 && len(out) >= f.Limit {
			break
		}
	}
	return out, rows.Err()
}

func (s *Store) SaveAttempt(ctx context.Context, a *store.FiscalAttempt) error {
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, document_id, attempt_number, payload, created_at) VALUES (?, ?, ?, ?, ?, ?)`, s.tbl("attempts"))
	_, err = s.db.ExecContext(ctx, s.rebind(ins), a.ID, a.TenantID, a.DocumentID, a.AttemptNumber, string(raw), a.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) ListAttempts(ctx context.Context, tenantID, documentID string) ([]*store.FiscalAttempt, error) {
	q := fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id = ? AND document_id = ? ORDER BY attempt_number ASC`, s.tbl("attempts"))
	rows, err := s.db.QueryContext(ctx, s.rebind(q), tenantID, documentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*store.FiscalAttempt
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var a store.FiscalAttempt
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

func (s *Store) SaveItem(ctx context.Context, item *store.CatalogItem) error {
	raw, err := json.Marshal(item)
	if err != nil {
		return err
	}
	del := fmt.Sprintf(`DELETE FROM %s WHERE tenant_id = ? AND item_code = ?`, s.tbl("items"))
	if _, err := s.db.ExecContext(ctx, s.rebind(del), item.TenantID, item.ItemCode); err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (tenant_id, item_code, payload, updated_at) VALUES (?, ?, ?, ?)`, s.tbl("items"))
	_, err = s.db.ExecContext(ctx, s.rebind(ins), item.TenantID, item.ItemCode, string(raw), item.UpdatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) GetItem(ctx context.Context, tenantID, itemCode string) (*store.CatalogItem, error) {
	var raw string
	q := fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id = ? AND item_code = ?`, s.tbl("items"))
	err := s.db.QueryRowContext(ctx, s.rebind(q), tenantID, itemCode).Scan(&raw)
	if errors.Is(err, stdsql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var out store.CatalogItem
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Store) ListItems(ctx context.Context, tenantID string) ([]*store.CatalogItem, error) {
	q := fmt.Sprintf(`SELECT payload FROM %s`, s.tbl("items"))
	var args []any
	if tenantID != "" {
		q += " WHERE tenant_id = ?"
		args = append(args, tenantID)
	}
	q += " ORDER BY item_code ASC"
	rows, err := s.db.QueryContext(ctx, s.rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*store.CatalogItem
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var it store.CatalogItem
		if err := json.Unmarshal([]byte(raw), &it); err != nil {
			return nil, err
		}
		out = append(out, &it)
	}
	return out, rows.Err()
}

func (s *Store) SavePurchase(ctx context.Context, p *store.PurchaseRecord) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, payload, created_at) VALUES (?, ?, ?, ?)`, s.tbl("purchases"))
	_, err = s.db.ExecContext(ctx, s.rebind(ins), p.ID, p.TenantID, string(raw), p.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) ListPurchases(ctx context.Context, f store.Filter) ([]*store.PurchaseRecord, error) {
	q := fmt.Sprintf(`SELECT payload FROM %s`, s.tbl("purchases"))
	var args []any
	if f.TenantID != "" {
		q += " WHERE tenant_id = ?"
		args = append(args, f.TenantID)
	}
	q += " ORDER BY created_at DESC"
	rows, err := s.db.QueryContext(ctx, s.rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*store.PurchaseRecord
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var p store.PurchaseRecord
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return nil, err
		}
		if f.From != nil && p.CreatedAt.Before(*f.From) {
			continue
		}
		if f.To != nil && p.CreatedAt.After(*f.To) {
			continue
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

func (s *Store) SaveStockMovement(ctx context.Context, m *store.StockMovement) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, payload, created_at) VALUES (?, ?, ?, ?)`, s.tbl("stock_movements"))
	_, err = s.db.ExecContext(ctx, s.rebind(ins), m.ID, m.TenantID, string(raw), m.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) ListStockMovements(ctx context.Context, f store.Filter) ([]*store.StockMovement, error) {
	q := fmt.Sprintf(`SELECT payload FROM %s`, s.tbl("stock_movements"))
	var args []any
	if f.TenantID != "" {
		q += " WHERE tenant_id = ?"
		args = append(args, f.TenantID)
	}
	q += " ORDER BY created_at DESC"
	rows, err := s.db.QueryContext(ctx, s.rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*store.StockMovement
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var mv store.StockMovement
		if err := json.Unmarshal([]byte(raw), &mv); err != nil {
			return nil, err
		}
		out = append(out, &mv)
	}
	return out, rows.Err()
}

func (s *Store) HasWebhookEvent(ctx context.Context, provider, eventKey string) (bool, error) {
	var x int
	q := fmt.Sprintf(`SELECT 1 FROM %s WHERE provider = ? AND event_key = ?`, s.tbl("webhooks"))
	err := s.db.QueryRowContext(ctx, s.rebind(q), provider, eventKey).Scan(&x)
	if errors.Is(err, stdsql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) SaveWebhookEvent(ctx context.Context, w *store.WebhookRecord) error {
	ins := fmt.Sprintf(`INSERT INTO %s (provider, event_key, tenant_id, received_at) VALUES (?, ?, ?, ?)`, s.tbl("webhooks"))
	_, err := s.db.ExecContext(ctx, s.rebind(ins), w.Provider, w.EventKey, w.TenantID, w.ReceivedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return store.ErrAlreadyExists
	}
	return nil
}

func (s *Store) AppendAudit(ctx context.Context, entry *store.AuditEntry) error {
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, seq, entry_hash, payload, created_at) VALUES (?, ?, ?, ?, ?, ?)`, s.tbl("audit_log"))
	_, err = s.db.ExecContext(ctx, s.rebind(ins), entry.ID, entry.TenantID, entry.Sequence, entry.EntryHash, string(raw), entry.Timestamp.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) AppendAuditAtomic(ctx context.Context, entry *store.AuditEntry, assign func(*store.AuditEntry) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var rawLast string
	q := fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id = ? ORDER BY seq DESC LIMIT 1`, s.tbl("audit_log"))
	err = tx.QueryRowContext(ctx, s.rebind(q), entry.TenantID).Scan(&rawLast)
	entry.Sequence, entry.PrevHash = 1, "GENESIS"
	if err == nil {
		var last store.AuditEntry
		if uerr := json.Unmarshal([]byte(rawLast), &last); uerr != nil {
			return uerr
		}
		entry.Sequence, entry.PrevHash = last.Sequence+1, last.EntryHash
	} else if !errors.Is(err, stdsql.ErrNoRows) {
		return err
	}

	if err := assign(entry); err != nil {
		return err
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, seq, entry_hash, payload, created_at) VALUES (?, ?, ?, ?, ?, ?)`, s.tbl("audit_log"))
	if _, err := tx.ExecContext(ctx, s.rebind(ins), entry.ID, entry.TenantID, entry.Sequence, entry.EntryHash, string(raw), entry.Timestamp.UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListAudit(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	q := fmt.Sprintf(`SELECT payload FROM %s`, s.tbl("audit_log"))
	var args []any
	if f.TenantID != "" {
		q += " WHERE tenant_id = ?"
		args = append(args, f.TenantID)
	}
	q += " ORDER BY tenant_id ASC, seq ASC"
	rows, err := s.db.QueryContext(ctx, s.rebind(q), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*store.AuditEntry
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var e store.AuditEntry
		if err := json.Unmarshal([]byte(raw), &e); err != nil {
			return nil, err
		}
		out = append(out, &e)
		if f.Limit > 0 && len(out) >= f.Limit {
			break
		}
	}
	return out, rows.Err()
}

func (s *Store) LastAudit(ctx context.Context, tenantID string) (*store.AuditEntry, error) {
	var raw string
	q := fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id = ? ORDER BY seq DESC LIMIT 1`, s.tbl("audit_log"))
	err := s.db.QueryRowContext(ctx, s.rebind(q), tenantID).Scan(&raw)
	if errors.Is(err, stdsql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var e store.AuditEntry
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		return nil, err
	}
	return &e, nil
}
