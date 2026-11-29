package redaction

import (
	"testing"
)

func TestRedactMapAndString(t *testing.T) {
	in := map[string]any{
		"cmcKey":     "SUPER-SECRET-KEY",
		"userPswd":   "pass123",
		"note":       "Call 0712345678 or jane@example.co.ke",
		"tin":        "P052296195S",
		"nested":     map[string]any{"webhook_secret": "whsec_123"},
	}
	out := RedactMap(in)
	if out["cmcKey"] != "[REDACTED]" || out["userPswd"] != "[REDACTED]" {
		t.Fatalf("expected secret keys redacted, got %+v", out)
	}
	if out["note"] != "Call [REDACTED_PHONE] or [REDACTED_EMAIL]" {
		t.Fatalf("unexpected redacted note: %v", out["note"])
	}
	if out["tin"] != "P052296195S" {
		t.Fatalf("business TIN should remain visible: %v", out["tin"])
	}
	nested := out["nested"].(map[string]any)
	if nested["webhook_secret"] != "[REDACTED]" {
		t.Fatalf("expected nested secret redacted")
	}
}
