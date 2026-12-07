package receipt

import (
	"testing"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/oscu"
)

func TestKindAndEvidenceSpellingsNormalize(t *testing.T) {
	d := ReceiptData{
		Kind:           "invoice",
		EvidenceSource: oscu.EvidenceSource("simulator"),
	}
	d.NormalizeTruthfulness()
	if d.EvidenceSource != oscu.EvidenceLocalFixture || !d.IsLocalFixture {
		t.Errorf("fixture label lost for 'simulator' spelling: %q fixture=%v", d.EvidenceSource, d.IsLocalFixture)
	}
	if got := d.fixtureLabel(); got == "" {
		t.Error("fixture receipts must carry the LOCAL FIXTURE label")
	}
	// No SCU evidence: the alias-resolved kind still downgrades.
	if d.Kind != KindReceipt {
		t.Errorf("kind = %q, want downgraded %q", d.Kind, KindReceipt)
	}
	d2 := ReceiptData{Kind: "Credit-Note", EvidenceSource: "LOCAL"}
	d2.NormalizeTruthfulness()
	if d2.Kind != KindCreditNote {
		t.Errorf("credit-note alias: %q", d2.Kind)
	}
	// Unknown evidence spellings are left alone (never upgraded).
	d3 := ReceiptData{EvidenceSource: "provider-ish-strong"}
	d3.NormalizeTruthfulness()
	if d3.EvidenceSource == oscu.EvidenceProvider {
		t.Error("unknown evidence source silently upgraded to PROVIDER")
	}
}
