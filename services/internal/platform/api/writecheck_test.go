package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnOwnerActionThatFailsIsAQualityIssueUntilAPressWorks(t *testing.T) {
	g := newRecipeRig()
	fail := true
	handler := g.s.checkWrites(func(context.Context, http.ResponseWriter, *http.Request, any) (any, error) {
		if fail {
			return nil, errors.New("DynamoDB: reserved keyword: hidden")
		}
		return "ok", nil
	}, "hideRecipe")
	press := func() {
		r := httptest.NewRequest(http.MethodPost, "/families/shop_orders/recipes/shop-repeat/hide", http.NoBody)
		_, _ = handler(context.Background(), httptest.NewRecorder(), r, nil)
	}
	press()
	checks, err := g.store.PageChecks(context.Background(), "shop_orders")
	if err != nil || len(checks) != 1 {
		t.Fatalf("%v %+v", err, checks)
	}
	issue := checkIssue("shop_orders", checks[0])
	if *issue.Severity != "high" || !strings.Contains(issue.Label, `"hide recipe" does not work`) || !strings.Contains(issue.Label, "(500)") {
		t.Fatalf("%+v", issue)
	}
	fail = false
	press()
	if checks, _ := g.store.PageChecks(context.Background(), "shop_orders"); len(checks) > 0 && len(checks[0].Hits) != 0 {
		t.Fatalf("a press that worked left %+v", checks)
	}
}
