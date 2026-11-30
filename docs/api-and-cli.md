# HTTP API & CLI

## CLI

- `go build -o bin/kenya-tax-compliance ./cli`
- `kenya-tax-compliance calc --price 522 --tax B --inclusive`
- `kenya-tax-compliance suggest "exported coffee"`
- `kenya-tax-compliance guide [VAT|WHT|PAYE|TOT|...]`
- `kenya-tax-compliance invoice --price 522 --tax B --inclusive --format pdf --out invoice.pdf`
- `kenya-tax-compliance verify --db-dialect sqlite --db-dsn ./tax.db`
- `kenya-tax-compliance serve --addr 127.0.0.1:8094`

The CLI `invoice`, `verify`, and `serve` commands use the local simulator. `invoice --out` writes a private temporary file before replacing the destination. `verify --db-dsn` writes fixture records to the selected database. Set `KTC_DB_DSN` and `KTC_API_AUTH_TOKEN` to supply secrets through the environment. A non-loopback listener requires authorization.

## HTTP API Mounting

```go
mux := http.NewServeMux()
_, err := ktc.Mount(mux, client.Hub, ktc.MountOptions{Prefix: "/api/tax"})
```
Open `/api/tax/ui/` for the embedded Studio UI.

## Requests and responses

- Health, route discovery, and stateless tax endpoints are public. Set `Authorization: Bearer <token>` for fiscal endpoints, including invoices, receipts, OSCU reads, readiness, and audit. [Host middleware and tenant scoping](production-and-security.md#http-and-webhooks)
- Send a single JSON object with `Content-Type: application/json`. The default body limit is 1 MiB. Oversized bodies return `413`, unsupported media types return `415`, and invalid methods return `405`.
- `GET /v1/invoices` returns a page of documents with `limit` (default 100, maximum 500) and `offset` (default 0). Use `next_offset` when present. Fetch an individual invoice for its stored snapshots.
- `POST /v1/invoices` and `POST /v1/credit-notes` accept an `idempotency_key`. Keep the same key and payload when retrying the host request. A conflict or issued document with an uncertain outcome returns `409`. When the engine persisted a result, it includes `result.document` with the document ID and status.
- `GET /v1/invoices/{id}/receipt` accepts `format=json|pdf|html|thermal80|thermal58|escpos80|escpos58`. `GET /v1/invoices/{id}/qr` serves a PNG or SVG for accepted documents with evidence.
- `POST /v1/invoices/{id}/retry` reuses the original payload for a rejected document. `POST /v1/invoices/{id}/reconcile` records an operator decision and reason. Both operations use the tenant selected by the route or host resolver.
- `POST /v1/webhooks/kra/oscu` accepts the HMAC-SHA256 hex digest in `X-KTC-Signature` or `X-KRA-Signature`, optionally prefixed with `sha256=`. The signed bytes are the complete request body.

Query `GET /v1/routes` or run `kenya-tax-compliance routes` for the route registry.

## Dated statutory calculations

Send a JSON object to `POST /v1/tax/statutory`. Use the payroll month, income year, or Kenyan calendar date from the underlying record.

| Calculation | JSON request |
| --- | --- |
| Resident cash-salary payroll | `{"kind":"paye_for_month","payroll_month":"2026-11","paye":{"gross_salary_cents":15000000}}` |
| Corporation tax for a Kenyan permanent establishment | `{"kind":"cit_for_year","income_year":2026,"resident":false,"amount_cents":1000000}` |
| Betting or gaming deposit excise | `{"kind":"betting_excise","betting_excise":{"activity":"horse_racing","transaction_date":"2026-07-01","deposit_cents":10000}}` |

The dated kinds require the corresponding period, and `cit_for_year` requires an explicit `resident` value. The original `paye` and `cit` kinds retain their compatibility rates. For deposit excise, use `betting`, `gaming`, or `horse_racing` and pass the deposited amount in cents. [Supported periods and official sources](kenya-tax-guide.md#dated-statutory-calculations)
