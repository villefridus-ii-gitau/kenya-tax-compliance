package sql_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/kenya-tax-compliance/kenya-tax-compliance/audit"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/engine"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/oscu"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/store"
	sqlstore "github.com/kenya-tax-compliance/kenya-tax-compliance/store/sql"
	_ "github.com/kenya-tax-compliance/kenya-tax-compliance/store/sql/drivers"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/tax"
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
func TestFiscalTransactionsAcrossConnections(t *testing.T) {
	for _, tc := range []struct {
		dialect sqlstore.Dialect
		dsnEnv  string
	}{
		{sqlstore.DialectSQLite, ""},
		{sqlstore.DialectPostgres, "KTC_TEST_POSTGRES_DSN"},
		{sqlstore.DialectMySQL, "KTC_TEST_MYSQL_DSN"},
	} {
		t.Run(string(tc.dialect), func(t *testing.T) {
			var dsn string
			if tc.dsnEnv == "" {
				dsn = filepath.Join(t.TempDir(), "transactions.db")
			} else if dsn = os.Getenv(tc.dsnEnv); dsn == "" {
				t.Skip("set " + tc.dsnEnv + " for a disposable test database")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			opts := sqlstore.Options{
				Dialect: tc.dialect, TablePrefix: fmt.Sprintf("ktc_test_%x_", time.Now().UnixNano()),
			}
			a, err := sqlstore.OpenContext(ctx, dsn, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			if err := a.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			b, err := sqlstore.OpenContext(ctx, dsn, opts)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			if err := b.Migrate(ctx); err != nil {
				t.Fatalf("migrate existing schema: %v", err)
			}

			const parallel = 10
			numbers := make([]int64, parallel)
			var wg sync.WaitGroup
			for i := range numbers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					st := [2]*sqlstore.Store{a, b}[i%2]
					n, err := st.NextInvoiceNumberAfter(ctx, "counter", "P052296195S", "00", "DVC", 75)
					if err != nil {
						t.Error(err)
					}
					numbers[i] = n
				}()
			}
			wg.Wait()
			sort.Slice(numbers, func(i, j int) bool { return numbers[i] < numbers[j] })
			for i, n := range numbers {
				if n != 76+int64(i) {
					t.Fatalf("non-monotonic counter: %v", numbers)
				}
			}

			transport := &blockingSales{Simulator: oscu.NewSimulator(), started: make(chan struct{}), release: make(chan struct{})}
			first, err := engine.New(engine.Config{Store: a, OSCU: transport, Webhooks: engine.WebhookConfig{AllowUnauthenticatedInbound: true}})
			if err != nil {
				t.Fatal(err)
			}
			second, err := engine.New(engine.Config{Store: b, OSCU: transport, Webhooks: engine.WebhookConfig{AllowUnauthenticatedInbound: true}})
			if err != nil {
				t.Fatal(err)
			}
			_, err = first.ConfigureSeller(ctx, store.SellerConfig{TIN: "P052296195S", DeviceSerial: "DVC", LegalName: "Test Seller"})
			if err != nil {
				t.Fatal(err)
			}
			sale := engine.InvoiceRequest{IdempotencyKey: "order-1", Lines: []tax.PriceInput{{UnitPriceCents: 1000}}}
			done := make(chan error, 1)
			go func() {
				_, err := first.CreateInvoice(ctx, sale)
				done <- err
			}()
			waitForSubmission(t, ctx, transport.started, done)
			pending, err := second.CreateInvoice(ctx, sale)
			if !errors.Is(err, engine.ErrSubmissionPending) || pending == nil || pending.Document.Status != store.StatusSubmitting {
				t.Fatalf("same-key replay returned %v, %v", pending, err)
			}
			conflict := sale
			conflict.Lines = []tax.PriceInput{{UnitPriceCents: 2000}}
			if _, err := second.CreateInvoice(ctx, conflict); !errors.Is(err, engine.ErrIdempotencyConflict) {
				t.Fatalf("changed payload reused an idempotency key: %v", err)
			}
			transport.release <- struct{}{}
			if err := <-done; err != nil {
				t.Fatal(err)
			}

			credit := engine.CreditNoteRequest{OriginalDocumentID: pending.Document.ID}
			go func() {
				_, err := first.IssueCreditNote(ctx, credit)
				done <- err
			}()
			waitForSubmission(t, ctx, transport.started, done)
			if _, err := second.IssueCreditNote(ctx, credit); !errors.Is(err, engine.ErrCreditExceedsBalance) {
				t.Fatalf("in-flight credit did not reserve the balance: %v", err)
			}
			transport.release <- struct{}{}
			if err := <-done; err != nil {
				t.Fatal(err)
			}

			for _, eng := range []*engine.Engine{first, second} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if err := eng.ProcessInboundCallback(ctx, "", []byte("{}"), ""); err != nil {
						t.Error(err)
					}
				}()
			}
			wg.Wait()
			logger := audit.NewLogger(a)
			if _, err := logger.Record(ctx, audit.Event{
				TenantID: "default", Action: "large_integer", Details: map[string]any{"invoice": int64(9007199254740993)},
			}); err != nil {
				t.Fatal(err)
			}
			aud, err := logger.VerifyChain(ctx, "default")
			if err != nil || !aud.Valid || aud.EntryCount != 5 {
				t.Fatalf("expected valid audit chain with one callback: %+v, %v", aud, err)
			}
		})
	}
}

type blockingSales struct {
	*oscu.Simulator
	started, release chan struct{}
}

func (b *blockingSales) SaveTrnsSalesOsdc(ctx context.Context, req *oscu.SaveSaleRequest) (*oscu.SaveSaleResponse, error) {
	select {
	case b.started <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return b.Simulator.SaveTrnsSalesOsdc(ctx, req)
}

func waitForSubmission(t *testing.T, ctx context.Context, started <-chan struct{}, done <-chan error) {
	t.Helper()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("submission returned before calling OSCU: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}
