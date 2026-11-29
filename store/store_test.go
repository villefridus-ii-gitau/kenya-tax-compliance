package store

import (
	"context"
	"testing"
	"time"
)

func TestMemoryStoreAndSplitStore(t *testing.T) {
	ctx := context.Background()
	primary := NewMemoryStore()
	auditSt := NewMemoryStore()
	split := &SplitStore{Primary: primary, Audit: auditSt}

	if err := split.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	n1, err := split.NextInvoiceNumber(ctx, "t1", "P052296195S", "00", "DVC1")
	n2, err := split.NextInvoiceNumber(ctx, "t1", "P052296195S", "00", "DVC1")
	if err != nil || n1 != 1 || n2 != 2 {
		t.Fatalf("expected 1, 2; got %d, %d, err=%v", n1, n2, err)
	}

	doc := &FiscalDocument{
		ID: "doc-1", TenantID: "t1", IdempotencyKey: "idem-1",
		TraderInvoiceNumber: "INV-1", DocumentType: DocSale, Status: StatusAccepted,
		InvoiceNumber: 1, TotalCents: 52200, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}
	if err := split.SaveDocument(ctx, doc); err != nil {
		t.Fatal(err)
	}
	got, err := split.GetDocumentByIdempotencyKey(ctx, "t1", "idem-1")
	if err != nil || got.ID != "doc-1" {
		t.Fatalf("GetDocumentByIdempotencyKey failed: %v", err)
	}
	if err := split.SaveWebhookEvent(ctx, &WebhookRecord{ID: "w1", Provider: "kra", EventKey: "ev1", ReceivedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := split.SaveWebhookEvent(ctx, &WebhookRecord{ID: "w2", Provider: "kra", EventKey: "ev1", ReceivedAt: time.Now().UTC()}); err != ErrAlreadyExists {
		t.Fatalf("expected ErrAlreadyExists, got %v", err)
	}

	// Audit isolated in auditSt
	if err := split.AppendAuditAtomic(ctx, &AuditEntry{ID: "a1", TenantID: "t1", Timestamp: time.Now().UTC()}, func(e *AuditEntry) error {
		e.EntryHash = "h1"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	inPrimary, _ := primary.ListAudit(ctx, Filter{TenantID: "t1"})
	inAudit, _ := auditSt.ListAudit(ctx, Filter{TenantID: "t1"})
	if len(inPrimary) != 0 || len(inAudit) != 1 {
		t.Fatalf("expected audit isolated in auditSt, primary=%d audit=%d", len(inPrimary), len(inAudit))
	}
}
