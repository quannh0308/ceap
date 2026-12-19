package analyst

import (
	"strings"
	"testing"
)

const goodReply = `Here are my ideas:
{"hypotheses": [
 {"claim": "After mid-2015, weekday rides in zone 237 fell faster than the city.", "kind": "compare",
  "checks": [{"plan": {"table": "ds_nyc_yellow__cube", "grain": "place_day", "measures": [{"name": "rides", "measure": "rows"}],
   "groups": ["year"], "filters": [{"column": "place", "op": "=", "value": "237"}], "limit": 10}, "expect": "down", "against": "city"}]},
 {"claim": "Zone 237 will be busier next week.", "kind": "forecast",
  "checks": [{"finder": {"finder": "forecast", "dataset": "nyc_yellow", "measure": "rides", "filters": [{"column": "series", "op": "=", "value": "237"}]}, "expect": "up"}]},
 {"claim": "For-hire pickups rose.", "kind": "curated", "checks": [{"curated": "yellow_vs_fhv", "expect": "up"}]}
]}
Thanks.`

func TestParseIdeasReadsTheThreeTypedInputs(t *testing.T) {
	ideas, err := ParseIdeas(goodReply)
	if err != nil {
		t.Fatalf("ParseIdeas: %v", err)
	}
	if len(ideas) != 3 || ideas[0].Checks[0].Plan == nil || ideas[1].Checks[0].Finder == nil || ideas[2].Checks[0].Curated == "" {
		t.Fatalf("want a plan, a finder read and a curated answer, got %+v", ideas)
	}
}

func TestParseIdeasRefusesASchemaBreak(t *testing.T) {
	plan := `"plan": {"table": "t", "measures": [], "limit": 1}`
	finder := `"finder": {"finder": "forecast", "dataset": "d", "measure": "rides"}`
	one := func(kind, check string) string {
		return `{"hypotheses": [{"claim": "c", "kind": "` + kind + `", "checks": [{` + check + `}]}]}`
	}
	cases := map[string]string{
		"no json":         "no ideas",
		"bad json":        "{nope}",
		"no hypotheses":   `{"hypotheses": []}`,
		"unknown field":   `{"hypotheses": [{"claim": "c", "kind": "trend", "verdict": "held", "checks": []}]}`,
		"empty claim":     `{"hypotheses": [{"claim": " ", "kind": "trend", "checks": [{` + plan + `, "expect": "up"}]}]}`,
		"no checks":       `{"hypotheses": [{"claim": "c", "kind": "trend", "checks": []}]}`,
		"bad expect":      one("trend", plan+`, "expect": "sideways"`),
		"unknown kind":    one("vibes", plan+`, "expect": "up"`),
		"plan and finder": one("trend", plan+`, `+finder+`, "expect": "up"`),
		"wrong finder":    one("group", finder+`, "expect": "up"`),
		"against finder":  one("forecast", finder+`, "expect": "up", "against": "city"`),
		"curated plan":    one("curated", plan+`, "expect": "up"`),
		"lone compare":    one("compare", plan+`, "expect": "up"`),
		"finder no data":  one("forecast", `"finder": {"finder": "forecast", "measure": "rides"}, "expect": "up"`),
	}
	many := `{"hypotheses": [` + strings.Repeat(`{"claim": "c", "kind": "trend", "checks": [{`+plan+`, "expect": "up"}]},`, MaxIdeas) +
		`{"claim": "c", "kind": "trend", "checks": [{` + plan + `, "expect": "up"}]}]}`
	cases["thirteen"] = many
	for name, text := range cases {
		if _, err := ParseIdeas(text); err == nil {
			t.Errorf("%s: want a schema error", name)
		}
	}
}
