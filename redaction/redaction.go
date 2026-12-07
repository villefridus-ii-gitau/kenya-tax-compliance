// Package redaction recursively masks KRA communication keys (cmcKey), passwords,
// auth tokens, webhook secrets, Kenyan phone numbers, emails, and National IDs before logging.
package redaction

import (
	"regexp"
	"strings"
)

var (
	reEmail   = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	reKEPhone = regexp.MustCompile(`(\+?254|0)(7|1)\d{8}\b`)
	reKenID   = regexp.MustCompile(`\b\d{8}\b`)
	reKRAPIN  = regexp.MustCompile(`(?i)\bA\d{9}[A-Z]\b`)
)

// Keys are matched after lower-casing and stripping separators, so
// "cmcKey", "cmc-key", and "CMC_KEY" all hit the same protection.
var sensitiveKeys = map[string]bool{
	"cmckey": true, "userpswd": true, "usrpswd": true,
	"pwd": true, "password": true, "secret": true, "token": true,
	"authtoken": true, "apikey": true, "xapikey": true, "webhooksecret": true,
	"passkey": true, "consumersecret": true, "clientsecret": true,
	"accesstoken": true, "refreshtoken": true, "sessiontoken": true,
	"bearer": true, "bearertoken": true, "privatekey": true,
	"phone": true, "phonenumber": true, "mobileno": true, "email": true, "emailaddress": true,
	"telno": true, "custmblno": true, "nationalid": true, "idnumber": true,
	"pin": true, "custtin": true, "supplrtin": true, "authorization": true,
}

func normalizeKey(k string) string {
	k = strings.ToLower(strings.TrimSpace(k))
	var b strings.Builder
	for _, r := range k {
		if r == '-' || r == '_' || r == ' ' || r == '.' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// RedactString masks emails, Kenyan phone numbers, and 8-digit IDs in arbitrary text.
func RedactString(s string) string {
	out := reEmail.ReplaceAllString(s, "[REDACTED_EMAIL]")
	out = reKEPhone.ReplaceAllString(out, "[REDACTED_PHONE]")
	out = reKenID.ReplaceAllString(out, "[REDACTED_ID]")
	out = reKRAPIN.ReplaceAllString(out, "[REDACTED_PIN]")
	return out
}

// RedactValue recursively redacts strings, slices, and maps.
func RedactValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return RedactMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = RedactValue(item)
		}
		return out
	case []string:
		out := make([]string, len(x))
		for i, item := range x {
			out[i] = RedactString(item)
		}
		return out
	case string:
		return RedactString(x)
	default:
		return v
	}
}

// RedactMap returns a copy of m with sensitive keys and PII redacted.
func RedactMap(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if sensitiveKeys[normalizeKey(k)] {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = RedactValue(v)
	}
	return out
}
