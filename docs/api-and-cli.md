# HTTP API & CLI

## CLI
- `kenya-tax-compliance calc --price 522 --tax B --inclusive`
- `kenya-tax-compliance suggest "exported coffee"`
- `kenya-tax-compliance guide [VAT|WHT|PAYE|TOT|...]`
- `kenya-tax-compliance invoice --price 522 --tax B --inclusive --format pdf --out invoice.pdf`
- `kenya-tax-compliance verify --db-dialect sqlite --db-dsn ./tax.db`
- `kenya-tax-compliance serve --addr 127.0.0.1:8094 --auth-token secret`

## HTTP API Mounting
```go
mux := http.NewServeMux()
_, err := ktc.Mount(mux, client.Hub, ktc.MountOptions{Prefix: "/api/tax"})
```
Open `/api/tax/ui/` for the embedded Studio UI.
