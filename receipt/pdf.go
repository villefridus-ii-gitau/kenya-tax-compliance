package receipt

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/go-pdf/fpdf"
	"github.com/kenya-tax-compliance/kenya-tax-compliance/money"
)

// RenderPDF generates an A4 KRA-compliant Tax Invoice / Credit Note / Receipt PDF
// modeled after the attached Zoho/KRA Tax Invoice layout, including the Tax Summary
// table and the KRA SCU Information block with embedded QR code.
func RenderPDF(data ReceiptData) ([]byte, error) {
	data.NormalizeTruthfulness()

	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(14, 14, 14)
	pdf.SetAutoPageBreak(true, 16)
	pdf.SetTitle(data.displayTitle()+" "+data.Metadata.InvoiceNumber, true)
	pdf.SetCreator("kenya-tax-compliance", true)

	pageW, _ := pdf.GetPageSize()
	left, _, right, _ := pdf.GetMargins()
	contentW := pageW - left - right

	pdf.SetFooterFunc(func() {
		pdf.SetY(-12)
		pdf.SetFont("Helvetica", "", 8)
		pdf.SetTextColor(120, 120, 120)
		pdf.CellFormat(contentW/2, 5, data.displayTitle(), "", 0, "L", false, 0, "")
		pdf.CellFormat(contentW/2, 5, fmt.Sprintf("Page %d", pdf.PageNo()), "", 0, "R", false, 0, "")
	})
	pdf.AddPage()

	// Local fixture or non-tax-invoice banner
	if label := data.fixtureLabel(); label != "" {
		pdf.SetFillColor(255, 244, 229)
		pdf.SetTextColor(140, 70, 0)
		pdf.SetFont("Helvetica", "B", 8.5)
		pdf.CellFormat(contentW, 6, label, "1", 1, "C", true, 0, "")
		pdf.Ln(3)
	} else if !data.HasCompleteSCU() {
		pdf.SetFillColor(245, 245, 245)
		pdf.SetTextColor(80, 80, 80)
		pdf.SetFont("Helvetica", "B", 8.5)
		pdf.CellFormat(contentW, 6, "PLATFORM PAYMENT RECEIPT — NOT A KRA TAX INVOICE", "1", 1, "C", true, 0, "")
		pdf.Ln(3)
	}

	// Seller header (top right)
	pdf.SetTextColor(25, 25, 25)
	pdf.SetFont("Helvetica", "B", 11)
	sellerName := firstNonEmpty(data.Seller.LegalName, data.Seller.TradingName, "Seller")
	pdf.CellFormat(contentW, 5.5, sellerName, "", 1, "R", false, 0, "")
	pdf.SetFont("Helvetica", "", 8.5)
	pdf.SetTextColor(70, 70, 70)
	for _, line := range compactLines(
		data.Seller.Address,
		joinNonEmpty(", ", data.Seller.City, data.Seller.PostalCode),
		prefixIf("PIN ", data.Seller.PIN),
		firstNonEmpty(data.Seller.Country, "Kenya"),
	) {
		pdf.CellFormat(contentW, 4.2, line, "", 1, "R", false, 0, "")
	}

	pdf.Ln(3)
	pdf.SetDrawColor(210, 210, 210)
	pdf.Line(left, pdf.GetY(), pageW-right, pdf.GetY())
	pdf.Ln(3)

	// Document Title
	pdf.SetFont("Helvetica", "B", 16)
	pdf.SetTextColor(20, 20, 20)
	pdf.CellFormat(contentW, 8, data.displayTitle(), "", 1, "R", false, 0, "")
	pdf.Ln(2)

	// Two-column Bill To (left) & Invoice Meta (right)
	startY := pdf.GetY()
	halfW := contentW / 2

	pdf.SetFont("Helvetica", "B", 9)
	pdf.SetTextColor(80, 80, 80)
	pdf.CellFormat(halfW, 4.5, "Bill To", "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "B", 9.5)
	pdf.SetTextColor(20, 20, 20)
	pdf.CellFormat(halfW, 4.8, firstNonEmpty(data.Buyer.LegalName, data.Buyer.TradingName, "Walk-in Customer"), "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 8.5)
	pdf.SetTextColor(70, 70, 70)
	for _, line := range compactLines(
		data.Buyer.Address,
		joinNonEmpty(" ", data.Buyer.PostalCode, data.Buyer.City),
		prefixIf("PIN: ", data.Buyer.PIN),
		data.Buyer.Country,
	) {
		pdf.CellFormat(halfW, 4.2, line, "", 1, "L", false, 0, "")
	}
	leftEndY := pdf.GetY()

	pdf.SetXY(left+halfW, startY)
	metaRows := [][2]string{
		{"Invoice#", data.Metadata.InvoiceNumber},
		{"Invoice Date", data.Metadata.InvoiceDate},
		{"Terms", firstNonEmpty(data.Metadata.Terms, "Due on Receipt")},
		{"Due Date", firstNonEmpty(data.Metadata.DueDate, data.Metadata.InvoiceDate)},
	}
	if data.Metadata.PONumber != "" {
		metaRows = append(metaRows, [2]string{"P.O.#", data.Metadata.PONumber})
	}
	if data.Metadata.OriginalInvoiceNo != "" {
		metaRows = append(metaRows, [2]string{"Original Inv#", data.Metadata.OriginalInvoiceNo})
	}
	for _, r := range metaRows {
		pdf.SetX(left + halfW + 10)
		pdf.SetFont("Helvetica", "B", 8.5)
		pdf.SetTextColor(60, 60, 60)
		pdf.CellFormat(32, 4.6, r[0], "", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 8.5)
		pdf.SetTextColor(20, 20, 20)
		pdf.CellFormat(halfW-42, 4.6, r[1], "", 1, "R", false, 0, "")
	}
	if pdf.GetY() < leftEndY {
		pdf.SetY(leftEndY)
	}
	pdf.Ln(5)

	// Line Items Table
	// Columns: #(8), Item(20), Description(54), Qty(14), Rate(20), Taxable(22), VAT(22), Amount(22) = 182mm
	colW := []float64{8, 20, 54, 14, 20, 22, 22, 22}
	headers := []string{"#", "Item", "Description", "Qty", "Rate", "Taxable", "VAT", "Amount"}
	aligns := []string{"C", "L", "L", "R", "R", "R", "R", "R"}

	pdf.SetFillColor(246, 247, 249)
	pdf.SetDrawColor(210, 214, 220)
	pdf.SetTextColor(40, 40, 40)
	pdf.SetFont("Helvetica", "B", 8)
	for i, h := range headers {
		pdf.CellFormat(colW[i], 6.5, h, "1", 0, aligns[i], true, 0, "")
	}
	pdf.Ln(-1)

	pdf.SetFont("Helvetica", "", 8)
	pdf.SetTextColor(25, 25, 25)
	for _, l := range data.Lines {
		vatCell := money.FormatAmount(l.TaxCents) + " (" + l.TaxRatePercent + ")"
		vals := []string{
			fmt.Sprintf("%d", l.Seq),
			l.ItemCode,
			l.Description,
			l.QtyDisplay + " " + l.Unit,
			money.FormatAmount(l.RateCents),
			money.FormatAmount(l.TaxableCents),
			vatCell,
			money.FormatAmount(l.AmountCents),
		}
		for i, v := range vals {
			pdf.CellFormat(colW[i], 6, truncateStr(v, 34), "1", 0, aligns[i], false, 0, "")
		}
		pdf.Ln(-1)
	}

	// Sub Total row
	pdf.SetFont("Helvetica", "B", 8.5)
	pdf.CellFormat(colW[0]+colW[1]+colW[2]+colW[3]+colW[4], 6, "Sub Total", "1", 0, "R", true, 0, "")
	pdf.CellFormat(colW[5], 6, money.FormatAmount(data.SubtotalTaxableCents), "1", 0, "R", true, 0, "")
	pdf.CellFormat(colW[6], 6, money.FormatAmount(data.TotalTaxCents), "1", 0, "R", true, 0, "")
	pdf.CellFormat(colW[7], 6, money.FormatAmount(data.TotalCents), "1", 1, "R", true, 0, "")

	pdf.Ln(3)
	// Totals block on right
	cur := data.Metadata.Currency
	totRows := [][2]string{
		{"Total", money.FormatCompact(data.TotalCents, cur)},
		{"Payment Made", "(-) " + money.FormatAmount(data.PaymentMadeCents)},
		{"Balance Due", money.FormatCompact(data.BalanceDueCents, cur)},
	}
	for i, tr := range totRows {
		pdf.SetX(left + contentW - 72)
		if i == 0 || i == 2 {
			pdf.SetFont("Helvetica", "B", 9)
		} else {
			pdf.SetFont("Helvetica", "", 8.5)
		}
		pdf.CellFormat(36, 5.5, tr[0], "B", 0, "L", false, 0, "")
		pdf.CellFormat(36, 5.5, tr[1], "B", 1, "R", false, 0, "")
	}

	pdf.Ln(6)
	// Tax Summary Table
	pdf.SetFont("Helvetica", "B", 10.5)
	pdf.SetTextColor(25, 25, 25)
	pdf.CellFormat(contentW, 6, "Tax Summary", "", 1, "L", false, 0, "")

	tsW := []float64{contentW - 84, 42, 42}
	pdf.SetFont("Helvetica", "B", 8.5)
	pdf.SetFillColor(246, 247, 249)
	pdf.CellFormat(tsW[0], 6, "Tax Details", "1", 0, "L", true, 0, "")
	pdf.CellFormat(tsW[1], 6, "Taxable Amount ("+cur+")", "1", 0, "R", true, 0, "")
	pdf.CellFormat(tsW[2], 6, "Tax Amount ("+cur+")", "1", 1, "R", true, 0, "")

	pdf.SetFont("Helvetica", "", 8.5)
	for _, row := range data.TaxSummary {
		pdf.CellFormat(tsW[0], 5.5, row.Details, "1", 0, "L", false, 0, "")
		pdf.CellFormat(tsW[1], 5.5, money.FormatAmount(row.TaxableCents), "1", 0, "R", false, 0, "")
		pdf.CellFormat(tsW[2], 5.5, money.FormatAmount(row.TaxCents), "1", 1, "R", false, 0, "")
	}
	pdf.SetFont("Helvetica", "B", 8.5)
	pdf.CellFormat(tsW[0], 6, "Total", "1", 0, "L", true, 0, "")
	pdf.CellFormat(tsW[1], 6, money.FormatCompact(data.SubtotalTaxableCents, cur), "1", 0, "R", true, 0, "")
	pdf.CellFormat(tsW[2], 6, money.FormatCompact(data.TotalTaxCents, cur), "1", 1, "R", true, 0, "")

	// SCU Information Block + QR Code
	if data.SCU != nil {
		pdf.Ln(8)
		if pdf.GetY() > 230 {
			pdf.AddPage()
		}
		pdf.SetFont("Helvetica", "B", 10)
		pdf.SetTextColor(180, 20, 20)
		pdf.CellFormat(contentW, 5.5, "KENYA REVENUE AUTHORITY", "", 1, "L", false, 0, "")
		pdf.SetFont("Helvetica", "B", 9)
		pdf.SetTextColor(25, 25, 25)
		pdf.CellFormat(contentW, 5, "SCU INFORMATION", "", 1, "L", false, 0, "")
		pdf.Ln(2)

		scuY := pdf.GetY()
		qrSize := 32.0
		if data.SCU.VerificationURL != "" {
			if pngBytes, err := GenerateQRPNG(data.SCU.VerificationURL, 220); err == nil {
				opt := fpdf.ImageOptions{ImageType: "PNG", ReadDpi: true}
				pdf.RegisterImageOptionsReader("kra_qr", opt, bytes.NewReader(pngBytes))
				pdf.ImageOptions("kra_qr", left, scuY, qrSize, qrSize, false, opt, 0, "")
			}
		}

		infoX := left + qrSize + 6
		scuRows := [][2]string{
			{"Date By SCU", ": " + data.SCU.DateBySCU},
			{"Control Unit Number", ": " + data.SCU.ControlUnitNumber},
			{"Control Unit Invoice No.", ": " + data.SCU.ControlUnitInvoiceNo},
			{"Internal Data", ": " + data.SCU.InternalData},
			{"Receipt Signature", ": " + data.SCU.ReceiptSignature},
		}
		pdf.SetY(scuY)
		for _, r := range scuRows {
			pdf.SetX(infoX)
			pdf.SetFont("Helvetica", "B", 8.5)
			pdf.SetTextColor(40, 40, 40)
			pdf.CellFormat(44, 5, r[0], "", 0, "L", false, 0, "")
			pdf.SetFont("Helvetica", "", 8.5)
			pdf.CellFormat(contentW-qrSize-50, 5, r[1], "", 1, "L", false, 0, "")
		}
		pdf.SetX(infoX)
		pdf.Ln(1)
		pdf.SetX(infoX)
		pdf.SetFont("Helvetica", "I", 8)
		pdf.SetTextColor(95, 95, 95)
		pdf.CellFormat(contentW-qrSize-6, 4.5, data.SCU.QRHint, "", 1, "L", false, 0, "")
	}

	var out bytes.Buffer
	if err := pdf.Output(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func joinNonEmpty(sep string, vals ...string) string {
	var parts []string
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, sep)
}

func prefixIf(prefix, v string) string {
	if strings.TrimSpace(v) == "" {
		return ""
	}
	return prefix + strings.TrimSpace(v)
}

func compactLines(vals ...string) []string {
	var out []string
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func truncateStr(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	end, suffix := max, ""
	if max > 3 {
		end, suffix = max-3, "..."
	}
	for pos := range s {
		if end == 0 {
			return s[:pos] + suffix
		}
		end--
	}
	return s
}
