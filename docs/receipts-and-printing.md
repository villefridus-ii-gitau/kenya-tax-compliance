# Receipts & Printing

`receipt` renders a single `ReceiptData` model in multiple formats.

- `RenderPDF(data)` — A4 PDF with seller/buyer blocks, line items, Tax Summary (`B`, `C`, `A`, `D`, `E`), and KRA SCU Information with embedded PNG QR code.
- `RenderHTML(data)` — Responsive printable HTML with inline SVG QR code.
- `RenderThermalText(data, 48|32)` — 80mm (48-col) and 58mm (32-col) plain-text thermal receipt with Unicode QR preview.
- `RenderESCPOS(data, 48|32)` — Binary ESC/POS printer commands with native `GS ( k` Model 2 QR code and paper cut.
- `GenerateQRPNG` / `GenerateQRSVG` / `GenerateQRUnicode` — Standalone QR generators for `https://etims.kra.go.ke/common/link/etims/receipt/indexEtimsReceiptData?Data=...`.

The fiscal engine attaches control-unit evidence to accepted documents. Other sales render as payment receipts, and unresolved credits render as unconfirmed credit notes. Fixture and sandbox evidence carry visible labels in PDF, HTML, thermal text, and ESC/POS.

Printer text is filtered for control characters. Use `RenderESCPOS` with a printer that supports native Model 2 QR commands. Use `RenderThermalText` for plain-text preview.
