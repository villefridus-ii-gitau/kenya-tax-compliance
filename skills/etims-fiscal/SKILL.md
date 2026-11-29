# KRA eTIMS / fiscal skill

## Trigger
Use when changing OSCU requests, tax calculation, receipts, fiscal evidence or webhook handling.

## Workflow
1. Read `docs/oscu-v2-endpoints.md` and `docs/kenya-tax-guide.md`.
2. Keep money in exact integer cents; use `money` helpers, never float arithmetic.
3. Verify inbound HMAC on the raw body; reject unknown event types and duplicate deliveries.
4. Do not blindly retry sales submissions — use a durable command with explicit state.
5. Add tests for rounding boundaries, malformed provider payloads and replayed webhooks.
6. Run `go test -race ./...` and `go mod tidy -diff`.

## References
- `docs/DESIGN-DOC-TEMPLATE.md`, `docs/audit-checklists/RELEASE_GATE.md`
- `money/money.go`, `tax/`, `engine/engine.go`, `oscu/`
