package api

import (
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func TestEveryRecipeRouteRefusesABodyMissingARequiredField(t *testing.T) {
	cases := []struct {
		request any
		missing string
	}{
		{gen.HideRecipeRequestObject{Body: &gen.HideRecipeJSONRequestBody{}}, "hidden"},
		{gen.StartRecipeExperimentRequestObject{Body: &gen.StartRecipeExperimentJSONRequestBody{}}, "recipeVersion"},
		{gen.StartRecipeRunRequestObject{Body: &gen.StartRecipeRunJSONRequestBody{}}, "flow"},
		{gen.PostRecipeEventRequestObject{Body: &gen.PostRecipeEventJSONRequestBody{}}, "eventId"},
		{gen.CreateRecipeRequestObject{Body: &gen.CreateRecipeJSONRequestBody{}}, ""},
		{gen.AcceptRecipeRequestObject{Body: &gen.AcceptRecipeJSONRequestBody{}}, ""},
		{gen.ProposeRecipeBlockRequestObject{Body: &gen.ProposeRecipeBlockJSONRequestBody{}}, ""},
		{gen.RollbackRecipeRequestObject{Body: &gen.RollbackRecipeJSONRequestBody{}}, ""},
	}
	for _, c := range cases {
		if got := missingRequired(c.request, []byte(`{}`)); got != c.missing {
			t.Errorf("%T: missing %q, want %q", c.request, got, c.missing)
		}
	}
	if got := missingRequired(cases[0].request, []byte(`{"hidden":false}`)); got != "" {
		t.Fatalf("a required field sent as false read as missing: %q", got)
	}
	if got := missingRequired(cases[3].request, []byte(`{"eventId":"e1"}`)); got != "unitKey" {
		t.Fatalf("%q", got)
	}
}

func TestHideWithNoHiddenFieldIsA400(t *testing.T) {
	g := newRecipeRig()
	g.create(t)
	code, body := serve(t, g.s.deps, http.MethodPost, "/families/shop_orders/recipes/shop-repeat/hide", `{}`)
	details, _ := body["details"].([]any)
	if code != http.StatusBadRequest || len(details) != 1 || details[0].(map[string]any)["field"] != "hidden" {
		t.Fatalf("%d %v", code, body)
	}
	code, body = serve(t, g.s.deps, http.MethodPost, "/families/shop_orders/recipes/shop-repeat/hide", `{"hidden":false}`)
	if code != http.StatusOK || body["hidden"] != false {
		t.Fatalf("%d %v", code, body)
	}
}
