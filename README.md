# kenya-tax-compliance

A pure-Go library for Kenyan VAT calculations, eTIMS OSCU integration, and receipt rendering. Embed it in a Go application or use the HTTP API with the Go, Python, or TypeScript SDK. The CLI and Studio include a local simulator for development.

The module requires Go 1.26 or later. Build deployments with the latest security patch of a supported Go release. The examples use integer cents for amounts and work with `CGO_ENABLED=0`. [Go release history](https://go.dev/doc/devel/release)

## 30-Second Quick Start

```go
package main

import (
    "context"
    "fmt"
    "log"

    ktc "github.com/villefridus-ii-gitau/kenya-tax-compliance"
)

func main() {
    client, err := ktc.NewMemoryClient() // zero-config local OSCU simulator
    if err != nil {
        log.Fatal(err)
    }
    defer client.Close()

    res, err := client.QuickInvoice(context.Background(), ktc.QuickInvoiceRequest{
        ItemCode:      "3570100F",
        Description:   "Service : Zoho CPaaS",
        PriceCents:    52200, // KES 522.00 inclusive of 16% VAT
        TaxType:       ktc.TaxStandard,
        PriceMode:     ktc.PriceInclusive,
        PaymentMethod: "card",
        Paid:          true,
        BuyerName:     "Test",
    })
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(res.Document.TotalTaxableCents, res.Document.TotalTaxCents, res.Receipt.SCU.ReceiptSignature)
}
```

## Forgiving by design — and strict where it matters

This library is built for everyone who plugs it in, including people having a bad day. Where a mistake is unambiguous, it is forgiven; where guessing could charge the wrong tax, it fails with a message that names the value and the fix:

- **Stringly-typed values** arriving from JSON, forms, environment variables, or `fmt.Sprint` resolve case- and separator-insensitively: tax types (`standard`, `16%`, `b`), price modes (`VAT inclusive`, `excl`), payment methods (`M-Pesa`, `mobile money`, `cheque`), WHT categories (`Consultancy Agency`), receipt formats (`Thermal-58`, `80mm`), reconciliation decisions (`not submitted`), statutory kinds (`withholding_tax`), and free-text classification (`softwere`, `restarant`) all work. One-edit misspellings of unambiguous words are accepted; anything else errors with a “did you mean …?” suggestion.
- **Provider spellings** are normalized at startup: environments (`prod`, `production`, `Sandbox`, `simulator`) and SQL dialects (`PostgreSQL`, `pg`, `sqlite3`, `mariadb`, even `postgre`/`sqllite`). Unknown providers fail immediately, naming the value — they never silently fall back to a disabled transport or an in-memory store. `sqlserver`/`oracle` are reported as unsupported, not as typos.
- **Contradictory inputs error** instead of silently picking one: `unit_price_cents` vs `major_price`, `quantity` vs `quantity_milli`, `tax_type` vs `tax_category`, a discount given as both cents and rate, or excise as both rate and specific duty. Negative amounts, discount rates over 100%, and invalid KRA PINs/phones/currencies are rejected with the field named.
- **HTTP JSON** rejects unknown fields, so a typo'd `unit_price_cent` fails with the field name instead of pricing a line at zero; type mismatches name the field too. Query parameters accept their common aliases (`?query=`, `?customer_pin=`, `?since=`).
- **Nil and zero misuse** returns errors instead of panics: nil contexts, a nil or zero `Engine`, zero-value `Policy`/`MemoryStore`/`Simulator`, typed-nil stores, and double `Close()` calls are all handled. Host hooks that panic are reported as errors on the (already persisted) result.
- **Intentional defaults** (documented, unchanged): empty tax type means standard B, empty price mode means exclusive, quantity 0 means 1, empty payment method means cash, and an empty environment in the OSCU HTTP client means disabled — while a hub with an explicitly empty environment uses the local simulator.

## Core Capabilities

- VAT and invoice calculations use integer cents and round half up. The tax guide describes the bundled statutory presets and their applicable periods. [Tax guide](docs/kenya-tax-guide.md)
- The fiscal engine persists numbered submissions before contacting OSCU. It supports idempotency keys, credit-note balance reservations, and operator reconciliation of uncertain outcomes. [OSCU endpoints](docs/oscu-v2-endpoints.md)
- Render A4 PDF, HTML, 80 mm and 58 mm thermal text, ESC/POS, and verification QR codes. Local and sandbox receipts carry visible fixture labels. [Receipts and printing](docs/receipts-and-printing.md)
- Use SQLite, PostgreSQL, or MySQL through `database/sql`, including a host application's existing connection pool. Fiscal HTTP routes require authorization, and audit records form a per-tenant hash chain. [Architecture and persistence](docs/architecture.md)

## Integrating with an application

Use the [getting-started guide](docs/getting-started.md) for imports, shared SQL pools, HTTP mounting, and SDK installation. Live operation requires an initialized eTIMS device, persistent storage, and completion of KRA's integration process for the deployment. [Production and security](docs/production-and-security.md) · [KRA eTIMS integration](https://www.kra.go.ke/business/etims-electronic-tax-invoice-management-system/learn-about-etims/etims-system-to-system-integration)

## Developing & Verifying

```bash
go vet ./...
go test -race -cover ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
go build -o bin/kenya-tax-compliance ./cli
./bin/kenya-tax-compliance verify --db-dialect sqlite --db-dsn ./tax.db --tenant demo
./bin/kenya-tax-compliance serve --addr 127.0.0.1:8094
```

## Documentation

- [Getting Started](docs/getting-started.md)
- [Kenyan Tax Guide (VAT A–E, WHT, PAYE, TOT, Excise, Tourism, SEPT, Imports)](docs/kenya-tax-guide.md)
- [KRA eTIMS OSCU v2.0 Endpoints](docs/oscu-v2-endpoints.md)
- [Receipts & Printing (PDF, HTML, Thermal, ESC/POS, QR)](docs/receipts-and-printing.md)
- [HTTP API & CLI](docs/api-and-cli.md)
- [Architecture & Persistence](docs/architecture.md)
- [Production & Security](docs/production-and-security.md)
