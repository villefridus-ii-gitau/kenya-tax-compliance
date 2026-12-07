package verify

import (
	"context"
	"strings"
	"testing"

	"github.com/villefridus-ii-gitau/kenya-tax-compliance/taxhub"
)

func TestRunnerNilMisuse(t *testing.T) {
	var nilRunner *Runner
	rep := nilRunner.Run(nil) // nil runner + nil context: full local run
	if rep == nil || !rep.Passed {
		t.Fatalf("nil runner should still verify locally: %+v", rep)
	}
	var nilReport *VerificationReport
	if s := nilReport.FormatText(); !strings.Contains(s, "nil") {
		t.Errorf("nil report FormatText: %q", s)
	}
	half := NewRunner(Options{Hub: &taxhub.TaxHub{}})
	rep = half.Run(context.Background())
	if rep.Passed || len(rep.Checks) == 0 || rep.Checks[0].Name != "init_hub" {
		t.Fatalf("half-wired hub should fail init check, not panic: %+v", rep)
	}
}
