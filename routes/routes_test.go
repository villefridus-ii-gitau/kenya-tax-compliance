package routes

import "testing"

func TestRoutesAndSuggestions(t *testing.T) {
	if len(AllRoutes()) < 25 {
		t.Fatal("expected full route registry")
	}
	if oscuRoutes, err := ResolveCategory("oscu"); err != nil || len(oscuRoutes) < 10 {
		t.Fatalf("expected oscu routes, got %d, err=%v", len(oscuRoutes), err)
	}
	if _, err := ResolveCategory("bogus"); err == nil {
		t.Fatal("expected error for unknown category")
	}
	sugs := SuggestRoute("/v1/invoics")
	if len(sugs) == 0 {
		t.Fatal("expected route suggestions")
	}
	if err := ValidatePrefix("/api/tax"); err != nil {
		t.Fatal(err)
	}
	if err := ValidatePrefix("no-leading-slash"); err == nil {
		t.Fatal("expected error for missing leading slash")
	}
}
