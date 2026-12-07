package redaction

import "testing"

func TestRedactMapKeySpellingVariants(t *testing.T) {
	for _, key := range []string{
		"cmcKey", "cmc-key", "CMC_KEY", "apiKey", "api-key", "X-Api-Key",
		"access_token", "AccessToken", "client secret", "phone_number", "PIN",
	} {
		out := RedactMap(map[string]any{key: "sensitive-value"})
		if out[key] != "[REDACTED]" {
			t.Errorf("key %q not redacted: %v", key, out[key])
		}
	}
	out := RedactMap(map[string]any{"note": "nothing sensitive"})
	if out["note"] != "nothing sensitive" {
		t.Errorf("benign value changed: %v", out["note"])
	}
}
