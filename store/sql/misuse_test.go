package sql_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	sqlstore "github.com/villefridus-ii-gitau/kenya-tax-compliance/store/sql"
)

func TestNormalizeDialectSpellings(t *testing.T) {
	cases := map[string]sqlstore.Dialect{
		"": sqlstore.DialectSQLite, "sqlite": sqlstore.DialectSQLite, "SQLite3": sqlstore.DialectSQLite,
		"sqllite":  sqlstore.DialectSQLite,
		"postgres": sqlstore.DialectPostgres, "PostgreSQL": sqlstore.DialectPostgres,
		"pg": sqlstore.DialectPostgres, "psql": sqlstore.DialectPostgres, "postgre": sqlstore.DialectPostgres,
		"mysql": sqlstore.DialectMySQL, "MySQL": sqlstore.DialectMySQL, "mariadb": sqlstore.DialectMySQL, "mysq": sqlstore.DialectMySQL,
	}
	for in, want := range cases {
		got, err := sqlstore.NormalizeDialect(in)
		if err != nil || got != want {
			t.Errorf("NormalizeDialect(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"sqlserver", "oracle", "mssql"} {
		if _, err := sqlstore.NormalizeDialect(in); err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Errorf("NormalizeDialect(%q): expected not-supported error, got %v", in, err)
		}
	}
	if _, err := sqlstore.NormalizeDialect("banana"); err == nil || !strings.Contains(err.Error(), "banana") {
		t.Errorf("nonsense dialect: %v", err)
	}
}

func TestSQLStoreSchemaAndDoubleCloseForgiveness(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "misuse.db")
	if _, err := sqlstore.Open(dsn, sqlstore.Options{Dialect: "sqlite", SchemaName: "myschema"}); err == nil {
		t.Error("schema name with sqlite silently ignored; expected error")
	} else if !strings.Contains(err.Error(), "postgres") {
		t.Errorf("schema error should guide to postgres: %v", err)
	}
	st, err := sqlstore.Open(dsn, sqlstore.Options{Dialect: "sqllite"})
	if err != nil {
		t.Fatalf("misspelled sqlite should open: %v", err)
	}
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("first close: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("second close (defer+explicit pattern) must be forgiven: %v", err)
	}
}

func TestSQLStoreNilReceiverAndArgs(t *testing.T) {
	ctx := context.Background()
	var nilStore *sqlstore.Store
	if err := nilStore.Migrate(ctx); err == nil {
		t.Error("nil store Migrate should error")
	}
	if _, err := nilStore.GetSeller(ctx, "t1"); err == nil {
		t.Error("nil store GetSeller should error")
	}
	if err := nilStore.SaveSeller(ctx, nil); err == nil {
		t.Error("nil store SaveSeller should error")
	}
	if nilStore.DriverInfo() != "sql:uninitialized" {
		t.Errorf("nil DriverInfo = %q", nilStore.DriverInfo())
	}
	if err := nilStore.Close(); err != nil {
		t.Errorf("nil store Close should be a forgiving no-op: %v", err)
	}

	open, err := sqlstore.Open(filepath.Join(t.TempDir(), "nilargs.db"), sqlstore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	if err := open.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := open.SaveSeller(ctx, nil); err == nil {
		t.Error("SaveSeller(nil) accepted")
	}
	if err := open.SaveDocument(nil, nil); err == nil {
		t.Error("SaveDocument(nil ctx, nil doc) accepted")
	}
	if err := open.AppendAuditAtomic(ctx, nil, nil); err == nil {
		t.Error("AppendAuditAtomic(nil, nil) accepted")
	}
	if _, err := open.GetSeller(nil, "missing"); err == nil {
		t.Error("GetSeller with nil context should not panic (error expected here is ErrNotFound value check below)")
	}
}
