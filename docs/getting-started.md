# Getting Started

## Go library

The Go module path is `github.com/mwangigitau/kenya-tax-compliance`. Give the consuming environment Git access to the private repository and include the module path in `GOPRIVATE`. This keeps dependency lookups for this repository on authenticated Git.

```bash
GOPRIVATE=github.com/mwangigitau/kenya-tax-compliance \
  go get github.com/mwangigitau/kenya-tax-compliance@main
```

Pin the reviewed release tag or commit in production applications. Replace imports under `github.com/kenya-tax-compliance/kenya-tax-compliance` if you used the earlier checkout through a local module replacement.

Import the root package as `ktc`. Use integer cents when amounts originate in an accounting system.

```go
taxable, vat, total, err := ktc.CalculateVAT(52200, ktc.TaxStandard, ktc.PriceInclusive)
// taxable = 45000 (KES 450.00), vat = 7200 (KES 72.00), total = 52200 (KES 522.00)
```

`SuggestTax` can help locate examples in the tax guide. Review any suggested classification against the applicable supply and transaction date.

```go
sugs := ktc.SuggestTax("exported coffee")
// Code C (0%), InputVATRecoverable = true, VAT Act Second Schedule
```

Use `NewMemoryClient` for local tests. Pass an order identifier as `QuickInvoiceRequest.IdempotencyKey` or `InvoiceRequest.IdempotencyKey` for durable integrations. Inspect `result.Document.Status` whenever a call returns both a result and an error.

## Share a SQL connection pool

```go
client, err := ktc.New(ctx, ktc.Config{
    SharedSQLDB:  db,
    Dialect:      ktc.DialectPostgres,
    TablePrefix:  "billing_tax_",
    AutoMigrate:  true,
    Environment:  ktc.EnvLocal,
    APIAuthToken: apiToken,
})
if err != nil {
    return err
}
defer client.Close() // The application owns and closes db.

mux := http.NewServeMux()
if _, err := ktc.Mount(mux, client.Hub, ktc.MountOptions{Prefix: "/api/tax"}); err != nil {
    return err
}
```

Enable `AutoMigrate` on a migration process or the first startup, then use the same prefix and schema in your application. To open a dedicated database by DSN, register the desired `database/sql` driver. The `store/sql/drivers` package registers the bundled pure-Go drivers. [Architecture and persistence](architecture.md)

## HTTP SDKs

- **Go** imports `github.com/mwangigitau/kenya-tax-compliance/sdk/go`. Construct a client with `NewClient(baseURL, token)`. Set `UseJSONNumber` to preserve full 64-bit monetary integers in response maps.
- **Python** uses Python 3.9 or later. Run `python -m pip install ./sdk/python` from this checkout, then import `KenyaTaxClient` from `kenya_tax_compliance`.
- **TypeScript** uses an ESM build and Node.js 22 or later. From `sdk/typescript`, run `npm ci` and `npm pack`. Install the resulting tarball in the consuming project and import `KenyaTaxClient` from `kenya-tax-compliance`. Amounts in JavaScript are limited to safe integers.

Pass the mounted base URL, such as `https://billing.example.com/api/tax`, and the Bearer token for fiscal requests. All three SDKs support loopback HTTP for local development and refuse redirects.

Use `CalculateStatutory` in the Go SDK, `calculate_statutory` in Python, or `calculateStatutory` in TypeScript to pass a statutory calculation payload. [Statutory request examples](api-and-cli.md#dated-statutory-calculations)

[Go quick start](../examples/go/quickstart/main.go) · [Go shared database example](../examples/go/shared_db_and_mount/main.go) · [Python quick start](../examples/python/quickstart.py) · [TypeScript quick start](../examples/typescript/quickstart.ts)
