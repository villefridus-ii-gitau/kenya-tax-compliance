package sql_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kenya-tax-compliance/kenya-tax-compliance/store"
	sqlstore "github.com/kenya-tax-compliance/kenya-tax-compliance/store/sql"
	_ "github.com/kenya-tax-compliance/kenya-tax-compliance/store/sql/drivers"
)

func TestSQLiteStoreLifecycle(t *testing.T) {
	ctx := context.Background()
	dsn := filepath.Join(t.TempDir(), "tax.db")
	st, err := sqlstore.Open(dsn, sqlstore.Options{Dialect: sqlstore.DialectSQLite, TablePrefix: "test_"})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if len(st.TableNames()) != 9 {
		t.Fatalf("expected 9 tables, got %d", len(st.TableNames()))
	}

	n1, err := st.NextInvoiceNumber(ctx, "t1", "P052296195S", "00", "DVC1")
	n2, err := st.NextInvoiceNumber(ctx, "t1", "P052296195S", "00", "DVC1")
	if err != nil || n1 != 1 || n2 != 2 {
		t.Fatalf("expected 1, 2; got %d, %d, err=%v", n1, n2, err)
	}

	doc := &store.FiscalDocument{
		ID: "d1", TenantID: "t1", IdempotencyKey: "k1", TraderInvoiceNumber: "TRD-1",
		DocumentType: store.DocSale, Status: store.StatusAccepted, InvoiceNumber: 1,
		TotalCents: 52200, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := st.SaveDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetDocument(ctx, "t1", "d1")
	if err != nil || got.TotalCents != 52200 {
		t.Fatalf("GetDocument failed: %v", err)
	}

	if err := st.AppendAuditAtomic(ctx, &store.AuditEntry{
		ID: "a1", TenantID: "t1", Timestamp: time.Now().UTC(), ActorID: "sys", Action: "test",
	}, func(e *store.AuditEntry) error {
		e.EntryHash = "hash1"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	last, err := st.LastAudit(ctx, "t1")
	if err != nil || last == nil || last.Sequence != 1 || last.PrevHash != "GENESIS" {
		t.Fatalf("LastAudit mismatch: %+v, err=%v", last, err)
	}
}
