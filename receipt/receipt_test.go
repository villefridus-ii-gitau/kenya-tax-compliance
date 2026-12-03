package receipt

import (
	"bytes"
	"strings"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
	"github.com/villefridus-ii-gitau/kenya-tax-compliance/tax"
)

func sampleZohoReceipt() ReceiptData {
	return ReceiptData{
		Kind:           KindTaxInvoice,
		IsTaxInvoice:   true,
		EvidenceSource: oscu.EvidenceProvider,
		Seller: PartyInfo{
			LegalName:  "ZOHO SOFTWARE SOLUTIONS PRIVATE LTD",
			Address:    "The Address, Muthangari Drive",
			City:       "Nairobi",
			PostalCode: "00100",
			PIN:        "P052296195S",
			Country:    "Kenya",
		},
		Buyer: PartyInfo{
			LegalName:  "Test",
			Address:    "00100",
			City:       "Nairobi",
			PostalCode: "00100",
			Country:    "Kenya",
		},
		Metadata: ReceiptMetadata{
			InvoiceNumber: "80210033566",
			InvoiceDate:   "01/11/2026",
			Terms:         "Due on Receipt",
			DueDate:       "01/11/2026",
			PONumber:      "2007231847773",
			Currency:      "KES",
		},
		Lines: []ReceiptLine{
			{
				Seq:            1,
				ItemCode:       "3570100F",
				Description:    "Service : Zoho CPaaS",
				QtyDisplay:     "1.00",
				Unit:           "unit",
				RateCents:      52200,
				TaxableCents:   45000,
				TaxCode:        "B",
				TaxRatePercent: "16.00%",
				TaxCents:       7200,
				AmountCents:    52200,
			},
		},
		SubtotalTaxableCents: 45000,
		TotalTaxCents:        7200,
		TotalCents:           52200,
		PaymentMadeCents:     52200,
		BalanceDueCents:      0,
		TaxSummary: []tax.TaxSummaryRow{
			{TaxType: tax.TaxStandard, Details: "General Rate (B) - 16", TaxableCents: 45000, TaxCents: 7200},
			{TaxType: tax.TaxZeroRated, Details: "Zero Rate (C) - 0", TaxableCents: 0, TaxCents: 0},
			{TaxType: tax.TaxExempt, Details: "Exempt (A) - Ex", TaxableCents: 0, TaxCents: 0},
		},
		SCU: &SCUInfo{
			DateBySCU:            "01/11/2026 11:38:09",
			ControlUnitNumber:    "KRACU0400000391",
			ControlUnitInvoiceNo: "KRACU0400000391 / 31632",
			InternalData:         "XBIB-QI7W-YKXK-GCYI-C72C-3ESV-4A",
			ReceiptSignature:     "WQQC-FVVP-NZCO-C63H",
			VerificationURL:      "https://etims.kra.go.ke/common/link/etims/receipt/indexEtimsReceiptData?Data=P052296195S00WQQCFVVPNZCOC63H",
		},
	}
}

func TestPrinterTextAndSandboxEvidence(t *testing.T) {
	data := sampleZohoReceipt()
	data.EvidenceSource = oscu.EvidenceSandbox
	data.Seller.LegalName = "Demo\x1b\x70\x00Printer"
	raw, err := RenderESCPOS(data, 48)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("\x1b\x70\x00")) || !bytes.Contains(raw, []byte("KRA SANDBOX")) {
		t.Fatal("printer output must filter control bytes in text and label sandbox evidence")
	}
	html, err := RenderHTML(data)
	if err != nil || !strings.Contains(html, "KRA SANDBOX") {
		t.Fatalf("sandbox label missing from receipt HTML: %v", err)
	}
}

func TestAllReceiptFormatsAndTruthfulness(t *testing.T) {
	d := sampleZohoReceipt()

	pdfBytes, err := RenderPDF(d)
	if err != nil || !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		t.Fatalf("invalid PDF output: err=%v len=%d", err, len(pdfBytes))
	}

	htmlOut, err := RenderHTML(d)
	if err != nil || !strings.Contains(htmlOut, "<svg") || !strings.Contains(htmlOut, "KRACU0400000391") {
		t.Fatalf("invalid HTML output: err=%v", err)
	}

	// XSS escaping check
	xss := d
	xss.Buyer.LegalName = "<script>alert(1)</script>"
	xssHTML, err := RenderHTML(xss)
	if err != nil || strings.Contains(xssHTML, "<script>") {
		t.Fatalf("HTML template did not escape buyer name")
	}

	th80, err := RenderThermalText(d, 48)
	if err != nil || !strings.Contains(th80, "KRACU0400000391") || !strings.Contains(th80, "KES522.00") {
		t.Fatalf("invalid 80mm thermal output: %v", err)
	}
	th58, err := RenderThermalText(d, 32)
	if err != nil || len(th58) == 0 {
		t.Fatalf("invalid 58mm thermal output: %v", err)
	}

	esc, err := RenderESCPOS(d, 48)
	if err != nil || !bytes.HasPrefix(esc, []byte{0x1B, 0x40}) || !bytes.Contains(esc, []byte{0x1D, 0x28, 0x6B}) {
		t.Fatalf("invalid ESC/POS output: err=%v len=%d", err, len(esc))
	}

	png, err := GenerateQRPNG(d.SCU.VerificationURL, 180)
	if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
		t.Fatalf("invalid QR PNG: %v", err)
	}

	// Truthfulness: missing SCU downgrades TAX INVOICE to PAYMENT RECEIPT
	pending := d
	pending.SCU = nil
	pending.NormalizeTruthfulness()
	if pending.IsTaxInvoice || pending.Kind != KindReceipt {
		t.Fatalf("expected unaccepted receipt to downgrade, got %+v", pending)
	}
	if err := pending.ValidateForTaxInvoice(); err == nil {
		t.Fatal("expected ValidateForTaxInvoice error when SCU missing")
	}
}
