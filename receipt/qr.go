package receipt

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// GenerateQRPNG renders a KRA verification QR code as PNG bytes.
func GenerateQRPNG(payload string, sizePx int) ([]byte, error) {
	if err := validateQRPayload(payload); err != nil {
		return nil, err
	}
	if sizePx <= 0 {
		sizePx = 220
	}
	if sizePx > 2048 {
		return nil, errors.New("QR PNG size cannot exceed 2048 pixels")
	}
	return qrcode.Encode(payload, qrcode.Medium, sizePx)
}

// GenerateQRPNGDataURL renders a KRA verification QR code as a data:image/png;base64 URL.
func GenerateQRPNGDataURL(payload string, sizePx int) (string, error) {
	pngBytes, err := GenerateQRPNG(payload, sizePx)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes), nil
}

// GenerateQRSVG renders a crisp vector SVG QR code suitable for HTML/browser printing.
func GenerateQRSVG(payload string, modulePx int) (string, error) {
	if err := validateQRPayload(payload); err != nil {
		return "", err
	}
	if modulePx <= 0 {
		modulePx = 4
	}
	if modulePx > 32 {
		return "", errors.New("SVG QR module size cannot exceed 32 pixels")
	}
	q, err := qrcode.New(payload, qrcode.Medium)
	if err != nil {
		return "", err
	}
	bitmap := q.Bitmap()
	n := len(bitmap)
	size := n * modulePx

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" shape-rendering="crispEdges">`, size, size, size, size)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#ffffff"/>`, size, size)
	b.WriteString(`<path fill="#000000" d="`)
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if bitmap[y][x] {
				fmt.Fprintf(&b, "M%d,%dh%dv%dh-%dz", x*modulePx, y*modulePx, modulePx, modulePx, modulePx)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}

// GenerateQRASCII renders a QR code as ASCII "##" / "  " lines.
func GenerateQRASCII(payload string) (string, error) {
	if err := validateQRPayload(payload); err != nil {
		return "", err
	}
	q, err := qrcode.New(payload, qrcode.Medium)
	if err != nil {
		return "", err
	}
	return q.ToString(false), nil
}

// GenerateQRUnicode renders a compact half-block Unicode QR code for terminal/thermal preview.
func GenerateQRUnicode(payload string) (string, error) {
	if err := validateQRPayload(payload); err != nil {
		return "", err
	}
	q, err := qrcode.New(payload, qrcode.Medium)
	if err != nil {
		return "", err
	}
	bitmap := q.Bitmap()
	var b strings.Builder
	for y := 0; y < len(bitmap); y += 2 {
		for x := 0; x < len(bitmap[y]); x++ {
			top := bitmap[y][x]
			bot := false
			if y+1 < len(bitmap) {
				bot = bitmap[y+1][x]
			}
			switch {
			case top && bot:
				b.WriteRune('█')
			case top && !bot:
				b.WriteRune('▀')
			case !top && bot:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func validateQRPayload(payload string) error {
	if len(payload) > 4096 {
		return errors.New("QR payload exceeds 4096 bytes")
	}
	if strings.TrimSpace(payload) == "" {
		return errors.New("QR payload is required")
	}
	return nil
}
