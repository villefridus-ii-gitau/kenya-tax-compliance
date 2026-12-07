package store

import (
	"context"
	"errors"
	"testing"
)

func TestMemoryStoreZeroValueAndNilArguments(t *testing.T) {
	ctx := context.Background()
	var zero MemoryStore // not via NewMemoryStore: must not panic on nil maps
	if err := zero.SaveSeller(ctx, &SellerConfig{TenantID: "t1", TIN: "P052296195S"}); err != nil {
		t.Fatalf("zero-value SaveSeller: %v", err)
	}
	if _, err := zero.GetSeller(ctx, "t1"); err != nil {
		t.Fatalf("zero-value GetSeller: %v", err)
	}
	if err := zero.SaveDocument(ctx, &FiscalDocument{TenantID: "t1", ID: "d1"}); err != nil {
		t.Fatalf("zero-value SaveDocument: %v", err)
	}
	if n, err := zero.NextInvoiceNumberAfter(ctx, "t1", "P052296195S", "00", "DVC", 0); err != nil || n != 1 {
		t.Fatalf("zero-value counter: %d %v", n, err)
	}
	if err := zero.AppendAudit(ctx, &AuditEntry{TenantID: "t1", ID: "a1"}); err != nil {
		t.Fatalf("zero-value AppendAudit: %v", err)
	}

	// Nil arguments and a nil context are errors, not panics.
	if err := zero.SaveSeller(ctx, nil); err == nil {
		t.Error("SaveSeller(nil) accepted")
	}
	if err := zero.SaveDocument(ctx, nil); err == nil {
		t.Error("SaveDocument(nil) accepted")
	}
	if err := zero.SaveItem(nil, nil); err == nil {
		t.Error("SaveItem(nil ctx, nil item) accepted")
	}
	if err := zero.AppendAuditAtomic(ctx, nil, func(*AuditEntry) error { return nil }); err == nil {
		t.Error("AppendAuditAtomic(nil entry) accepted")
	}
	if err := zero.AppendAuditAtomic(ctx, &AuditEntry{TenantID: "t1"}, nil); err == nil {
		t.Error("AppendAuditAtomic(nil assign) accepted")
	}
	if err := zero.WithFiscalDocuments(ctx, "t1", nil); err == nil {
		t.Error("WithFiscalDocuments(nil fn) accepted")
	}
	if _, err := zero.NextInvoiceNumberAfter(nil, "t1", "P", "00", "D", 0); err != nil {
		t.Errorf("nil context on counter: %v", err)
	}

	// Typed-nil receiver.
	var nilStore *MemoryStore
	if err := nilStore.SaveSeller(ctx, &SellerConfig{}); err == nil {
		t.Error("nil *MemoryStore SaveSeller should error")
	}
	if _, err := nilStore.GetSeller(ctx, "t1"); err == nil {
		t.Error("nil *MemoryStore GetSeller should error")
	}
	if nilStore.DriverInfo() == "memory" {
		t.Error("nil *MemoryStore DriverInfo should differ")
	}
}

func TestIsNilDetectsTypedNils(t *testing.T) {
	if !IsNil(nil) {
		t.Error("IsNil(nil)")
	}
	var ms *MemoryStore
	if !IsNil(ms) {
		t.Error("IsNil(typed nil *MemoryStore)")
	}
	if !IsNil(Store(ms)) {
		t.Error("IsNil(typed nil as Store interface)")
	}
	if IsNil(NewMemoryStore()) {
		t.Error("IsNil(live store) = true")
	}
	if IsNil("value") {
		t.Error("IsNil(plain value) = true")
	}
	if tookErr := func() bool {
		var e *struct{ x int }
		return IsNil(e) && errors.Is(nil, nil)
	}(); !tookErr {
		t.Error("sanity")
	}
}
