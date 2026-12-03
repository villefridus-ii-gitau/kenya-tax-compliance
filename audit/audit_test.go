package audit

import (
	"context"
	"sync"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
)

func TestAuditChainAndRedactionAndConcurrency(t *testing.T) {
	mem := store.NewMemoryStore()
	logger := NewLogger(mem)
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := logger.Record(ctx, Event{
				TenantID:     "t1",
				ActorID:      "sys",
				Action:       "invoice.create",
				ResourceType: "fiscal_document",
				ResourceID:   "doc-1",
				Details:      map[string]any{"cmcKey": "SECRET", "idx": idx},
			})
			if err != nil {
				t.Errorf("record failed: %v", err)
			}
		}(i)
	}
	wg.Wait()

	ver, err := logger.VerifyChain(ctx, "t1")
	if err != nil || !ver.Valid || ver.EntryCount != 16 {
		t.Fatalf("expected valid 16-entry chain, got %+v, err=%v", ver, err)
	}
	entries, _ := logger.List(ctx, store.Filter{TenantID: "t1"})
	if entries[0].RedactedDetails["cmcKey"] != "[REDACTED]" {
		t.Fatalf("expected cmcKey redacted, got %+v", entries[0].RedactedDetails)
	}
}
