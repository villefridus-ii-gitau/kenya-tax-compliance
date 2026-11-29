package verify

import (
	"context"
	"testing"
)

func TestVerificationRunner(t *testing.T) {
	rep := NewRunner(Options{TenantID: "test-verify"}).Run(context.Background())
	if !rep.Passed || rep.FailedCnt != 0 {
		t.Fatalf("verification failed:\n%s", rep.FormatText())
	}
}
