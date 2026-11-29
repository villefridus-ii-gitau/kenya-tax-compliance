// Package store defines the persistence contracts for kenya-tax-compliance,
// including in-memory, pure-Go SQL (SQLite/PostgreSQL/MySQL), SplitStore audit isolation,
// and NoSQL collection adapters.
package store

import (
	"context"
	"errors"
	"fmt"
)

var (
	ErrNotFound      = errors.New("record not found")
	ErrAlreadyExists = errors.New("record already exists")
)

// AtomicAuditAppender assigns sequence + prevHash and persists an AuditEntry in a single critical section.
type AtomicAuditAppender interface {
	AppendAuditAtomic(ctx context.Context, entry *AuditEntry, assign func(*AuditEntry) error) error
}

// Store is the persistence boundary for fiscal sellers, numbered documents, items,
// purchases, stock movements, webhook deduplication, and the SHA-256 audit chain.
type Store interface {
	Migrate(ctx context.Context) error
	Close() error
	DriverInfo() string

	NextInvoiceNumber(ctx context.Context, tenantID, tin, branchID, deviceSerial string) (int64, error)

	SaveSeller(ctx context.Context, s *SellerConfig) error
	GetSeller(ctx context.Context, tenantID string) (*SellerConfig, error)

	SaveDocument(ctx context.Context, d *FiscalDocument) error
	GetDocument(ctx context.Context, tenantID, id string) (*FiscalDocument, error)
	GetDocumentByIdempotencyKey(ctx context.Context, tenantID, key string) (*FiscalDocument, error)
	GetDocumentByTraderInvoiceNo(ctx context.Context, tenantID, trdInvcNo string) (*FiscalDocument, error)
	ListDocuments(ctx context.Context, f Filter) ([]*FiscalDocument, error)

	SaveAttempt(ctx context.Context, a *FiscalAttempt) error
	ListAttempts(ctx context.Context, tenantID, documentID string) ([]*FiscalAttempt, error)

	SaveItem(ctx context.Context, item *CatalogItem) error
	GetItem(ctx context.Context, tenantID, itemCode string) (*CatalogItem, error)
	ListItems(ctx context.Context, tenantID string) ([]*CatalogItem, error)

	SavePurchase(ctx context.Context, p *PurchaseRecord) error
	ListPurchases(ctx context.Context, f Filter) ([]*PurchaseRecord, error)

	SaveStockMovement(ctx context.Context, m *StockMovement) error
	ListStockMovements(ctx context.Context, f Filter) ([]*StockMovement, error)

	HasWebhookEvent(ctx context.Context, provider, eventKey string) (bool, error)
	SaveWebhookEvent(ctx context.Context, w *WebhookRecord) error

	AppendAudit(ctx context.Context, entry *AuditEntry) error
	ListAudit(ctx context.Context, f Filter) ([]*AuditEntry, error)
	LastAudit(ctx context.Context, tenantID string) (*AuditEntry, error)
}

// SplitStore isolates immutable AuditEntry records into a separate Audit store (e.g. WORM DB).
type SplitStore struct {
	Primary Store
	Audit   Store
}

func (s *SplitStore) ensurePrimary() error {
	if s == nil {
		return fmt.Errorf("split store is nil")
	}
	if s.Primary != nil {
		return nil
	}
	if s.Audit == nil {
		return fmt.Errorf("split store has no primary or audit store configured")
	}
	s.Primary = s.Audit
	return nil
}

func (s *SplitStore) auditStore() Store {
	if s.Audit != nil {
		return s.Audit
	}
	return s.Primary
}

func (s *SplitStore) Migrate(ctx context.Context) error {
	if err := s.ensurePrimary(); err != nil {
		return err
	}
	if err := s.Primary.Migrate(ctx); err != nil {
		return err
	}
	if s.Audit != nil && s.Audit != s.Primary {
		return s.Audit.Migrate(ctx)
	}
	return nil
}

func (s *SplitStore) Close() error {
	if err := s.ensurePrimary(); err != nil {
		return err
	}
	err := s.Primary.Close()
	if s.Audit != nil && s.Audit != s.Primary {
		if e2 := s.Audit.Close(); e2 != nil && err == nil {
			err = e2
		}
	}
	return err
}

func (s *SplitStore) DriverInfo() string {
	if err := s.ensurePrimary(); err != nil {
		return "split:unconfigured"
	}
	return fmt.Sprintf("split(primary=%s,audit=%s)", s.Primary.DriverInfo(), s.auditStore().DriverInfo())
}

func (s *SplitStore) NextInvoiceNumber(ctx context.Context, tenantID, tin, branchID, deviceSerial string) (int64, error) {
	if err := s.ensurePrimary(); err != nil {
		return 0, err
	}
	return s.Primary.NextInvoiceNumber(ctx, tenantID, tin, branchID, deviceSerial)
}

func (s *SplitStore) SaveSeller(ctx context.Context, sc *SellerConfig) error {
	if err := s.ensurePrimary(); err != nil {
		return err
	}
	return s.Primary.SaveSeller(ctx, sc)
}

func (s *SplitStore) GetSeller(ctx context.Context, tenantID string) (*SellerConfig, error) {
	if err := s.ensurePrimary(); err != nil {
		return nil, err
	}
	return s.Primary.GetSeller(ctx, tenantID)
}

func (s *SplitStore) SaveDocument(ctx context.Context, d *FiscalDocument) error {
	if err := s.ensurePrimary(); err != nil {
		return err
	}
	return s.Primary.SaveDocument(ctx, d)
}

func (s *SplitStore) GetDocument(ctx context.Context, tenantID, id string) (*FiscalDocument, error) {
	if err := s.ensurePrimary(); err != nil {
		return nil, err
	}
	return s.Primary.GetDocument(ctx, tenantID, id)
}

func (s *SplitStore) GetDocumentByIdempotencyKey(ctx context.Context, tenantID, key string) (*FiscalDocument, error) {
	if err := s.ensurePrimary(); err != nil {
		return nil, err
	}
	return s.Primary.GetDocumentByIdempotencyKey(ctx, tenantID, key)
}

func (s *SplitStore) GetDocumentByTraderInvoiceNo(ctx context.Context, tenantID, trdInvcNo string) (*FiscalDocument, error) {
	if err := s.ensurePrimary(); err != nil {
		return nil, err
	}
	return s.Primary.GetDocumentByTraderInvoiceNo(ctx, tenantID, trdInvcNo)
}

func (s *SplitStore) ListDocuments(ctx context.Context, f Filter) ([]*FiscalDocument, error) {
	if err := s.ensurePrimary(); err != nil {
		return nil, err
	}
	return s.Primary.ListDocuments(ctx, f)
}

func (s *SplitStore) SaveAttempt(ctx context.Context, a *FiscalAttempt) error {
	if err := s.ensurePrimary(); err != nil {
		return err
	}
	return s.Primary.SaveAttempt(ctx, a)
}

func (s *SplitStore) ListAttempts(ctx context.Context, tenantID, documentID string) ([]*FiscalAttempt, error) {
	if err := s.ensurePrimary(); err != nil {
		return nil, err
	}
	return s.Primary.ListAttempts(ctx, tenantID, documentID)
}

func (s *SplitStore) SaveItem(ctx context.Context, item *CatalogItem) error {
	if err := s.ensurePrimary(); err != nil {
		return err
	}
	return s.Primary.SaveItem(ctx, item)
}

func (s *SplitStore) GetItem(ctx context.Context, tenantID, itemCode string) (*CatalogItem, error) {
	if err := s.ensurePrimary(); err != nil {
		return nil, err
	}
	return s.Primary.GetItem(ctx, tenantID, itemCode)
}

func (s *SplitStore) ListItems(ctx context.Context, tenantID string) ([]*CatalogItem, error) {
	if err := s.ensurePrimary(); err != nil {
		return nil, err
	}
	return s.Primary.ListItems(ctx, tenantID)
}

func (s *SplitStore) SavePurchase(ctx context.Context, p *PurchaseRecord) error {
	if err := s.ensurePrimary(); err != nil {
		return err
	}
	return s.Primary.SavePurchase(ctx, p)
}

func (s *SplitStore) ListPurchases(ctx context.Context, f Filter) ([]*PurchaseRecord, error) {
	if err := s.ensurePrimary(); err != nil {
		return nil, err
	}
	return s.Primary.ListPurchases(ctx, f)
}

func (s *SplitStore) SaveStockMovement(ctx context.Context, m *StockMovement) error {
	if err := s.ensurePrimary(); err != nil {
		return err
	}
	return s.Primary.SaveStockMovement(ctx, m)
}

func (s *SplitStore) ListStockMovements(ctx context.Context, f Filter) ([]*StockMovement, error) {
	if err := s.ensurePrimary(); err != nil {
		return nil, err
	}
	return s.Primary.ListStockMovements(ctx, f)
}

func (s *SplitStore) HasWebhookEvent(ctx context.Context, provider, eventKey string) (bool, error) {
	if err := s.ensurePrimary(); err != nil {
		return false, err
	}
	return s.Primary.HasWebhookEvent(ctx, provider, eventKey)
}

func (s *SplitStore) SaveWebhookEvent(ctx context.Context, w *WebhookRecord) error {
	if err := s.ensurePrimary(); err != nil {
		return err
	}
	return s.Primary.SaveWebhookEvent(ctx, w)
}

func (s *SplitStore) AppendAudit(ctx context.Context, entry *AuditEntry) error {
	if err := s.ensurePrimary(); err != nil {
		return err
	}
	return s.auditStore().AppendAudit(ctx, entry)
}

func (s *SplitStore) ListAudit(ctx context.Context, f Filter) ([]*AuditEntry, error) {
	if err := s.ensurePrimary(); err != nil {
		return nil, err
	}
	return s.auditStore().ListAudit(ctx, f)
}

func (s *SplitStore) LastAudit(ctx context.Context, tenantID string) (*AuditEntry, error) {
	if err := s.ensurePrimary(); err != nil {
		return nil, err
	}
	return s.auditStore().LastAudit(ctx, tenantID)
}

func (s *SplitStore) AppendAuditAtomic(ctx context.Context, entry *AuditEntry, assign func(*AuditEntry) error) error {
	if err := s.ensurePrimary(); err != nil {
		return err
	}
	as := s.auditStore()
	if atomic, ok := as.(AtomicAuditAppender); ok {
		return atomic.AppendAuditAtomic(ctx, entry, assign)
	}
	last, err := as.LastAudit(ctx, entry.TenantID)
	if err != nil {
		return err
	}
	entry.Sequence, entry.PrevHash = 1, "GENESIS"
	if last != nil {
		entry.Sequence, entry.PrevHash = last.Sequence+1, last.EntryHash
	}
	if err := assign(entry); err != nil {
		return err
	}
	return as.AppendAudit(ctx, entry)
}
