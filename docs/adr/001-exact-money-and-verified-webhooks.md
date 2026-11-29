# ADR-001: Exact money and verified webhooks

## Status
Accepted.

## Context
Fiscal submissions must not lose cents to binary floating point, and KRA
callbacks must be authenticated and replay-resistant.

## Decision
- All money is integer minor units; rounding is ROUND_HALF_UP via `money`.
- Inbound callbacks require HMAC-SHA256 verification and dedupe by event key.
- Sales submissions are not blindly retried; they use explicit command state.

## Consequences
Decimal boundary tests now cover half-up rounding and inclusive tax
invariants. Webhook replay attempts are rejected before audit recording.
