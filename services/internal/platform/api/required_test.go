package api

import (
	"encoding/json"
	"net/http"
	"strings"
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

// TestARunThatCannotStartIsRefusedBeforeItStarts: a missing recipe version or an unknown flow is a 400 with a plain
// reason, and nothing starts.
func TestARunThatCannotStartIsRefusedBeforeItStarts(t *testing.T) {
	g := newRecipeRig()
	g.create(t)
	for body, want := range map[string]string{
		`{"flow":"train","recipeVersion":99}`:     "recipe shop-repeat has no version 99",
		`{"flow":"nosuchflow","recipeVersion":1}`: `is not one of the values this field takes`,
	} {
		code, out := serve(t, g.s.deps, http.MethodPost, "/families/shop_orders/recipes/shop-repeat/runs", body)
		raw, _ := json.Marshal(out)
		if code != http.StatusBadRequest || !strings.Contains(string(raw), want) {
			t.Errorf("%s: %d %s", body, code, raw)
		}
	}
	for _, path := range []string{"accept", "rollback", "experiments"} {
		code, out := serve(t, g.s.deps, http.MethodPost, "/families/shop_orders/recipes/shop-repeat/"+path, `{"recipeVersion":99}`)
		raw, _ := json.Marshal(out)
		if code != http.StatusBadRequest || !strings.Contains(string(raw), "has no version 99") {
			t.Errorf("%s: %d %s", path, code, raw)
		}
	}
	if len(g.flows.started) != 0 {
		t.Fatalf("a refused run started: %+v", g.flows.started)
	}
}
