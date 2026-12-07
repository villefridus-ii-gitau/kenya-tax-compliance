package store

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// MemoryStore is a thread-safe in-memory Store with O(1) indexed lookups.
type MemoryStore struct {
	mu         sync.RWMutex
	fiscalMu   sync.Mutex
	counters   map[string]int64
	sellers    map[string]*SellerConfig
	docs       map[string]*FiscalDocument
	docByIdem  map[string]string
	docByTrd   map[string]string
	attempts   map[string][]*FiscalAttempt
	items      map[string]*CatalogItem
	purchases  []*PurchaseRecord
	stockMoves []*StockMovement
	webhooks   map[string]*WebhookRecord
	audits     map[string][]*AuditEntry
}

// NewMemoryStore creates an initialized in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		counters:  make(map[string]int64),
		sellers:   make(map[string]*SellerConfig),
		docs:      make(map[string]*FiscalDocument),
		docByIdem: make(map[string]string),
		docByTrd:  make(map[string]string),
		attempts:  make(map[string][]*FiscalAttempt),
		items:     make(map[string]*CatalogItem),
		webhooks:  make(map[string]*WebhookRecord),
		audits:    make(map[string][]*AuditEntry),
	}
}

var errNilMemoryStore = errors.New("memory store is not initialized")

func (m *MemoryStore) ready() error {
	if m == nil {
		return errNilMemoryStore
	}
	return nil
}

func orBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// initLocked lazily initializes maps so a zero MemoryStore{} (instead of
// NewMemoryStore()) works instead of panicking on nil-map assignment.
// Callers must hold m.mu (write lock).
func (m *MemoryStore) initLocked() {
	if m.counters == nil {
		m.counters = make(map[string]int64)
	}
	if m.sellers == nil {
		m.sellers = make(map[string]*SellerConfig)
	}
	if m.docs == nil {
		m.docs = make(map[string]*FiscalDocument)
	}
	if m.docByIdem == nil {
		m.docByIdem = make(map[string]string)
	}
	if m.docByTrd == nil {
		m.docByTrd = make(map[string]string)
	}
	if m.attempts == nil {
		m.attempts = make(map[string][]*FiscalAttempt)
	}
	if m.items == nil {
		m.items = make(map[string]*CatalogItem)
	}
	if m.webhooks == nil {
		m.webhooks = make(map[string]*WebhookRecord)
	}
	if m.audits == nil {
		m.audits = make(map[string][]*AuditEntry)
	}
}

func (m *MemoryStore) Migrate(context.Context) error { return m.ready() }
func (m *MemoryStore) Close() error                  { return nil }
func (m *MemoryStore) DriverInfo() string {
	if m == nil {
		return "memory:uninitialized"
	}
	return "memory"
}

func (m *MemoryStore) NextInvoiceNumber(ctx context.Context, tenantID, tin, branchID, deviceSerial string) (int64, error) {
	return m.NextInvoiceNumberAfter(ctx, tenantID, tin, branchID, deviceSerial, 0)
}

func (m *MemoryStore) NextInvoiceNumberAfter(ctx context.Context, tenantID, tin, branchID, deviceSerial string, last int64) (int64, error) {
	if err := m.ready(); err != nil {
		return 0, err
	}
	ctx = orBackground(ctx)
	m.mu.Lock()
	m.initLocked()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	key := tenantID + "\x00" + tin + "\x00" + branchID + "\x00" + deviceSerial
	current := max(last, m.counters[key])
	if current == math.MaxInt64 {
		return 0, ErrCounterExhausted
	}
	m.counters[key] = current + 1
	return current + 1, nil
}

func (m *MemoryStore) WithFiscalDocuments(ctx context.Context, _ string, fn func(FiscalDocuments) error) error {
	if err := m.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if fn == nil {
		return errors.New("fiscal transaction function is required")
	}
	m.fiscalMu.Lock()
	defer m.fiscalMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn(m)
}

func (m *MemoryStore) SaveSeller(_ context.Context, s *SellerConfig) error {
	if err := m.ready(); err != nil {
		return err
	}
	if s == nil {
		return errors.New("seller config is required")
	}
	m.mu.Lock()
	m.initLocked()
	defer m.mu.Unlock()
	cp := *s
	m.sellers[s.TenantID] = &cp
	return nil
}

func (m *MemoryStore) GetSeller(_ context.Context, tenantID string) (*SellerConfig, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sellers[tenantID]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *s
	return &cp, nil
}

func (m *MemoryStore) SaveDocument(_ context.Context, d *FiscalDocument) error {
	if err := m.ready(); err != nil {
		return err
	}
	if d == nil {
		return errors.New("fiscal document is required")
	}
	m.mu.Lock()
	m.initLocked()
	defer m.mu.Unlock()
	cp := cloneDoc(d)
	k := d.TenantID + "\x00" + d.ID
	m.docs[k] = cp
	if d.IdempotencyKey != "" {
		m.docByIdem[d.TenantID+"\x00"+d.IdempotencyKey] = k
	}
	if d.TraderInvoiceNumber != "" {
		m.docByTrd[d.TenantID+"\x00"+d.TraderInvoiceNumber] = k
	}
	return nil
}

func (m *MemoryStore) GetDocument(_ context.Context, tenantID, id string) (*FiscalDocument, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, ok := m.docs[tenantID+"\x00"+id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneDoc(d), nil
}

func (m *MemoryStore) GetDocumentByIdempotencyKey(_ context.Context, tenantID, key string) (*FiscalDocument, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	k, ok := m.docByIdem[tenantID+"\x00"+key]
	if !ok {
		return nil, ErrNotFound
	}
	d, ok := m.docs[k]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneDoc(d), nil
}

func (m *MemoryStore) GetDocumentByTraderInvoiceNo(_ context.Context, tenantID, trdInvcNo string) (*FiscalDocument, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	k, ok := m.docByTrd[tenantID+"\x00"+trdInvcNo]
	if !ok {
		return nil, ErrNotFound
	}
	d, ok := m.docs[k]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneDoc(d), nil
}

func (m *MemoryStore) ListDocuments(_ context.Context, f Filter) ([]*FiscalDocument, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*FiscalDocument
	for _, d := range m.docs {
		if f.TenantID != "" && d.TenantID != f.TenantID {
			continue
		}
		if f.Status != "" && d.Status != f.Status {
			continue
		}
		if f.DocumentType != "" && d.DocumentType != f.DocumentType {
			continue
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
		out = append(out, d)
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
	for i, d := range out {
		out[i] = cloneDoc(d)
	}
	return out, nil
}

func (m *MemoryStore) SaveAttempt(_ context.Context, a *FiscalAttempt) error {
	if err := m.ready(); err != nil {
		return err
	}
	if a == nil {
		return errors.New("fiscal attempt is required")
	}
	m.mu.Lock()
	m.initLocked()
	defer m.mu.Unlock()
	cp := *a
	k := a.TenantID + "\x00" + a.DocumentID
	m.attempts[k] = append(m.attempts[k], &cp)
	return nil
}

func (m *MemoryStore) ListAttempts(_ context.Context, tenantID, documentID string) ([]*FiscalAttempt, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.attempts[tenantID+"\x00"+documentID]
	out := make([]*FiscalAttempt, 0, len(list))
	for _, a := range list {
		cp := *a
		out = append(out, &cp)
	}
	return out, nil
}

func (m *MemoryStore) SaveItem(_ context.Context, item *CatalogItem) error {
	if err := m.ready(); err != nil {
		return err
	}
	if item == nil {
		return errors.New("catalog item is required")
	}
	m.mu.Lock()
	m.initLocked()
	defer m.mu.Unlock()
	cp := *item
	m.items[item.TenantID+"\x00"+item.ItemCode] = &cp
	return nil
}

func (m *MemoryStore) GetItem(_ context.Context, tenantID, itemCode string) (*CatalogItem, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	it, ok := m.items[tenantID+"\x00"+itemCode]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *it
	return &cp, nil
}

func (m *MemoryStore) ListItems(_ context.Context, tenantID string) ([]*CatalogItem, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*CatalogItem
	for _, it := range m.items {
		if tenantID == "" || it.TenantID == tenantID {
			cp := *it
			out = append(out, &cp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ItemCode < out[j].ItemCode })
	return out, nil
}

func (m *MemoryStore) SavePurchase(_ context.Context, p *PurchaseRecord) error {
	if err := m.ready(); err != nil {
		return err
	}
	if p == nil {
		return errors.New("purchase record is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *p
	cp.Payload = append(json.RawMessage(nil), p.Payload...)
	m.purchases = append(m.purchases, &cp)
	return nil
}

func (m *MemoryStore) ListPurchases(_ context.Context, f Filter) ([]*PurchaseRecord, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*PurchaseRecord
	for _, p := range m.purchases {
		if f.TenantID != "" && p.TenantID != f.TenantID {
			continue
		}
		if f.From != nil && p.CreatedAt.Before(*f.From) {
			continue
		}
		if f.To != nil && p.CreatedAt.After(*f.To) {
			continue
		}
		cp := *p
		out = append(out, &cp)
	}
	return out, nil
}

func (m *MemoryStore) SaveStockMovement(_ context.Context, mv *StockMovement) error {
	if err := m.ready(); err != nil {
		return err
	}
	if mv == nil {
		return errors.New("stock movement is required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *mv
	cp.Payload = append(json.RawMessage(nil), mv.Payload...)
	m.stockMoves = append(m.stockMoves, &cp)
	return nil
}

func (m *MemoryStore) ListStockMovements(_ context.Context, f Filter) ([]*StockMovement, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*StockMovement
	for _, mv := range m.stockMoves {
		if f.TenantID != "" && mv.TenantID != f.TenantID {
			continue
		}
		cp := *mv
		out = append(out, &cp)
	}
	return out, nil
}

func (m *MemoryStore) HasWebhookEvent(_ context.Context, provider, eventKey string) (bool, error) {
	if err := m.ready(); err != nil {
		return false, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.webhooks[provider+"\x00"+eventKey]
	return ok, nil
}

func (m *MemoryStore) SaveWebhookEvent(_ context.Context, w *WebhookRecord) error {
	if err := m.ready(); err != nil {
		return err
	}
	if w == nil {
		return errors.New("webhook record is required")
	}
	m.mu.Lock()
	m.initLocked()
	defer m.mu.Unlock()
	k := w.Provider + "\x00" + w.EventKey
	if _, exists := m.webhooks[k]; exists {
		return ErrAlreadyExists
	}
	cp := *w
	m.webhooks[k] = &cp
	return nil
}

func (m *MemoryStore) AppendAudit(_ context.Context, entry *AuditEntry) error {
	if err := m.ready(); err != nil {
		return err
	}
	if entry == nil {
		return errors.New("audit entry is required")
	}
	m.mu.Lock()
	m.initLocked()
	defer m.mu.Unlock()
	cp := cloneAudit(entry)
	m.audits[entry.TenantID] = append(m.audits[entry.TenantID], cp)
	return nil
}

func (m *MemoryStore) AppendAuditAtomic(ctx context.Context, entry *AuditEntry, assign func(*AuditEntry) error) error {
	if err := m.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if entry == nil || assign == nil {
		return errors.New("audit entry and hash assignment are required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.appendAudit(entry, assign)
}

func (m *MemoryStore) AppendWebhookAtomic(ctx context.Context, w *WebhookRecord, entry *AuditEntry, assign func(*AuditEntry) error) error {
	if err := m.ready(); err != nil {
		return err
	}
	ctx = orBackground(ctx)
	if w == nil || entry == nil || assign == nil {
		return errors.New("webhook record, audit entry, and hash assignment are required")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	k := w.Provider + "\x00" + w.EventKey
	if _, exists := m.webhooks[k]; exists {
		return ErrAlreadyExists
	}
	if err := m.appendAudit(entry, assign); err != nil {
		return err
	}
	cp := *w
	m.webhooks[k] = &cp
	return nil
}

func (m *MemoryStore) appendAudit(entry *AuditEntry, assign func(*AuditEntry) error) error {
	m.initLocked()
	list := m.audits[entry.TenantID]
	entry.Sequence, entry.PrevHash = 1, "GENESIS"
	if len(list) > 0 {
		last := list[len(list)-1]
		entry.Sequence, entry.PrevHash = last.Sequence+1, last.EntryHash
	}
	if err := assign(entry); err != nil {
		return err
	}
	m.audits[entry.TenantID] = append(list, cloneAudit(entry))
	return nil
}

func (m *MemoryStore) ListAudit(_ context.Context, f Filter) ([]*AuditEntry, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*AuditEntry
	if f.TenantID != "" {
		for _, e := range m.audits[f.TenantID] {
			out = append(out, cloneAudit(e))
		}
	} else {
		for _, list := range m.audits {
			for _, e := range list {
				out = append(out, cloneAudit(e))
			}
		}
	}
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (m *MemoryStore) LastAudit(_ context.Context, tenantID string) (*AuditEntry, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.audits[tenantID]
	if len(list) == 0 {
		return nil, nil
	}
	return cloneAudit(list[len(list)-1]), nil
}

func cloneDoc(d *FiscalDocument) *FiscalDocument {
	if d == nil {
		return nil
	}
	cp := *d
	cp.CanonicalSnapshot = append(json.RawMessage(nil), d.CanonicalSnapshot...)
	cp.RequestSnapshot = append(json.RawMessage(nil), d.RequestSnapshot...)
	cp.ResponseSnapshot = append(json.RawMessage(nil), d.ResponseSnapshot...)
	cp.ReceiptSnapshot = append(json.RawMessage(nil), d.ReceiptSnapshot...)
	if d.AcceptedAt != nil {
		t := *d.AcceptedAt
		cp.AcceptedAt = &t
	}
	return &cp
}

func cloneAudit(e *AuditEntry) *AuditEntry {
	if e == nil {
		return nil
	}
	cp := *e
	if e.RedactedDetails != nil {
		cp.RedactedDetails = make(map[string]any, len(e.RedactedDetails))
		for k, v := range e.RedactedDetails {
			cp.RedactedDetails[k] = cloneAuditValue(v)
		}
	}
	return &cp
}

func cloneAuditValue(v any) any {
	switch value := v.(type) {
	case map[string]any:
		copy := make(map[string]any, len(value))
		for key, item := range value {
			copy[key] = cloneAuditValue(item)
		}
		return copy
	case []any:
		copy := make([]any, len(value))
		for i, item := range value {
			copy[i] = cloneAuditValue(item)
		}
		return copy
	default:
		return v
	}
}
