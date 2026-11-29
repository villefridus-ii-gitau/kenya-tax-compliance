// Package audit implements a tamper-evident per-tenant SHA-256 hash-chained audit trail
// with automatic PII/secret redaction.
package audit

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/kenya-tax-compliance/kenya-tax-compliance/redaction"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/store"
)

// Event describes an auditable action.
type Event struct {
	TenantID     string
	ActorID      string
	Action       string
	ResourceType string
	ResourceID   string
	Outcome      string
	Details      map[string]any
}

// ChainVerification summarizes integrity verification of one or all tenant audit chains.
type ChainVerification struct {
	TenantID         string `json:"tenant_id"`
	Valid            bool   `json:"valid"`
	EntryCount       int    `json:"entry_count"`
	HeadHash         string `json:"head_hash,omitempty"`
	BrokenAtSequence int64  `json:"broken_at_sequence,omitempty"`
	Reason           string `json:"reason,omitempty"`
}

// Logger appends and verifies tamper-evident audit entries.
type Logger struct {
	mu    sync.Mutex
	store store.Store
}

// NewLogger creates an audit Logger backed by s.
func NewLogger(s store.Store) *Logger {
	return &Logger{store: s}
}

// Record redacts sensitive fields, links PrevHash -> EntryHash, and persists the entry atomically.
func (l *Logger) Record(ctx context.Context, ev Event) (*store.AuditEntry, error) {
	if l == nil || l.store == nil {
		return nil, fmt.Errorf("audit logger is not configured")
	}
	outcome := ev.Outcome
	if outcome == "" {
		outcome = "ok"
	}
	id, err := randID("aud")
	if err != nil {
		return nil, err
	}
	entry := &store.AuditEntry{
		ID:              id,
		TenantID:        ev.TenantID,
		Timestamp:       time.Now().UTC(),
		ActorID:         ev.ActorID,
		Action:          ev.Action,
		ResourceType:    ev.ResourceType,
		ResourceID:      ev.ResourceID,
		Outcome:         outcome,
		RedactedDetails: redaction.RedactMap(ev.Details),
	}
	if atomic, ok := l.store.(store.AtomicAuditAppender); ok {
		if err := atomic.AppendAuditAtomic(ctx, entry, func(e *store.AuditEntry) error {
			e.EntryHash = hashEntry(e)
			return nil
		}); err != nil {
			return nil, fmt.Errorf("append audit entry: %w", err)
		}
		return entry, nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	last, err := l.store.LastAudit(ctx, ev.TenantID)
	if err != nil {
		return nil, err
	}
	entry.Sequence, entry.PrevHash = 1, "GENESIS"
	if last != nil {
		entry.Sequence, entry.PrevHash = last.Sequence+1, last.EntryHash
	}
	entry.EntryHash = hashEntry(entry)
	if err := l.store.AppendAudit(ctx, entry); err != nil {
		return nil, err
	}
	return entry, nil
}

// List returns audit entries matching f.
func (l *Logger) List(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	if l == nil || l.store == nil {
		return nil, fmt.Errorf("audit logger is not configured")
	}
	return l.store.ListAudit(ctx, f)
}

// VerifyChain validates the SHA-256 hash chain for tenantID (or all tenants if empty).
func (l *Logger) VerifyChain(ctx context.Context, tenantID string) (*ChainVerification, error) {
	if l == nil || l.store == nil {
		return nil, fmt.Errorf("audit logger is not configured")
	}
	entries, err := l.store.ListAudit(ctx, store.Filter{TenantID: tenantID})
	if err != nil {
		return nil, err
	}
	res := &ChainVerification{TenantID: tenantID, Valid: true, EntryCount: len(entries)}
	if len(entries) == 0 {
		return res, nil
	}

	chains := map[string][]*store.AuditEntry{}
	var order []string
	for _, e := range entries {
		if e == nil {
			continue
		}
		if _, ok := chains[e.TenantID]; !ok {
			order = append(order, e.TenantID)
		}
		chains[e.TenantID] = append(chains[e.TenantID], e)
	}

	for _, tid := range order {
		prevHash := "GENESIS"
		var expectedSeq int64 = 1
		for _, e := range chains[tid] {
			if e.Sequence != expectedSeq {
				res.Valid = false
				res.BrokenAtSequence = e.Sequence
				res.Reason = fmt.Sprintf("tenant %q sequence gap: expected %d, got %d", tid, expectedSeq, e.Sequence)
				return res, nil
			}
			if e.PrevHash != prevHash {
				res.Valid = false
				res.BrokenAtSequence = e.Sequence
				res.Reason = fmt.Sprintf("tenant %q prev_hash mismatch at seq %d", tid, e.Sequence)
				return res, nil
			}
			expectedHash := hashEntry(e)
			if e.EntryHash != expectedHash {
				res.Valid = false
				res.BrokenAtSequence = e.Sequence
				res.Reason = fmt.Sprintf("tenant %q entry_hash tampered at seq %d", tid, e.Sequence)
				return res, nil
			}
			prevHash = e.EntryHash
			expectedSeq++
		}
		res.HeadHash = prevHash
	}
	return res, nil
}

func hashEntry(e *store.AuditEntry) string {
	detailsJSON, _ := json.Marshal(e.RedactedDetails)
	canonical := fmt.Sprintf("%s|%s|%d|%s|%s|%s|%s|%s|%s|%s",
		e.ID, e.TenantID, e.Sequence, e.Timestamp.UTC().Format(time.RFC3339Nano),
		e.ActorID, e.Action, e.ResourceType, e.ResourceID, e.Outcome, string(detailsJSON)+e.PrevHash,
	)
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

func randID(prefix string) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b[:]), nil
}
