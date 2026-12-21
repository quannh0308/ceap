package playbook

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

var planFields = []string{"Time", "End", "Place", "Type", "Amount", "Distance", "Level", "Source", "Template", "Tenure", "Outcome", "Card"}

var shapes = []string{cube.ShapeTrip, cube.ShapeTransaction, cube.ShapeSnapshot, cube.ShapeLog, cube.ShapeMeasure}

var milestoneDomains = []string{"card_payments", "city_taxi", "mobile_money", "online_shop", "system_logs", "telecom_subscribers", "weather"}

func levers() []string {
	var out []string
	for _, s := range shapes {
		for _, r := range cube.Roles(s, cube.RolesShape) {
			out = append(out, r.Acts...)
		}
	}
	return out
}

func mustDomains(t *testing.T) []Domain {
	t.Helper()
	all, err := Domains()
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestThePlaybookHoldsTheSixDomains(t *testing.T) {
	if got := IDs(); !slices.Equal(got, milestoneDomains) {
		t.Fatalf("domains %v, want %v", got, milestoneDomains)
	}
	if _, ok := Find("city_taxi"); !ok {
		t.Fatal("city_taxi not found")
	}
	if _, ok := Find(Other); ok {
		t.Fatal("other is not a playbook domain")
	}
}

func TestEveryDomainHasItsFields(t *testing.T) {
	all := mustDomains(t)
	for i := range all {
		d := &all[i]
		if d.Title == "" || d.Describe == "" || !slices.Contains(shapes, d.Signals.Shape) || len(d.Signals.Fields) == 0 {
			t.Errorf("%s: title, describe, shape and fields are required", d.ID)
		}
		for _, f := range d.Signals.Fields {
			if !slices.Contains(planFields, f) {
				t.Errorf("%s: signal %q is not a cube plan field", d.ID, f)
			}
		}
		if len(d.Practices) < 2 {
			t.Errorf("%s: %d practices, want at least 2", d.ID, len(d.Practices))
		}
	}
}

func TestEveryPriceSetterIsNamed(t *testing.T) {
	all := mustDomains(t)
	for i := range all {
		for _, p := range all[i].PriceSetters {
			if p.Place == "" || p.Who == "" || p.Name == "" {
				t.Errorf("%s: a price setter needs a place, who and name", all[i].ID)
			}
		}
	}
}

func TestEveryPracticeHasItsFieldsAndSharedIDs(t *testing.T) {
	seen := map[string]bool{}
	all := mustDomains(t)
	for i := range all {
		for j := range all[i].Practices {
			p := &all[i].Practices[j]
			key := all[i].ID + "/" + p.ID
			if seen[key] || p.ID == "" || p.Title == "" || p.Says == "" || len(p.Sources) == 0 {
				t.Errorf("%s: id, title, says and a source are required, once each", key)
			}
			seen[key] = true
			checkIDs(t, key, p)
			checkChecks(t, key, p.Checks)
		}
	}
}

func checkIDs(t *testing.T, key string, p *Practice) {
	t.Helper()
	if !slices.Contains(levers(), p.Lever) {
		t.Errorf("%s: lever %q is not a shared lever id", key, p.Lever)
	}
	if !slices.Contains(program.ActionKinds, p.Action) {
		t.Errorf("%s: action %q is not a program kind", key, p.Action)
	}
	if p.Mode != "" && (p.Action != "ask" || !slices.Contains(program.AskModes, p.Mode)) {
		t.Errorf("%s: mode %q is not an ask mode", key, p.Mode)
	}
}

func checkChecks(t *testing.T, key string, checks []Check) {
	t.Helper()
	if len(checks) > MaxChecks {
		t.Errorf("%s: %d checks, at most %d", key, len(checks), MaxChecks)
	}
	for _, c := range checks {
		if c.ID == "" || c.Rule == "" || (c.Plan == nil) == (c.Question == "") {
			t.Errorf("%s/%s: an id, a rule and one of plan or question are required", key, c.ID)
		}
		if c.Plan != nil {
			checkPlan(t, key+"/"+c.ID, c.Plan)
		}
	}
}

func checkPlan(t *testing.T, key string, p *askceap.Plan) {
	t.Helper()
	if p.Table != "" || p.Limit <= 0 || len(p.Measures) == 0 {
		t.Errorf("%s: code sets the table; a plan needs a limit and measures", key)
	}
	for _, m := range p.Measures {
		if id, ok := strings.CutPrefix(m.Measure, askceap.DerivedPrefix); ok && !slices.Contains(askceap.DerivedIDs(), id) {
			t.Errorf("%s: derived measure %q is not in the closed list", key, id)
		}
		if m.Name == "" {
			t.Errorf("%s: a measure needs a name", key)
		}
	}
}

func TestEverySourceIsAPublicPageWithAQuote(t *testing.T) {
	all := mustDomains(t)
	for i := range all {
		d := &all[i]
		for _, s := range d.AllSources() {
			if !strings.HasPrefix(s.URL, "https://") || s.Quote == "" || len(strings.Fields(s.Quote)) > 30 {
				t.Errorf("%s: %q needs an https url and a quote of at most 30 words", d.ID, s.URL)
			}
		}
	}
}

func TestTheNYCTaxiFareIsSetByTheCommission(t *testing.T) {
	d, _ := Find("city_taxi")
	p, ok := d.PriceSetterFor("new york")
	if !ok || p.Name != "NYC Taxi and Limousine Commission" {
		t.Fatalf("price setter %+v %v", p, ok)
	}
	if _, ok := d.PriceSetterFor(""); ok {
		t.Fatal("no place names no setter")
	}
}

func TestACheckMatchesItsQuestion(t *testing.T) {
	c := Check{Question: "change_fare_per_mile_*"}
	if !c.Matches("change_fare_per_mile_2012-09") || c.Matches("change_extra_2012-09") {
		t.Fatal("prefix match")
	}
	exact := Check{Question: "hour_speed"}
	if !exact.Matches("hour_speed") || exact.Matches("hour_speed_2") || (Check{Question: "*"}).Matches("x") {
		t.Fatal("exact match")
	}
}

func TestABadFileIsRefused(t *testing.T) {
	for name, body := range map[string]string{
		"wrong.yaml": "domain: city_taxi\n",
		"x.yaml":     "domain: x\nunknown: 1\n",
		"y.yaml":     "domain: [",
	} {
		if _, err := readAll(fstest.MapFS{name: {Data: []byte(body)}}); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
