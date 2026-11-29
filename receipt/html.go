package receipt

import (
	"bytes"
	"html/template"

	"github.com/kenya-tax-compliance/kenya-tax-compliance/money"
)

var htmlReceiptTmpl = template.Must(template.New("kra_receipt").Funcs(template.FuncMap{
	"fmtAmt":     money.FormatAmount,
	"fmtCompact": money.FormatCompact,
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}} - {{.Data.Metadata.InvoiceNumber}}</title>
<style>
  body { font-family: system-ui, -apple-system, Segoe UI, Roboto, sans-serif; color: #1f2937; margin: 0; padding: 24px; background: #f8fafc; }
  .sheet { max-width: 820px; margin: 0 auto; background: #fff; padding: 32px; border: 1px solid #e2e8f0; border-radius: 6px; }
  .banner { padding: 8px 12px; border-radius: 4px; font-weight: 600; font-size: 12px; text-align: center; margin-bottom: 16px; }
  .banner.fixture { background: #fff7ed; color: #9a3412; border: 1px solid #fdba74; }
  .banner.pending { background: #f1f5f9; color: #334155; border: 1px solid #cbd5e1; }
  .top { display: flex; justify-content: space-between; align-items: flex-start; border-bottom: 1px solid #e2e8f0; padding-bottom: 16px; margin-bottom: 18px; }
  .seller { text-align: right; font-size: 13px; line-height: 1.45; }
  .seller h2 { margin: 0 0 4px 0; font-size: 16px; color: #0f172a; }
  .title { font-size: 24px; font-weight: 700; letter-spacing: .5px; text-align: right; margin: 10px 0 18px; color: #0f172a; }
  .meta-grid { display: flex; justify-content: space-between; gap: 24px; margin-bottom: 20px; font-size: 13px; }
  .meta-table td { padding: 2px 6px; }
  .meta-table td:first-child { font-weight: 600; color: #475569; }
  .meta-table td:last-child { text-align: right; }
  table.items { width: 100%; border-collapse: collapse; font-size: 13px; margin-bottom: 12px; }
  table.items th, table.items td { border: 1px solid #cbd5e1; padding: 8px; }
  table.items th { background: #f1f5f9; text-align: left; font-weight: 600; }
  .num { text-align: right; font-variant-numeric: tabular-nums; }
  .totals { width: 280px; margin-left: auto; border-collapse: collapse; font-size: 13px; margin-bottom: 24px; }
  .totals td { padding: 6px 4px; border-bottom: 1px solid #e2e8f0; }
  .totals tr.bold td { font-weight: 700; font-size: 14px; }
  .scu { margin-top: 24px; padding-top: 16px; border-top: 2px solid #e2e8f0; display: flex; gap: 20px; align-items: flex-start; }
  .scu-meta { font-size: 13px; line-height: 1.6; }
  .scu-brand { color: #b91c1c; font-weight: 700; font-size: 13px; margin-bottom: 2px; }
  .hint { color: #64748b; font-size: 12px; margin-top: 6px; }
  @media print { body { background: #fff; padding: 0; } .sheet { border: none; padding: 0; } }
</style>
</head>
<body>
<div class="sheet">
  {{if .Data.IsLocalFixture}}<div class="banner fixture">LOCAL FIXTURE — SIMULATED eTIMS EVIDENCE (NOT OFFICIAL KRA ACCEPTANCE)</div>{{else if not .HasSCU}}<div class="banner pending">PLATFORM PAYMENT RECEIPT — NOT A KRA TAX INVOICE</div>{{end}}
  <div class="top">
    <div><strong>KENYA TAX COMPLIANCE</strong></div>
    <div class="seller">
      <h2>{{.Data.Seller.LegalName}}</h2>
      {{if .Data.Seller.Address}}<div>{{.Data.Seller.Address}}</div>{{end}}
      {{if .Data.Seller.City}}<div>{{.Data.Seller.City}} {{.Data.Seller.PostalCode}}</div>{{end}}
      {{if .Data.Seller.PIN}}<div>PIN {{.Data.Seller.PIN}}</div>{{end}}
      <div>{{if .Data.Seller.Country}}{{.Data.Seller.Country}}{{else}}Kenya{{end}}</div>
    </div>
  </div>
  <div class="title">{{.Title}}</div>
  <div class="meta-grid">
    <div>
      <div style="font-weight:600;color:#475569;">Bill To</div>
      <div style="font-weight:700;">{{if .Data.Buyer.LegalName}}{{.Data.Buyer.LegalName}}{{else}}Customer{{end}}</div>
      {{if .Data.Buyer.Address}}<div>{{.Data.Buyer.Address}}</div>{{end}}
      {{if .Data.Buyer.PIN}}<div>PIN: {{.Data.Buyer.PIN}}</div>{{end}}
      {{if .Data.Buyer.City}}<div>{{.Data.Buyer.City}}</div>{{end}}
    </div>
    <table class="meta-table">
      <tr><td>Invoice#</td><td>{{.Data.Metadata.InvoiceNumber}}</td></tr>
      <tr><td>Invoice Date</td><td>{{.Data.Metadata.InvoiceDate}}</td></tr>
      {{if .Data.Metadata.Terms}}<tr><td>Terms</td><td>{{.Data.Metadata.Terms}}</td></tr>{{end}}
      {{if .Data.Metadata.DueDate}}<tr><td>Due Date</td><td>{{.Data.Metadata.DueDate}}</td></tr>{{end}}
      {{if .Data.Metadata.PONumber}}<tr><td>P.O.#</td><td>{{.Data.Metadata.PONumber}}</td></tr>{{end}}
    </table>
  </div>
  <table class="items">
    <thead><tr><th>#</th><th>Item</th><th>Description</th><th class="num">Qty</th><th class="num">Rate</th><th class="num">Taxable</th><th class="num">VAT</th><th class="num">Amount</th></tr></thead>
    <tbody>
    {{range .Data.Lines}}
      <tr>
        <td>{{.Seq}}</td>
        <td>{{.ItemCode}}</td>
        <td>{{.Description}}</td>
        <td class="num">{{.QtyDisplay}} {{.Unit}}</td>
        <td class="num">{{fmtAmt .RateCents}}</td>
        <td class="num">{{fmtAmt .TaxableCents}}</td>
        <td class="num">{{fmtAmt .TaxCents}} ({{.TaxRatePercent}})</td>
        <td class="num">{{fmtAmt .AmountCents}}</td>
      </tr>
    {{end}}
      <tr style="font-weight:600;background:#f8fafc;">
        <td colspan="5" class="num">Sub Total</td>
        <td class="num">{{fmtAmt .Data.SubtotalTaxableCents}}</td>
        <td class="num">{{fmtAmt .Data.TotalTaxCents}}</td>
        <td class="num">{{fmtAmt .Data.TotalCents}}</td>
      </tr>
    </tbody>
  </table>
  <table class="totals">
    <tr class="bold"><td>Total</td><td class="num">{{fmtCompact .Data.TotalCents .Data.Metadata.Currency}}</td></tr>
    <tr><td>Payment Made</td><td class="num">(-) {{fmtAmt .Data.PaymentMadeCents}}</td></tr>
    <tr class="bold"><td>Balance Due</td><td class="num">{{fmtCompact .Data.BalanceDueCents .Data.Metadata.Currency}}</td></tr>
  </table>
  <h3 style="margin:0 0 8px 0;font-size:15px;">Tax Summary</h3>
  <table class="items">
    <thead><tr><th>Tax Details</th><th class="num">Taxable Amount ({{.Data.Metadata.Currency}})</th><th class="num">Tax Amount ({{.Data.Metadata.Currency}})</th></tr></thead>
    <tbody>
    {{range .Data.TaxSummary}}
      <tr><td>{{.Details}}</td><td class="num">{{fmtAmt .TaxableCents}}</td><td class="num">{{fmtAmt .TaxCents}}</td></tr>
    {{end}}
      <tr style="font-weight:700;background:#f8fafc;">
        <td>Total</td>
        <td class="num">{{fmtCompact .Data.SubtotalTaxableCents .Data.Metadata.Currency}}</td>
        <td class="num">{{fmtCompact .Data.TotalTaxCents .Data.Metadata.Currency}}</td>
      </tr>
    </tbody>
  </table>
  {{if .Data.SCU}}
  <div class="scu">
    <div>{{.QRSVG}}</div>
    <div class="scu-meta">
      <div class="scu-brand">KENYA REVENUE AUTHORITY</div>
      <div style="font-weight:700;margin-bottom:4px;">SCU INFORMATION</div>
      <div><strong>Date By SCU:</strong> {{.Data.SCU.DateBySCU}}</div>
      <div><strong>Control Unit Number:</strong> {{.Data.SCU.ControlUnitNumber}}</div>
      <div><strong>Control Unit Invoice No.:</strong> {{.Data.SCU.ControlUnitInvoiceNo}}</div>
      <div><strong>Internal Data:</strong> {{.Data.SCU.InternalData}}</div>
      <div><strong>Receipt Signature:</strong> {{.Data.SCU.ReceiptSignature}}</div>
      <div class="hint">{{.Data.SCU.QRHint}}</div>
    </div>
  </div>
  {{end}}
</div>
</body>
</html>`))

// RenderHTML generates a self-contained, print-ready HTML Tax Invoice / Receipt with inline SVG QR.
func RenderHTML(data ReceiptData) (string, error) {
	data.NormalizeTruthfulness()
	var qrSVG template.HTML
	if data.SCU != nil && data.SCU.VerificationURL != "" {
		svg, err := GenerateQRSVG(data.SCU.VerificationURL, 4)
		if err != nil {
			return "", err
		}
		qrSVG = template.HTML(svg)
	}
	var buf bytes.Buffer
	err := htmlReceiptTmpl.Execute(&buf, struct {
		Title  string
		HasSCU bool
		Data   ReceiptData
		QRSVG  template.HTML
	}{
		Title:  data.displayTitle(),
		HasSCU: data.HasCompleteSCU(),
		Data:   data,
		QRSVG:  qrSVG,
	})
	if err != nil {
		return "", err
	}
	return buf.String(), nil
}
