// Package audit implements a tamper-evident per-tenant SHA-256 hash-chained audit trail
// with automatic PII/secret redaction.
package audit

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/redaction"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/store"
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
	mu        sync.Mutex
	webhookMu sync.Mutex
	store     store.Store
}

// NewLogger creates an audit Logger backed by s.
func NewLogger(s store.Store) *Logger {
	return &Logger{store: s}
}

func orBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// Record redacts sensitive fields, links PrevHash -> EntryHash, and persists the entry atomically.
func (l *Logger) Record(ctx context.Context, ev Event) (*store.AuditEntry, error) {
	if l == nil || store.IsNil(l.store) {
		return nil, fmt.Errorf("audit logger is not configured")
	}
	ctx = orBackground(ctx)
	entry, err := newEntry(ev)
	if err != nil {
		return nil, err
	}
	if err := l.append(ctx, entry); err != nil {
		return nil, err
	}
	return entry, nil
}

// RecordWebhook persists and deduplicates a verified callback and its audit entry.
// A split store records both in the audit backend so they can commit together.
func (l *Logger) RecordWebhook(ctx context.Context, record *store.WebhookRecord, ev Event) error {
	if l == nil || store.IsNil(l.store) {
		return errors.New("audit logger is not configured")
	}
	ctx = orBackground(ctx)
	if record == nil {
		return errors.New("webhook record is required")
	}
	st := l.store
	for {
		split, ok := st.(*store.SplitStore)
		if !ok {
			break
		}
		st = split.Audit
		if st == nil {
			st = split.Primary
		}
	}
	if st == nil {
		return errors.New("webhook audit store is not configured")
	}
	if atomic, ok := st.(store.AtomicWebhookAppender); ok {
		entry, err := newEntry(ev)
		if err != nil {
			return err
		}
		err = atomic.AppendWebhookAtomic(ctx, record, entry, assignHash)
		if errors.Is(err, store.ErrAlreadyExists) {
			return nil
		}
		return err
	}
	l.webhookMu.Lock()
	defer l.webhookMu.Unlock()
	if exists, err := st.HasWebhookEvent(ctx, record.Provider, record.EventKey); err != nil || exists {
		return err
	}
	if _, err := l.Record(ctx, ev); err != nil {
		return err
	}
	err := st.SaveWebhookEvent(ctx, record)
	if errors.Is(err, store.ErrAlreadyExists) {
		return nil
	}
	return err
}

func newEntry(ev Event) (*store.AuditEntry, error) {
	outcome := ev.Outcome
	if outcome == "" {
		outcome = "ok"
	}
	id, err := randID("aud")
	if err != nil {
		return nil, err
	}
	var details map[string]any
	if len(ev.Details) > 0 {
		raw, err := json.Marshal(ev.Details)
		if err != nil {
			return nil, fmt.Errorf("encode audit details: %w", err)
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&details); err != nil {
			return nil, fmt.Errorf("decode audit details: %w", err)
		}
	}
	return &store.AuditEntry{
		ID:              id,
		TenantID:        ev.TenantID,
		Timestamp:       time.Now().UTC(),
		ActorID:         redaction.RedactString(ev.ActorID),
		Action:          ev.Action,
		ResourceType:    ev.ResourceType,
		ResourceID:      ev.ResourceID,
		Outcome:         outcome,
		RedactedDetails: redaction.RedactMap(details),
		HashVersion:     2,
	}, nil
}

func assignHash(e *store.AuditEntry) error {
	hash, err := hashEntry(e)
	e.EntryHash = hash
	return err
}

func (l *Logger) append(ctx context.Context, entry *store.AuditEntry) error {
	if atomic, ok := l.store.(store.AtomicAuditAppender); ok {
		return atomic.AppendAuditAtomic(ctx, entry, assignHash)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	last, err := l.store.LastAudit(ctx, entry.TenantID)
	if err != nil {
		return err
	}
	entry.Sequence, entry.PrevHash = 1, "GENESIS"
	if last != nil {
		entry.Sequence, entry.PrevHash = last.Sequence+1, last.EntryHash
	}
	if err := assignHash(entry); err != nil {
		return err
	}
	return l.store.AppendAudit(ctx, entry)
}

// List returns audit entries matching f.
func (l *Logger) List(ctx context.Context, f store.Filter) ([]*store.AuditEntry, error) {
	if l == nil || store.IsNil(l.store) {
		return nil, fmt.Errorf("audit logger is not configured")
	}
	return l.store.ListAudit(orBackground(ctx), f)
}

// VerifyChain validates the SHA-256 hash chain for tenantID (or all tenants if empty).
func (l *Logger) VerifyChain(ctx context.Context, tenantID string) (*ChainVerification, error) {
	if l == nil || store.IsNil(l.store) {
		return nil, fmt.Errorf("audit logger is not configured")
	}
	ctx = orBackground(ctx)
	entries, err := l.store.ListAudit(ctx, store.Filter{TenantID: tenantID})
	if err != nil {
		return nil, err
	}
	res := &ChainVerification{TenantID: tenantID, Valid: true, EntryCount: len(entries)}
	if len(entries) == 0 {
		return res, nil
	}

	type checkpoint struct {
		sequence int64
		hash     string
	}
	chains := make(map[string]checkpoint)
	for _, e := range entries {
		if e == nil {
			res.Valid, res.Reason = false, "missing audit entry"
			return res, nil
		}
		previous := chains[e.TenantID]
		if previous.sequence == 0 {
			previous.hash = "GENESIS"
		}
		expectedHash, err := hashEntry(e)
		switch {
		case e.Sequence != previous.sequence+1:
			res.Reason = fmt.Sprintf("tenant %q sequence gap at %d", e.TenantID, e.Sequence)
		case e.PrevHash != previous.hash:
			res.Reason = fmt.Sprintf("tenant %q prev_hash mismatch at %d", e.TenantID, e.Sequence)
		case err != nil || e.EntryHash != expectedHash:
			res.Reason = fmt.Sprintf("tenant %q entry_hash mismatch at %d", e.TenantID, e.Sequence)
		}
		if res.Reason != "" {
			res.Valid, res.BrokenAtSequence = false, e.Sequence
			return res, nil
		}
		chains[e.TenantID] = checkpoint{sequence: e.Sequence, hash: e.EntryHash}
		res.HeadHash = e.EntryHash
	}
	if len(chains) > 1 {
		res.HeadHash = ""
	}
	return res, nil
}

func hashEntry(e *store.AuditEntry) (string, error) {
	var canonical []byte
	switch e.HashVersion {
	case 0: // Legacy records retain their original hash format.
		details, err := json.Marshal(e.RedactedDetails)
		if err != nil {
			return "", err
		}
		canonical = fmt.Appendf(nil, "%s|%s|%d|%s|%s|%s|%s|%s|%s|%s",
			e.ID, e.TenantID, e.Sequence, e.Timestamp.UTC().Format(time.RFC3339Nano),
			e.ActorID, e.Action, e.ResourceType, e.ResourceID, e.Outcome, string(details)+e.PrevHash)
	case 2:
		normalized := *e
		normalized.EntryHash = ""
		normalized.Timestamp = normalized.Timestamp.UTC()
		var err error
		canonical, err = json.Marshal(&normalized)
		if err != nil {
			return "", err
		}
	default:
		return "", errors.New("unknown audit hash version")
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

func randID(prefix string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b[:]), nil
}
