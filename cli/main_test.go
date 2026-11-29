package main

import "testing"

func TestCLISubcommands(t *testing.T) {
	if err := runCalc([]string{"--price", "522", "--tax", "B", "--inclusive"}); err != nil {
		t.Fatalf("runCalc failed: %v", err)
	}
	if err := runSuggest([]string{"exported", "coffee"}); err != nil {
		t.Fatalf("runSuggest failed: %v", err)
	}
	if err := runGuide([]string{"VAT"}); err != nil {
		t.Fatalf("runGuide failed: %v", err)
	}
	if err := runVerify([]string{"--tenant", "cli-test"}); err != nil {
		t.Fatalf("runVerify failed: %v", err)
	}
	if err := runRoutes([]string{"--category", "oscu"}); err != nil {
		t.Fatalf("runRoutes failed: %v", err)
	}
}
