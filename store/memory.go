package store

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
)

// MemoryStore is a thread-safe in-memory Store with O(1) indexed lookups.
type MemoryStore struct {
	mu           sync.RWMutex
	counters     map[string]int64
	sellers      map[string]*SellerConfig
	docs         map[string]*FiscalDocument
	docByIdem    map[string]string
	docByTrd     map[string]string
	attempts     map[string][]*FiscalAttempt
	items        map[string]*CatalogItem
	purchases    []*PurchaseRecord
	stockMoves   []*StockMovement
	webhooks     map[string]*WebhookRecord
	audits       map[string][]*AuditEntry
}

// NewMemoryStore creates an initialized in-memory Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		counters:   make(map[string]int64),
		sellers:    make(map[string]*SellerConfig),
		docs:       make(map[string]*FiscalDocument),
		docByIdem:  make(map[string]string),
		docByTrd:   make(map[string]string),
		attempts:   make(map[string][]*FiscalAttempt),
		items:      make(map[string]*CatalogItem),
		webhooks:   make(map[string]*WebhookRecord),
		audits:     make(map[string][]*AuditEntry),
	}
}

func (m *MemoryStore) Migrate(context.Context) error { return nil }
func (m *MemoryStore) Close() error                  { return nil }
func (m *MemoryStore) DriverInfo() string            { return "memory" }

func (m *MemoryStore) NextInvoiceNumber(_ context.Context, tenantID, tin, branchID, deviceSerial string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := tenantID + "\x00" + tin + "\x00" + branchID + "\x00" + deviceSerial
	m.counters[key]++
	return m.counters[key], nil
}

func (m *MemoryStore) SaveSeller(_ context.Context, s *SellerConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *s
	m.sellers[s.TenantID] = &cp
	return nil
}

func (m *MemoryStore) GetSeller(_ context.Context, tenantID string) (*SellerConfig, error) {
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
	m.mu.Lock()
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
	m.mu.RLock()
	defer m.mu.RUnlock()
	d, ok := m.docs[tenantID+"\x00"+id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneDoc(d), nil
}

func (m *MemoryStore) GetDocumentByIdempotencyKey(_ context.Context, tenantID, key string) (*FiscalDocument, error) {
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
		if f.From != nil && d.CreatedAt.Before(*f.From) {
			continue
		}
		if f.To != nil && d.CreatedAt.After(*f.To) {
			continue
		}
		out = append(out, cloneDoc(d))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (m *MemoryStore) SaveAttempt(_ context.Context, a *FiscalAttempt) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *a
	k := a.TenantID + "\x00" + a.DocumentID
	m.attempts[k] = append(m.attempts[k], &cp)
	return nil
}

func (m *MemoryStore) ListAttempts(_ context.Context, tenantID, documentID string) ([]*FiscalAttempt, error) {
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
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *item
	m.items[item.TenantID+"\x00"+item.ItemCode] = &cp
	return nil
}

func (m *MemoryStore) GetItem(_ context.Context, tenantID, itemCode string) (*CatalogItem, error) {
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
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *p
	cp.Payload = append(json.RawMessage(nil), p.Payload...)
	m.purchases = append(m.purchases, &cp)
	return nil
}

func (m *MemoryStore) ListPurchases(_ context.Context, f Filter) ([]*PurchaseRecord, error) {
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
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *mv
	cp.Payload = append(json.RawMessage(nil), mv.Payload...)
	m.stockMoves = append(m.stockMoves, &cp)
	return nil
}

func (m *MemoryStore) ListStockMovements(_ context.Context, f Filter) ([]*StockMovement, error) {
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
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.webhooks[provider+"\x00"+eventKey]
	return ok, nil
}

func (m *MemoryStore) SaveWebhookEvent(_ context.Context, w *WebhookRecord) error {
	m.mu.Lock()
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
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := cloneAudit(entry)
	m.audits[entry.TenantID] = append(m.audits[entry.TenantID], cp)
	return nil
}

func (m *MemoryStore) AppendAuditAtomic(_ context.Context, entry *AuditEntry, assign func(*AuditEntry) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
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
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := m.audits[tenantID]
	if len(list) == 0 {
		return nil, nil
	}
	return cloneAudit(list[len(list)-1]), nil
}

func cloneDoc(d *FiscalDocument) *FiscalDocument {
	cp := *d
	cp.CanonicalSnapshot = append(json.RawMessage(nil), d.CanonicalSnapshot...)
	cp.RequestSnapshot = append(json.RawMessage(nil), d.RequestSnapshot...)
	cp.ResponseSnapshot = append(json.RawMessage(nil), d.ResponseSnapshot...)
	cp.ReceiptSnapshot = append(json.RawMessage(nil), d.ReceiptSnapshot...)
	return &cp
}

func cloneAudit(e *AuditEntry) *AuditEntry {
	cp := *e
	if e.RedactedDetails != nil {
		cp.RedactedDetails = make(map[string]any, len(e.RedactedDetails))
		for k, v := range e.RedactedDetails {
			cp.RedactedDetails[k] = v
		}
	}
	return &cp
}
