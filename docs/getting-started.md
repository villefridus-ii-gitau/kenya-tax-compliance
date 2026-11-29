# Getting Started

## 1. Install
```bash
go get github.com/kenya-tax-compliance/kenya-tax-compliance
```

## 2. Stateless Tax Calculation (No Setup)
```go
taxable, vat, total, err := ktc.CalculateVAT(52200, ktc.TaxStandard, ktc.PriceInclusive)
// taxable = 45000 (KES 450.00), vat = 7200 (KES 72.00), total = 52200 (KES 522.00)
```

## 3. Ask What Tax Applies
```go
sugs := ktc.SuggestTax("exported coffee")
// Code C (0%), InputVATRecoverable = true, VAT Act Second Schedule
```

## 4. Issue an eTIMS Invoice & Render PDF/Thermal Receipt
See `examples/go/quickstart/main.go` and `examples/go/zoho_style_invoice/main.go`.
