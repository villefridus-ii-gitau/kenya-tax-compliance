# kenya-tax-compliance

A modular, pure-Go (`CGO_ENABLED=0`), portable library, HTTP API, CLI, embedded Studio UI, and polyglot SDK suite for **Kenyan KRA Tax Compliance & eTIMS OSCU v2.0**.

Give it a price and a KRA tax code (`A`–`E`) — or ask `SuggestTax` what tax applies to any good or service — and it calculates exact `ROUND_HALF_UP` integer-cent totals, handles all **21 KRA eTIMS OSCU v2.0 endpoints**, manages idempotent numbering & reconciliation, fires signed callbacks/webhooks, and generates **print-ready KRA Tax Invoices & Receipts** (A4 PDF, HTML+SVG QR, Thermal 80mm/58mm, ESC/POS binary, and QR PNG/SVG).

## 30-Second Quick Start

```go
package main

import (
    "context"
    "fmt"
    "log"

    ktc "github.com/kenya-tax-compliance/kenya-tax-compliance"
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

- **Exact Kenyan Tax Calculators (`tax/`)**:
  - **VAT Categories (`A`–`E`)**: `A` Exempt (0%, no input claim), `B` Standard (16%), `C` Zero-Rated (0%, input claimable), `D` Non-VAT (0%), `E` Reduced (8%).
  - **All Major Kenyan Statutory Taxes**: Withholding Tax (`WHT`), 2% Withholding VAT (`WHVAT`), 1.5% Turnover Tax (`TOT`), 7.5% Monthly Rental Income (`MRI`), Excise Duty, 2% Catering & Tourism Development Levy (`CTDL`), 3% Significant Economic Presence Tax (`SEPT`), Monthly `PAYE` + `NSSF` + 2.75% `SHIF` + 1.5% `Housing Levy`, Customs Import Duties (`Duty + Excise + 2.5% IDF + 2.0% RDL + 16% Import VAT`), `CIT` (30%/37.5%), and `CGT` (15%).
  - **Customizable `tax.Policy`**: Override any rate for future Finance Acts without modifying library code.
  - **Smart Tax Guide & Classifier (`SuggestTax`, `AllTaxGuides`, `VATScheduleItems`)**: Plain-English guidance on what is Exempt vs Zero-Rated vs 16% Standard VAT, plus extra applicable levies.
- **Complete KRA eTIMS OSCU v2.0 Client & Local Simulator (`oscu/`)**:
  - All **21 OSCU v2.0 endpoints** (`/selectInitOsdcInfo`, `/selectCodeList`, `/selectItemClsList`, `/selectBhfList`, `/selectNoticeList`, `/selectCustomer`, `/saveBhfCustomer`, `/saveBhfUser`, `/saveBhfInsurance`, `/saveItem`, `/selectItemList`, `/saveItemComposition`, `/selectImportItemList`, `/updateImportItem`, `/saveTrnsSalesOsdc`, `/selectTrnsSalesList`, `/selectTrnsPurchaseSalesList`, `/insertTrnsPurchase`, `/selectStockMoveList`, `/insertStockIO`, `/saveStockMaster` + gated recovery `/selectTrnsSalesOsdc`).
- **Print-Ready KRA Receipts & Tax Invoices (`receipt/`)**:
  - A4 **PDF**, **HTML** (with inline SVG QR), **Thermal 80mm / 58mm**, **ESC/POS** binary commands (with native `GS ( k` QR code), and **QR PNG / SVG / Unicode**.
  - Enforces **evidence truthfulness**: unaccepted documents render as `PAYMENT RECEIPT (NOT A TAX INVOICE)`; local simulator outputs carry a visible `LOCAL FIXTURE` banner.
- **Pluggable Persistence, Security & Audit (`store/`, `audit/`, `redaction/`)**:
  - Memory, pure-Go SQL (`SQLite`, `PostgreSQL`, `MySQL`, `SQL Server`, `Oracle`) with `ktc_` table prefix for shared DBs, `SplitStore` for isolated audit DBs, and `NoSQL` adapter.
  - Tamper-evident per-tenant SHA-256 audit chain with automatic `cmcKey` & PII redaction.
  - Fail-closed Bearer API auth, fail-closed HMAC-SHA256 webhooks, TLS 1.2+ minimum, redirect refusal, and zero `cmcKey` persistence.

## Developing & Verifying

```bash
go vet ./...
go test -race -cover ./...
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
