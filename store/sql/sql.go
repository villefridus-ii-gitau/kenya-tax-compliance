// Package sql implements store.Store over relational SQL databases
// (SQLite, PostgreSQL, and MySQL-compatible databases) with configurable
// table prefixes for safe shared-database mounting.
package sql

import (
	"context"
	"crypto/sha256"
	stdsql "database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/internal/fuzzy"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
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
	db        *stdsql.DB
	opts      Options
	ownsDB    bool
	tx        *stdsql.Tx
	closeOnce *sync.Once
	closeErr  error
}

type queryer interface {
	ExecContext(context.Context, string, ...any) (stdsql.Result, error)
	QueryContext(context.Context, string, ...any) (*stdsql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *stdsql.Row
}

var errNilStore = errors.New("SQL store is not initialized")

func (s *Store) ready() error {
	if s == nil || s.db == nil {
		return errNilStore
	}
	return nil
}

func orBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (s *Store) queries() queryer {
	if s.tx != nil {
		return s.tx
	}
	return s.db
}

var safeIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var dialectAliases = map[string]Dialect{
	"": DialectSQLite, "sqlite": DialectSQLite, "sqlite3": DialectSQLite,
	"postgres": DialectPostgres, "postgresql": DialectPostgres, "pg": DialectPostgres, "psql": DialectPostgres,
	"mysql": DialectMySQL, "mariadb": DialectMySQL,
}

// NormalizeDialect resolves SQL dialect names case- and separator-insensitively
// ("PostgreSQL", "sqlite3", "pg", "mariadb") plus unambiguous misspellings
// ("postgre", "sqllite", "mysq"). Empty means SQLite, matching Options'
// default. Dialects this build cannot drive (sqlserver, oracle) are named
// as unsupported instead of being confused with a typo.
func NormalizeDialect(raw string) (Dialect, error) {
	key := fuzzy.Key(raw)
	if d, ok := dialectAliases[key]; ok {
		return d, nil
	}
	switch key {
	case "sqlserver", "sqlserver2012", "mssql", "oracle", "oracledb":
		return "", fmt.Errorf("SQL dialect %q is not supported by this build (supported: sqlite, postgres, mysql)", raw)
	}
	bestDist := 2
	var winners map[Dialect]bool
	for k, d := range dialectAliases {
		if k == "" || len([]rune(k)) < 4 {
			continue
		}
		if dist := fuzzy.Levenshtein(key, k); dist < bestDist {
			bestDist, winners = dist, map[Dialect]bool{d: true}
		} else if dist == bestDist && winners != nil {
			winners[d] = true
		}
	}
	if len(winners) == 1 {
		for d := range winners {
			return d, nil
		}
	}
	return "", fmt.Errorf("unsupported SQL dialect %q (supported: sqlite, postgres, mysql)%s",
		raw, fuzzy.DidYouMean(raw, []string{"sqlite", "postgres", "mysql", "postgresql", "sqlite3"}))
}

func normalizeOptions(opts Options) (Options, error) {
	dialect, err := NormalizeDialect(string(opts.Dialect))
	if err != nil {
		return opts, err
	}
	opts.Dialect = dialect
	if opts.TablePrefix == "" {
		opts.TablePrefix = "ktc_"
	}
	if !safeIdent.MatchString(opts.TablePrefix) {
		return opts, fmt.Errorf("invalid table prefix %q", opts.TablePrefix)
	}
	// Leave room for suffixes within PostgreSQL's 63-byte identifier limit.
	if len(opts.TablePrefix) > 40 {
		return opts, errors.New("SQL table prefix cannot exceed 40 characters")
	}
	if opts.SchemaName != "" && (!safeIdent.MatchString(opts.SchemaName) || len(opts.SchemaName) > 63) {
		return opts, fmt.Errorf("invalid schema name %q", opts.SchemaName)
	}
	if opts.SchemaName != "" && opts.Dialect != DialectPostgres {
		return opts, fmt.Errorf("schema name %q is only supported with the postgres dialect (got %s); remove SchemaName or use PostgreSQL", opts.SchemaName, opts.Dialect)
	}
	return opts, nil
}

// Open opens a dedicated SQL database connection for the configured dialect and DSN.
func Open(dsn string, opts Options) (*Store, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return OpenContext(ctx, dsn, opts)
}

// OpenContext opens and pings a dedicated database using ctx.
func OpenContext(ctx context.Context, dsn string, opts Options) (*Store, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	norm, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}
	driverName := string(norm.Dialect)
	if norm.Dialect == DialectSQLite && !hasDriver("sqlite") && hasDriver("sqlite3") {
		driverName = "sqlite3"
	}
	if !hasDriver(driverName) {
		return nil, fmt.Errorf("SQL driver %q is not registered (import _ \"github.com/villefridus-ii-gitau/kenya-tax-compliance/store/sql/drivers\")", driverName)
	}
	db, err := stdsql.Open(driverName, dsn)
	if err != nil {
		return nil, err
	}
	if norm.Dialect == DialectSQLite {
		// Keep in-memory databases on one connection and serialize local writers.
		db.SetMaxOpenConns(1)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping %s: %w", norm.Dialect, err)
	}
	return &Store{db: db, opts: norm, ownsDB: true, closeOnce: &sync.Once{}}, nil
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
	return &Store{db: db, opts: norm, ownsDB: false, closeOnce: &sync.Once{}}, nil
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

// Close releases a store-owned connection pool. It is idempotent: a second
// (or later) Close is a no-op returning the first Close's result, so the
// common "defer Close plus an explicit Close" pattern cannot error.
// A shared (NewFromStdDB) pool is never closed here.
func (s *Store) Close() error {
	if s == nil || !s.ownsDB || s.db == nil {
		return nil
	}
	if s.closeOnce == nil {
		return s.db.Close()
	}
	s.closeOnce.Do(func() { s.closeErr = s.db.Close() })
	return s.closeErr
}

func (s *Store) DriverInfo() string {
	if s == nil || s.db == nil {
		return "sql:uninitialized"
	}
	return fmt.Sprintf("sql:%s(prefix=%s)", s.opts.Dialect, s.opts.TablePrefix)
}

// TableNames returns the 9 managed SQL table names.
func (s *Store) TableNames() []string {
	if s == nil {
		return nil
	}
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
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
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
		if s.opts.Dialect == DialectMySQL {
			stmt = strings.ReplaceAll(stmt, "payload TEXT", "payload LONGTEXT")
			stmt += " ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin"
		}
		if _, err := s.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	if s.opts.Dialect == DialectMySQL {
		if err := s.migrateMySQL(ctx); err != nil {
			return fmt.Errorf("migrate MySQL: %w", err)
		}
	}
	for _, idx := range []struct{ table, suffix, columns string }{
		{"documents", "doc_idempotency", "tenant_id, idempotency_key"},
		{"documents", "doc_trader_number", "tenant_id, trader_invoice_no"},
		{"documents", "doc_type_status", "tenant_id, document_type, status"},
		{"attempts", "doc_attempts", "tenant_id, document_id, attempt_number"},
	} {
		if err := s.createIndex(ctx, idx.table, idx.suffix, idx.columns); err != nil {
			return fmt.Errorf("migrate index %s: %w", idx.suffix, err)
		}
	}
	return nil
}

func (s *Store) migrateMySQL(ctx context.Context) error {
	for _, table := range s.TableNames() {
		var engine, collation string
		if err := s.db.QueryRowContext(ctx, `SELECT engine, table_collation FROM information_schema.tables
			WHERE table_schema = DATABASE() AND table_name = ?`, table).Scan(&engine, &collation); err != nil {
			return err
		}
		if engine != "InnoDB" || collation != "utf8mb4_bin" {
			if _, err := s.db.ExecContext(ctx, "ALTER TABLE "+table+" ENGINE=InnoDB, CONVERT TO CHARACTER SET utf8mb4 COLLATE utf8mb4_bin"); err != nil {
				return err
			}
		}
		var narrowPayload int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.columns
			WHERE table_schema = DATABASE() AND table_name = ? AND column_name = 'payload'
			AND data_type <> 'longtext'`, table).Scan(&narrowPayload); err != nil {
			return err
		}
		if narrowPayload > 0 {
			if _, err := s.db.ExecContext(ctx, "ALTER TABLE "+table+" MODIFY payload LONGTEXT NOT NULL"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) createIndex(ctx context.Context, table, suffix, columns string) error {
	name := s.opts.TablePrefix + suffix
	q := "CREATE INDEX "
	if s.opts.Dialect == DialectMySQL {
		exists, err := s.mysqlIndexExists(ctx, table, name)
		if err != nil || exists {
			return err
		}
	} else {
		q += "IF NOT EXISTS "
	}
	_, err := s.db.ExecContext(ctx, q+name+" ON "+s.tbl(table)+" ("+columns+")")
	if err != nil && s.opts.Dialect == DialectMySQL {
		if exists, _ := s.mysqlIndexExists(ctx, table, name); exists {
			return nil
		}
	}
	return err
}

func (s *Store) mysqlIndexExists(ctx context.Context, table, name string) (bool, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.statistics
		WHERE table_schema = DATABASE() AND table_name = ? AND index_name = ?`, s.tbl(table), name).Scan(&count)
	return count > 0, err
}

func (s *Store) NextInvoiceNumber(ctx context.Context, tenantID, tin, branchID, deviceSerial string) (int64, error) {
	return s.NextInvoiceNumberAfter(ctx, tenantID, tin, branchID, deviceSerial, 0)
}

func (s *Store) NextInvoiceNumberAfter(ctx context.Context, tenantID, tin, branchID, deviceSerial string, last int64) (int64, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	ctx = orBackground(ctx)
	key := tenantID + "|" + tin + "|" + branchID + "|" + deviceSerial
	var current int64
	err := s.withLock(ctx, key, func(tx *stdsql.Tx) error {
		table := s.tbl("invoice_counters")
		q := s.rebind("SELECT last_no FROM " + table + " WHERE counter_key = ?")
		if err := tx.QueryRowContext(ctx, q, key).Scan(&current); err != nil {
			return err
		}
		current = max(current, last)
		if current == math.MaxInt64 {
			return store.ErrCounterExhausted
		}
		current++
		q = s.rebind("UPDATE " + table + " SET last_no = ? WHERE counter_key = ?")
		_, err := tx.ExecContext(ctx, q, current, key)
		return err
	})
	if err != nil {
		return 0, err
	}
	return current, nil
}

func (s *Store) WithFiscalDocuments(ctx context.Context, tenantID string, fn func(store.FiscalDocuments) error) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if fn == nil {
		return errors.New("fiscal transaction function is required")
	}
	key := fmt.Sprintf("fiscal:%x", sha256.Sum256([]byte(tenantID)))
	return s.withLock(ctx, key, func(tx *stdsql.Tx) error {
		scoped := *s
		scoped.tx = tx
		return fn(&scoped)
	})
}

// Take a database write lock before reading. PostgreSQL and MySQL lock the
// matching counter row. SQLite serializes writers to the same database file.
func (s *Store) withLock(ctx context.Context, key string, fn func(*stdsql.Tx) error) error {
	if s.opts.Dialect == DialectSQLite && s.ownsDB {
		conn, err := s.db.Conn(ctx)
		if err != nil {
			return err
		}
		defer conn.Close()
		if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout = 5000"); err != nil {
			return err
		}
		return s.lockTransaction(ctx, conn, key, fn)
	}
	return s.lockTransaction(ctx, s.db, key, fn)
}

type transactionStarter interface {
	BeginTx(context.Context, *stdsql.TxOptions) (*stdsql.Tx, error)
}

func (s *Store) lockTransaction(ctx context.Context, db transactionStarter, key string, fn func(*stdsql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	q := "INSERT INTO " + s.tbl("invoice_counters") + " (counter_key, last_no) VALUES (?, 0)"
	if s.opts.Dialect == DialectMySQL {
		q += " ON DUPLICATE KEY UPDATE last_no = last_no"
	} else {
		q += " ON CONFLICT (counter_key) DO UPDATE SET counter_key = excluded.counter_key"
	}
	if _, err := tx.ExecContext(ctx, s.rebind(q), key); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) upsert(ctx context.Context, table string, keys, columns []string, values ...any) error {
	names := append(append([]string(nil), keys...), columns...)
	q := "INSERT INTO " + s.tbl(table) + " (" + strings.Join(names, ", ") + ") VALUES (" +
		strings.TrimSuffix(strings.Repeat("?, ", len(values)), ", ") + ")"
	var updates []string
	if s.opts.Dialect == DialectMySQL {
		q += " ON DUPLICATE KEY UPDATE "
		values = append(values, values[len(keys):]...)
		for _, name := range columns {
			updates = append(updates, name+" = ?")
		}
	} else {
		q += " ON CONFLICT (" + strings.Join(keys, ", ") + ") DO UPDATE SET "
		for _, name := range columns {
			updates = append(updates, name+" = excluded."+name)
		}
	}
	_, err := s.queries().ExecContext(ctx, s.rebind(q+strings.Join(updates, ", ")), values...)
	return err
}

func (s *Store) SaveSeller(ctx context.Context, sc *store.SellerConfig) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if sc == nil {
		return errors.New("seller config is required")
	}
	raw, err := json.Marshal(sc)
	if err != nil {
		return err
	}
	now := sc.UpdatedAt.UTC().Format(time.RFC3339Nano)
	return s.upsert(ctx, "sellers", []string{"tenant_id"}, []string{"tin", "branch_id", "device_serial", "payload", "updated_at"},
		sc.TenantID, sc.TIN, sc.BranchID, sc.DeviceSerial, string(raw), now)
}

func (s *Store) GetSeller(ctx context.Context, tenantID string) (*store.SellerConfig, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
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
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if d == nil {
		return errors.New("fiscal document is required")
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return s.upsert(ctx, "documents", []string{"tenant_id", "id"},
		[]string{"idempotency_key", "trader_invoice_no", "document_type", "status", "invoice_number", "payload", "created_at"},
		d.TenantID, d.ID, d.IdempotencyKey, d.TraderInvoiceNumber,
		string(d.DocumentType), string(d.Status), d.InvoiceNumber,
		string(raw), d.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
}

func (s *Store) GetDocument(ctx context.Context, tenantID, id string) (*store.FiscalDocument, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	return s.scanDocRowCtx(ctx, fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id = ? AND id = ?`, s.tbl("documents")), tenantID, id)
}

func (s *Store) GetDocumentByIdempotencyKey(ctx context.Context, tenantID, key string) (*store.FiscalDocument, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	return s.scanDocRowCtx(ctx, fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id = ? AND idempotency_key = ?`, s.tbl("documents")), tenantID, key)
}

func (s *Store) GetDocumentByTraderInvoiceNo(ctx context.Context, tenantID, trdInvcNo string) (*store.FiscalDocument, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	return s.scanDocRowCtx(ctx, fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id = ? AND trader_invoice_no = ?`, s.tbl("documents")), tenantID, trdInvcNo)
}

func (s *Store) scanDocRowCtx(ctx context.Context, q string, args ...any) (*store.FiscalDocument, error) {
	var raw string
	err := s.queries().QueryRowContext(ctx, s.rebind(q), args...).Scan(&raw)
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
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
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
	q += " ORDER BY REPLACE(created_at, 'Z', '') DESC, id ASC"
	offset := max(f.Offset, 0)
	if f.Limit > 0 && f.From == nil && f.To == nil && f.OriginalDocumentID == "" {
		q += " LIMIT ? OFFSET ?"
		args = append(args, f.Limit, offset)
		offset = 0
	}
	rows, err := s.queries().QueryContext(ctx, s.rebind(q), args...)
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
		if f.OriginalDocumentID != "" && d.OriginalDocumentID != f.OriginalDocumentID {
			continue
		}
		if f.From != nil && d.CreatedAt.Before(*f.From) {
			continue
		}
		if f.To != nil && d.CreatedAt.After(*f.To) {
			continue
		}
		if offset > 0 {
			offset--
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
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if a == nil {
		return errors.New("fiscal attempt is required")
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, document_id, attempt_number, payload, created_at) VALUES (?, ?, ?, ?, ?, ?)`, s.tbl("attempts"))
	_, err = s.db.ExecContext(ctx, s.rebind(ins), a.ID, a.TenantID, a.DocumentID, a.AttemptNumber, string(raw), a.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) ListAttempts(ctx context.Context, tenantID, documentID string) ([]*store.FiscalAttempt, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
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
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if item == nil {
		return errors.New("catalog item is required")
	}
	raw, err := json.Marshal(item)
	if err != nil {
		return err
	}
	return s.upsert(ctx, "items", []string{"tenant_id", "item_code"}, []string{"payload", "updated_at"},
		item.TenantID, item.ItemCode, string(raw), item.UpdatedAt.UTC().Format(time.RFC3339Nano))
}

func (s *Store) GetItem(ctx context.Context, tenantID, itemCode string) (*store.CatalogItem, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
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
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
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
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if p == nil {
		return errors.New("purchase record is required")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, payload, created_at) VALUES (?, ?, ?, ?)`, s.tbl("purchases"))
	_, err = s.db.ExecContext(ctx, s.rebind(ins), p.ID, p.TenantID, string(raw), p.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) ListPurchases(ctx context.Context, f store.Filter) ([]*store.PurchaseRecord, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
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
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if m == nil {
		return errors.New("stock movement is required")
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, payload, created_at) VALUES (?, ?, ?, ?)`, s.tbl("stock_movements"))
	_, err = s.db.ExecContext(ctx, s.rebind(ins), m.ID, m.TenantID, string(raw), m.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) ListStockMovements(ctx context.Context, f store.Filter) ([]*store.StockMovement, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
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
	if err := s.ready(); err != nil {
		return false, err
	}
	ctx = orBackground(ctx)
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
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if w == nil {
		return errors.New("webhook record is required")
	}
	ins := fmt.Sprintf(`INSERT INTO %s (provider, event_key, tenant_id, received_at) VALUES (?, ?, ?, ?)`, s.tbl("webhooks"))
	_, err := s.db.ExecContext(ctx, s.rebind(ins), w.Provider, w.EventKey, w.TenantID, w.ReceivedAt.UTC().Format(time.RFC3339Nano))
	if err != nil {
		if exists, _ := s.HasWebhookEvent(ctx, w.Provider, w.EventKey); exists {
			return store.ErrAlreadyExists
		}
	}
	return err
}

func (s *Store) AppendAudit(ctx context.Context, entry *store.AuditEntry) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if entry == nil {
		return errors.New("audit entry is required")
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	ins := fmt.Sprintf(`INSERT INTO %s (id, tenant_id, seq, entry_hash, payload, created_at) VALUES (?, ?, ?, ?, ?, ?)`, s.tbl("audit_log"))
	_, err = s.db.ExecContext(ctx, s.rebind(ins), entry.ID, entry.TenantID, entry.Sequence, entry.EntryHash, string(raw), entry.Timestamp.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) AppendAuditAtomic(ctx context.Context, entry *store.AuditEntry, assign func(*store.AuditEntry) error) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if entry == nil || assign == nil {
		return errors.New("audit entry and hash assignment are required")
	}
	key := fmt.Sprintf("audit:%x", sha256.Sum256([]byte(entry.TenantID)))
	return s.withLock(ctx, key, func(tx *stdsql.Tx) error {
		return s.appendAudit(ctx, tx, entry, assign)
	})
}

func (s *Store) AppendWebhookAtomic(ctx context.Context, w *store.WebhookRecord, entry *store.AuditEntry, assign func(*store.AuditEntry) error) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if w == nil || entry == nil || assign == nil {
		return errors.New("webhook record, audit entry, and hash assignment are required")
	}
	key := fmt.Sprintf("audit:%x", sha256.Sum256([]byte(entry.TenantID)))
	return s.withLock(ctx, key, func(tx *stdsql.Tx) error {
		var existing int
		q := s.rebind("SELECT 1 FROM " + s.tbl("webhooks") + " WHERE provider = ? AND event_key = ?")
		err := tx.QueryRowContext(ctx, q, w.Provider, w.EventKey).Scan(&existing)
		if err == nil {
			return store.ErrAlreadyExists
		}
		if !errors.Is(err, stdsql.ErrNoRows) {
			return err
		}
		q = s.rebind("INSERT INTO " + s.tbl("webhooks") + " (provider, event_key, tenant_id, received_at) VALUES (?, ?, ?, ?)")
		if _, err := tx.ExecContext(ctx, q, w.Provider, w.EventKey, w.TenantID, w.ReceivedAt.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		return s.appendAudit(ctx, tx, entry, assign)
	})
}

func (s *Store) appendAudit(ctx context.Context, tx *stdsql.Tx, entry *store.AuditEntry, assign func(*store.AuditEntry) error) error {
	var rawLast string
	q := fmt.Sprintf(`SELECT payload FROM %s WHERE tenant_id = ? ORDER BY seq DESC LIMIT 1`, s.tbl("audit_log"))
	err := tx.QueryRowContext(ctx, s.rebind(q), entry.TenantID).Scan(&rawLast)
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
	_, err = tx.ExecContext(ctx, s.rebind(ins), entry.ID, entry.TenantID, entry.Sequence, entry.EntryHash, string(raw), entry.Timestamp.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *Store) ListAudit(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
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
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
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
