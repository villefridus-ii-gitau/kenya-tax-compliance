package main

import (
	"strings"
	"testing"
)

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

func TestCLIMisuseErrorsAreHelpful(t *testing.T) {
	if err := runCalc([]string{"--prce", "522"}); err == nil || !strings.Contains(err.Error(), "did you mean \"price\"") {
		t.Errorf("misspelled flag: %v", err)
	}
	if err := runCalc([]string{"522"}); err == nil || !strings.Contains(err.Error(), "unexpected argument") {
		t.Errorf("positional price: %v", err)
	}
	if err := runCalc([]string{"--price", "522", "--qty", "0"}); err == nil || !strings.Contains(err.Error(), "qty") {
		t.Errorf("zero qty: %v", err)
	}
	if err := runGuide([]string{"VAT", "WHT"}); err == nil {
		t.Error("extra guide arg accepted")
	}
	if err := runVerify([]string{"--tenant", "x", "positional"}); err == nil {
		t.Error("verify positional arg accepted")
	}
}
