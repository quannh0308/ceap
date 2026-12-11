//go:build smoke

package smoke

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestAppsCatalogOnTheStage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := newTokenClient(ctx, t)
	list, err := c.ListAppsWithResponse(ctx)
	if err != nil || list.JSON200 == nil {
		t.Fatalf("list apps: %v %s", err, list.Body)
	}
	ids := map[string]bool{}
	for _, a := range list.JSON200.Items {
		ids[a.Id] = true
	}
	for _, id := range []string{"catalog-fill", "review-request", "fraud-check", "data-fix"} {
		if !ids[id] {
			t.Fatalf("app %s missing from %v", id, ids)
		}
	}
	one, err := c.GetAppWithResponse(ctx, "catalog-fill")
	if err != nil || one.JSON200 == nil || one.JSON200.Provides.Templates[0] != "catalog-fill" {
		t.Fatalf("get app: %v %s", err, one.Body)
	}
	missing, err := c.GetAppWithResponse(ctx, "no-such-app")
	if err != nil || missing.StatusCode() != http.StatusNotFound {
		t.Fatalf("get missing app: %v %d", err, missing.StatusCode())
	}
}
