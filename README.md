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
