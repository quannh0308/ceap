package api

import (
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
)

var (
	recipePathLine = regexp.MustCompile(`(?m)^ {2}(/families/\{id\}/recipes/\{rid\}[^:]*):\s*$`)
	methodLine     = regexp.MustCompile(`(?m)^ {4}(get|post|put|patch|delete):`)
	pathParam      = regexp.MustCompile(`\{(\w+)\}`)
)

var paramValues = map[string]string{"runId": "r-01TEST", "block": "data", "version": "1", "date": "2026-12-26"}

// recipeRoutes is every method and path under /families/{id}/recipes/{rid} the API contract names.
func recipeRoutes(t *testing.T) [][2]string {
	t.Helper()
	raw, err := os.ReadFile("../../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	spec := string(raw)
	var out [][2]string
	locs := recipePathLine.FindAllStringSubmatchIndex(spec, -1)
	for i, l := range locs {
		end := len(spec)
		if next := regexp.MustCompile(`(?m)^ {2}/`).FindStringIndex(spec[l[1]:]); next != nil {
			end = l[1] + next[0]
		}
		_ = i
		for _, m := range methodLine.FindAllStringSubmatch(spec[l[1]:end], -1) {
			out = append(out, [2]string{strings.ToUpper(m[1]), spec[l[2]:l[3]]})
		}
	}
	return out
}

func TestEveryRecipeRouteAnswersOnlyInTheRecipesFamily(t *testing.T) {
	g := newRecipeRig()
	if saved := g.save(t, repeatRecipe()); !saved.Saved {
		t.Fatalf("not saved: %+v", saved.Problems)
	}
	routes := recipeRoutes(t)
	if len(routes) < 10 {
		t.Fatalf("found only %d recipe routes in the contract", len(routes))
	}
	for _, rt := range routes {
		path := pathParam.ReplaceAllStringFunc(rt[1], func(p string) string {
			switch name := p[1 : len(p)-1]; name {
			case "id":
				return "other_family"
			case "rid":
				return "shop-repeat"
			default:
				return paramValues[name]
			}
		})
		code, body := serve(t, g.s.deps, rt[0], path, "{}")
		if code != http.StatusNotFound {
			t.Errorf("%s %s answered %d outside the recipe's family: %v", rt[0], path, code, body)
		}
	}
	if code, _ := serve(t, g.s.deps, http.MethodGet, "/families/shop_orders/recipes/shop-repeat", ""); code != http.StatusOK {
		t.Errorf("the recipe's own family answered %d", code)
	}
}
