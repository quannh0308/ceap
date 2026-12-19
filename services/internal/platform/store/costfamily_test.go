package store

import (
	"context"
	"testing"
)

func TestAContextCarriesTheFamilyItWorksFor(t *testing.T) {
	if FamilyOf(context.Background()) != "" || FamilyOf(WithFamily(context.Background(), "")) != "" {
		t.Fatal("a context with no family names one")
	}
	if got := FamilyOf(WithFamily(context.Background(), "nyc_yellow")); got != "nyc_yellow" {
		t.Fatalf("family %q", got)
	}
}
