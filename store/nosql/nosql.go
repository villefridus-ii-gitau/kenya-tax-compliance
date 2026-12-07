// Package nosql provides a generic document-store adapter implementing store.Store
// over any key-value or NoSQL collection backend.
package nosql

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
)

// CollectionStore is a minimal document-collection interface. Get must return
// store.ErrNotFound for missing keys and report other backend failures separately.
type CollectionStore interface {
	Put(ctx context.Context, collection, id string, doc []byte) error
	Get(ctx context.Context, collection, id string) ([]byte, error)
	List(ctx context.Context, collection string) ([][]byte, error)
}

// Store adapts a CollectionStore to store.Store.
type Store struct {
	driver string
	col    CollectionStore
	mu     sync.Mutex
}

// NewStore wraps a CollectionStore.
// NewStore wraps a CollectionStore. A nil collection is reported by every
// operation (see ready) rather than panicking the first time it is used.
func NewStore(driver string, col CollectionStore) *Store {
	driver = strings.TrimSpace(driver)
	if driver == "" {
		driver = "nosql"
	}
	return &Store{driver: driver, col: col}
}

var errNilCollection = errors.New("nosql store requires a CollectionStore")

// ready reports a nil receiver or a missing backend collection instead of
// panicking on a nil interface call deep inside an operation.
func (s *Store) ready() error {
	if s == nil || s.col == nil {
		return errNilCollection
	}
	return nil
}

func orBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (s *Store) Migrate(ctx context.Context) error {
	if s == nil {
		return errNilCollection
	}
	return nil
}
func (s *Store) Close() error { return nil }
func (s *Store) DriverInfo() string {
	if s == nil {
		return "nosql:uninitialized"
	}
	return "nosql:" + s.driver
}

func (s *Store) NextInvoiceNumber(ctx context.Context, tenantID, tin, branchID, deviceSerial string) (int64, error) {
	return s.NextInvoiceNumberAfter(ctx, tenantID, tin, branchID, deviceSerial, 0)
}

func (s *Store) NextInvoiceNumberAfter(ctx context.Context, tenantID, tin, branchID, deviceSerial string, last int64) (int64, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	ctx = orBackground(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	key := tenantID + "|" + tin + "|" + branchID + "|" + deviceSerial
	var n int64
	if raw, err := s.col.Get(ctx, "counters", key); err == nil {
		if err := json.Unmarshal(raw, &n); err != nil {
			return 0, err
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return 0, err
	}
	n = max(n, last)
	if n == math.MaxInt64 {
		return 0, store.ErrCounterExhausted
	}
	n++
	raw, _ := json.Marshal(n)
	if err := s.col.Put(ctx, "counters", key, raw); err != nil {
		return 0, err
	}
	return n, nil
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
	return s.col.Put(ctx, "sellers", sc.TenantID, raw)
}

func (s *Store) GetSeller(ctx context.Context, tenantID string) (*store.SellerConfig, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	raw, err := s.col.Get(ctx, "sellers", tenantID)
	if err != nil {
		return nil, err
	}
	var out store.SellerConfig
	if err := json.Unmarshal(raw, &out); err != nil {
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
	return s.col.Put(ctx, "documents", d.TenantID+"|"+d.ID, raw)
}

func (s *Store) GetDocument(ctx context.Context, tenantID, id string) (*store.FiscalDocument, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	raw, err := s.col.Get(ctx, "documents", tenantID+"|"+id)
	if err != nil {
		return nil, err
	}
	var d store.FiscalDocument
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, err
	}
	if d.TenantID != tenantID || d.ID != id {
		return nil, store.ErrNotFound
	}
	return &d, nil
}

func (s *Store) GetDocumentByIdempotencyKey(ctx context.Context, tenantID, key string) (*store.FiscalDocument, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	docs, err := s.ListDocuments(ctx, store.Filter{TenantID: tenantID})
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		if d.IdempotencyKey == key {
			return d, nil
		}
	}
	return nil, store.ErrNotFound
}

func (s *Store) GetDocumentByTraderInvoiceNo(ctx context.Context, tenantID, trd string) (*store.FiscalDocument, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	docs, err := s.ListDocuments(ctx, store.Filter{TenantID: tenantID})
	if err != nil {
		return nil, err
	}
	for _, d := range docs {
		if d.TraderInvoiceNumber == trd {
			return d, nil
		}
	}
	return nil, store.ErrNotFound
}

func (s *Store) ListDocuments(ctx context.Context, f store.Filter) ([]*store.FiscalDocument, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	rows, err := s.col.List(ctx, "documents")
	if err != nil {
		return nil, err
	}
	var out []*store.FiscalDocument
	for _, r := range rows {
		var d store.FiscalDocument
		if err := json.Unmarshal(r, &d); err != nil {
			return nil, err
		}
		if f.TenantID != "" && d.TenantID != f.TenantID {
			continue
		}
		if f.Status != "" && d.Status != f.Status {
			continue
		}
		if (f.DocumentType != "" && d.DocumentType != f.DocumentType) ||
			(f.OriginalDocumentID != "" && d.OriginalDocumentID != f.OriginalDocumentID) ||
			(f.From != nil && d.CreatedAt.Before(*f.From)) ||
			(f.To != nil && d.CreatedAt.After(*f.To)) {
			continue
		}
		out = append(out, &d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	out = out[min(max(f.Offset, 0), len(out)):]
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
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
	return s.col.Put(ctx, "attempts", a.ID, raw)
}

func (s *Store) ListAttempts(ctx context.Context, tenantID, documentID string) ([]*store.FiscalAttempt, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	rows, err := s.col.List(ctx, "attempts")
	if err != nil {
		return nil, err
	}
	var out []*store.FiscalAttempt
	for _, r := range rows {
		var a store.FiscalAttempt
		if err := json.Unmarshal(r, &a); err == nil && a.TenantID == tenantID && a.DocumentID == documentID {
			out = append(out, &a)
		}
	}
	return out, nil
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
	return s.col.Put(ctx, "items", item.TenantID+"|"+item.ItemCode, raw)
}

func (s *Store) GetItem(ctx context.Context, tenantID, itemCode string) (*store.CatalogItem, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	raw, err := s.col.Get(ctx, "items", tenantID+"|"+itemCode)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, store.ErrNotFound
		}
		return nil, err // a backend outage is not "not found"
	}
	var it store.CatalogItem
	if err := json.Unmarshal(raw, &it); err != nil {
		return nil, err
	}
	return &it, nil
}

func (s *Store) ListItems(ctx context.Context, tenantID string) ([]*store.CatalogItem, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	rows, err := s.col.List(ctx, "items")
	if err != nil {
		return nil, err
	}
	var out []*store.CatalogItem
	for _, r := range rows {
		var it store.CatalogItem
		if err := json.Unmarshal(r, &it); err == nil && (tenantID == "" || it.TenantID == tenantID) {
			out = append(out, &it)
		}
	}
	return out, nil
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
	return s.col.Put(ctx, "purchases", p.ID, raw)
}

func (s *Store) ListPurchases(ctx context.Context, f store.Filter) ([]*store.PurchaseRecord, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	rows, err := s.col.List(ctx, "purchases")
	if err != nil {
		return nil, err
	}
	var out []*store.PurchaseRecord
	for _, r := range rows {
		var p store.PurchaseRecord
		if err := json.Unmarshal(r, &p); err == nil && (f.TenantID == "" || p.TenantID == f.TenantID) {
			out = append(out, &p)
		}
	}
	return out, nil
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
	return s.col.Put(ctx, "stock_movements", m.ID, raw)
}

func (s *Store) ListStockMovements(ctx context.Context, f store.Filter) ([]*store.StockMovement, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	rows, err := s.col.List(ctx, "stock_movements")
	if err != nil {
		return nil, err
	}
	var out []*store.StockMovement
	for _, r := range rows {
		var mv store.StockMovement
		if err := json.Unmarshal(r, &mv); err == nil && (f.TenantID == "" || mv.TenantID == f.TenantID) {
			out = append(out, &mv)
		}
	}
	return out, nil
}

func (s *Store) HasWebhookEvent(ctx context.Context, provider, eventKey string) (bool, error) {
	if err := s.ready(); err != nil {
		return false, err
	}
	ctx = orBackground(ctx)
	_, err := s.col.Get(ctx, "webhooks", provider+"|"+eventKey)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	// Previously every backend error was reported as "not seen", letting
	// replayed webhooks through whenever the collection store hiccuped.
	return false, err
}

func (s *Store) SaveWebhookEvent(ctx context.Context, w *store.WebhookRecord) error {
	if err := s.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if w == nil {
		return errors.New("webhook record is required")
	}
	if ok, err := s.HasWebhookEvent(ctx, w.Provider, w.EventKey); err != nil {
		return err
	} else if ok {
		return store.ErrAlreadyExists
	}
	raw, err := json.Marshal(w)
	if err != nil {
		return err
	}
	return s.col.Put(ctx, "webhooks", w.Provider+"|"+w.EventKey, raw)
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
	return s.col.Put(ctx, "audit", entry.TenantID+"|"+entry.ID, raw)
}

func (s *Store) ListAudit(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	rows, err := s.col.List(ctx, "audit")
	if err != nil {
		return nil, err
	}
	var out []*store.AuditEntry
	for _, r := range rows {
		var e store.AuditEntry
		if err := json.Unmarshal(r, &e); err == nil && (f.TenantID == "" || e.TenantID == f.TenantID) {
			out = append(out, &e)
		}
	}
	return out, nil
}

func (s *Store) LastAudit(ctx context.Context, tenantID string) (*store.AuditEntry, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	ctx = orBackground(ctx)
	list, err := s.ListAudit(ctx, store.Filter{TenantID: tenantID})
	if err != nil || len(list) == 0 {
		return nil, err
	}
	last := list[0]
	for _, e := range list[1:] {
		if e.Sequence > last.Sequence {
			last = e
		}
	}
	return last, nil
}
