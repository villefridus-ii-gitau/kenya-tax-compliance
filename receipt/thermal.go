package receipt

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/kenya-tax-compliance/kenya-tax-compliance/money"
)

// RenderThermalText formats a 48-column (80mm) or 32-column (58mm) plain-text thermal receipt.
func RenderThermalText(data ReceiptData, cols int) (string, error) {
	data.NormalizeTruthfulness()
	if cols <= 0 {
		cols = 48
	}
	if cols < 28 {
		cols = 28
	}
	sep := strings.Repeat("-", cols)
	dsep := strings.Repeat("=", cols)

	var b strings.Builder
	writeCenter(&b, firstNonEmpty(data.Seller.LegalName, data.Seller.TradingName, "SELLER"), cols)
	if data.Seller.Address != "" {
		writeCenter(&b, data.Seller.Address, cols)
	}
	if data.Seller.PIN != "" {
		writeCenter(&b, "PIN: "+data.Seller.PIN, cols)
	}
	b.WriteString(dsep + "\n")
	writeCenter(&b, data.displayTitle(), cols)
	if data.IsLocalFixture {
		writeCenter(&b, "** LOCAL FIXTURE - NOT KRA **", cols)
	}
	b.WriteString(sep + "\n")
	b.WriteString(kvLine("Invoice#:", data.Metadata.InvoiceNumber, cols) + "\n")
	b.WriteString(kvLine("Date:", data.Metadata.InvoiceDate, cols) + "\n")
	if data.Buyer.LegalName != "" {
		b.WriteString(kvLine("Customer:", data.Buyer.LegalName, cols) + "\n")
	}
	if data.Buyer.PIN != "" {
		b.WriteString(kvLine("Cust PIN:", data.Buyer.PIN, cols) + "\n")
	}
	b.WriteString(sep + "\n")

	for _, l := range data.Lines {
		b.WriteString(truncateStr(l.Description, cols) + "\n")
		left := fmt.Sprintf("  %s x %s [%s]", l.QtyDisplay, money.FormatAmount(l.RateCents), l.TaxCode)
		right := money.FormatAmount(l.AmountCents)
		b.WriteString(kvLine(left, right, cols) + "\n")
	}
	b.WriteString(sep + "\n")

	cur := data.Metadata.Currency
	b.WriteString(kvLine("Sub Total (Taxable):", money.FormatAmount(data.SubtotalTaxableCents), cols) + "\n")
	b.WriteString(kvLine("Total VAT:", money.FormatAmount(data.TotalTaxCents), cols) + "\n")
	b.WriteString(kvLine("TOTAL:", money.FormatCompact(data.TotalCents, cur), cols) + "\n")
	b.WriteString(kvLine("Paid:", money.FormatAmount(data.PaymentMadeCents), cols) + "\n")
	b.WriteString(kvLine("Balance:", money.FormatCompact(data.BalanceDueCents, cur), cols) + "\n")
	b.WriteString(sep + "\n")

	b.WriteString("TAX SUMMARY\n")
	for _, row := range data.TaxSummary {
		b.WriteString(kvLine(truncateStr(row.Details, cols-14), money.FormatAmount(row.TaxCents), cols) + "\n")
	}

	if data.SCU != nil {
		b.WriteString(dsep + "\n")
		writeCenter(&b, "KRA SCU INFORMATION", cols)
		b.WriteString(kvLine("SCU Date:", data.SCU.DateBySCU, cols) + "\n")
		b.WriteString(kvLine("CU No:", data.SCU.ControlUnitNumber, cols) + "\n")
		b.WriteString(kvLine("CU Inv:", data.SCU.ControlUnitInvoiceNo, cols) + "\n")
		b.WriteString("Internal: " + data.SCU.InternalData + "\n")
		b.WriteString("Sign:     " + data.SCU.ReceiptSignature + "\n")
		if data.SCU.VerificationURL != "" {
			if qr, err := GenerateQRUnicode(data.SCU.VerificationURL); err == nil {
				b.WriteString("\n" + qr)
			}
			b.WriteString(data.SCU.QRHint + "\n")
		}
	}
	b.WriteString(dsep + "\n")
	return b.String(), nil
}

// RenderESCPOS produces ESC/POS thermal printer binary commands including
// bold/centered headers, line items, Tax Summary, SCU Information, native
// GS ( k Model 2 QR code commands, and paper cut.
func RenderESCPOS(data ReceiptData, cols int) ([]byte, error) {
	data.NormalizeTruthfulness()
	if cols <= 0 {
		cols = 48
	}
	var buf bytes.Buffer
	// ESC @ (Initialize printer)
	buf.Write([]byte{0x1B, 0x40})
	// Center + Bold + Double height
	buf.Write([]byte{0x1B, 0x61, 0x01, 0x1B, 0x45, 0x01, 0x1D, 0x21, 0x01})
	buf.WriteString(firstNonEmpty(data.Seller.LegalName, "SELLER") + "\n")
	buf.Write([]byte{0x1D, 0x21, 0x00, 0x1B, 0x45, 0x00})
	if data.Seller.PIN != "" {
		buf.WriteString("PIN: " + data.Seller.PIN + "\n")
	}
	buf.Write([]byte{0x1B, 0x45, 0x01})
	buf.WriteString(data.displayTitle() + "\n")
	buf.Write([]byte{0x1B, 0x45, 0x00, 0x1B, 0x61, 0x00})

	sep := strings.Repeat("-", cols) + "\n"
	buf.WriteString(sep)
	buf.WriteString(kvLine("Invoice#:", data.Metadata.InvoiceNumber, cols) + "\n")
	buf.WriteString(kvLine("Date:", data.Metadata.InvoiceDate, cols) + "\n")
	buf.WriteString(sep)
	for _, l := range data.Lines {
		buf.WriteString(truncateStr(l.Description, cols) + "\n")
		left := fmt.Sprintf(" %s x %s [%s]", l.QtyDisplay, money.FormatAmount(l.RateCents), l.TaxCode)
		buf.WriteString(kvLine(left, money.FormatAmount(l.AmountCents), cols) + "\n")
	}
	buf.WriteString(sep)
	cur := data.Metadata.Currency
	buf.WriteString(kvLine("Taxable:", money.FormatAmount(data.SubtotalTaxableCents), cols) + "\n")
	buf.WriteString(kvLine("VAT:", money.FormatAmount(data.TotalTaxCents), cols) + "\n")
	buf.Write([]byte{0x1B, 0x45, 0x01})
	buf.WriteString(kvLine("TOTAL:", money.FormatCompact(data.TotalCents, cur), cols) + "\n")
	buf.Write([]byte{0x1B, 0x45, 0x00})

	if data.SCU != nil {
		buf.WriteString(sep)
		buf.Write([]byte{0x1B, 0x61, 0x01, 0x1B, 0x45, 0x01})
		buf.WriteString("KRA SCU INFORMATION\n")
		buf.Write([]byte{0x1B, 0x45, 0x00, 0x1B, 0x61, 0x00})
		buf.WriteString("SCU Date: " + data.SCU.DateBySCU + "\n")
		buf.WriteString("CU No:    " + data.SCU.ControlUnitNumber + "\n")
		buf.WriteString("CU Inv:   " + data.SCU.ControlUnitInvoiceNo + "\n")
		buf.WriteString("Internal: " + data.SCU.InternalData + "\n")
		buf.WriteString("Sign:     " + data.SCU.ReceiptSignature + "\n")
		if data.SCU.VerificationURL != "" {
			buf.Write([]byte{0x1B, 0x61, 0x01})
			writeESCPOSQR(&buf, data.SCU.VerificationURL)
			buf.Write([]byte{0x1B, 0x61, 0x00})
		}
	}

	// Feed & Partial Cut (GS V 66 3)
	buf.Write([]byte{0x0A, 0x0A, 0x0A, 0x1D, 0x56, 0x42, 0x03})
	return buf.Bytes(), nil
}

func writeESCPOSQR(buf *bytes.Buffer, payload string) {
	// Function 165: Model 2
	buf.Write([]byte{0x1D, 0x28, 0x6B, 0x04, 0x00, 0x31, 0x41, 0x32, 0x00})
	// Function 167: Module size 5
	buf.Write([]byte{0x1D, 0x28, 0x6B, 0x03, 0x00, 0x31, 0x43, 0x05})
	// Function 169: Error correction M (49)
	buf.Write([]byte{0x1D, 0x28, 0x6B, 0x03, 0x00, 0x31, 0x45, 0x31})
	// Function 180: Store data
	pLen := len(payload) + 3
	pL := byte(pLen & 0xFF)
	pH := byte((pLen >> 8) & 0xFF)
	buf.Write([]byte{0x1D, 0x28, 0x6B, pL, pH, 0x31, 0x50, 0x30})
	buf.WriteString(payload)
	// Function 181: Print QR
	buf.Write([]byte{0x1D, 0x28, 0x6B, 0x03, 0x00, 0x31, 0x51, 0x30})
	buf.WriteByte(0x0A)
}

func writeCenter(b *strings.Builder, s string, cols int) {
	s = truncateStr(strings.TrimSpace(s), cols)
	pad := (cols - len(s)) / 2
	if pad > 0 {
		b.WriteString(strings.Repeat(" ", pad))
	}
	b.WriteString(s + "\n")
}

func kvLine(left, right string, cols int) string {
	space := cols - len(left) - len(right)
	if space < 1 {
		maxL := cols - len(right) - 1
		if maxL < 1 {
			return truncateStr(left+" "+right, cols)
		}
		left = truncateStr(left, maxL)
		space = cols - len(left) - len(right)
	}
	return left + strings.Repeat(" ", space) + right
}
