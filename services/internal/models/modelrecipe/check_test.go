package modelrecipe

import (
	"encoding/json"
	"strings"
	"testing"
)

func nycFacts() Facts {
	return Facts{Units: map[string][]string{UnitZoneHour: {"place", "day", "hour"}},
		Columns: map[string][]string{"nyc_yellow": {"place", "day", "hour", "rides", "speed", "fare_amount"}}}
}

func retailFacts() Facts {
	return Facts{Units: map[string][]string{UnitCustomer: {"customerid"}, UnitOrder: {"invoiceno"}},
		Columns: map[string][]string{"online_retail_full": {"customerid", "invoiceno", "quantity", "country", "unitprice"}}, Leakage: []string{"refund"}}
}

func problemsOf(r Recipe, f Facts) string {
	var parts []string
	for _, p := range Check(r, f) {
		parts = append(parts, p.String())
	}
	return strings.Join(parts, "; ")
}

func TestTheProofRecipesPassEverySaveRule(t *testing.T) {
	if p := problemsOf(loadRecipe(t, "nyc-yellow-busy-zone-hours"), nycFacts()); p != "" {
		t.Fatalf("nyc: %s", p)
	}
	if p := problemsOf(loadRecipe(t, "retail-repeat-buyers"), retailFacts()); p != "" {
		t.Fatalf("retail: %s", p)
	}
}

func setBlock(r Recipe, name string, settings string) Recipe {
	blocks := map[string]Block{}
	for k, v := range r.Blocks {
		blocks[k] = v
	}
	b := blocks[name]
	if b.Source == "" {
		b = Block{Source: SourceDefault, Version: 1}
	}
	b.Settings = json.RawMessage(settings)
	blocks[name] = b
	r.Blocks = blocks
	return r
}

func TestSaveRulesNameTheFieldAndTheReason(t *testing.T) {
	nyc := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	retail := loadRecipe(t, "retail-repeat-buyers")
	cases := []struct {
		name string
		r    Recipe
		f    Facts
		want string
	}{
		{"rider unit", func() Recipe { r := nyc; r.Unit.Kind = UnitCustomer; return r }(), nycFacts(), "This data has no customer key"},
		{"unknown unit", func() Recipe { r := nyc; r.Unit.Kind = "rider"; return r }(), nycFacts(), "unit.kind: must be one of"},
		{"purpose", func() Recipe { r := nyc; r.Purpose = "predict"; return r }(), nycFacts(), "purpose: must be one of"},
		{"schema", func() Recipe { r := nyc; r.Schema = 2; return r }(), nycFacts(), "schema: must be 1"},
		{"id", func() Recipe { r := nyc; r.RecipeID = "X"; return r }(), nycFacts(), "recipeId"},
		{"table", func() Recipe { r := nyc; r.Table = "other"; return r }(), nycFacts(), "table other is not in the family"},
		{"peak needs both measures", setBlock(nyc, BlockTarget, `{"measures":["rides"]}`), nycFacts(), "the peak rule needs"},
		{"peak waits for a person", func() Recipe { r := nyc; r.Approve = ApproveAcceptedVersion; return r }(), nycFacts(), "a peak push waits"},
		{"approve", func() Recipe { r := nyc; r.Approve = "never"; return r }(), nycFacts(), "approve: must be"},
		{"zone handoff", setBlock(nyc, BlockSend, `{"kind":"handoff"}`), nycFacts(), "zone-hours go to the owner's route"},
		{"send kind", setBlock(nyc, BlockSend, `{"kind":"sms"}`), nycFacts(), "must be route, handoff or list_only"},
		{"fee words", setBlock(nyc, BlockSend, `{"kind":"route","text":"Surge fares now"}`), nycFacts(), "fee policy"},
		{"pairs", func() Recipe { r := nyc; r.Arms.Holdout = 0.2; return r }(), nycFacts(), "matched pairs"},
		{"salted range", func() Recipe { r := retail; r.Arms.Holdout = 0.9; return r }(), retailFacts(), "from 0.05 to 0.5"},
		{"salted kind", func() Recipe { r := retail; r.Arms.Kind = ArmsPairs; return r }(), retailFacts(), "salted arms"},
		{"program arms", func() Recipe { r := retail; r.Arms = Arms{Kind: ArmsProgram}; return r }(), retailFacts(), "name the program"},
		{"n cap", setBlock(retail, BlockSelect, `{"rule":"top_n","n":100001}`), retailFacts(), "at most 100000"},
		{"segment rule", setBlock(retail, BlockSelect, `{"rule":"segment_in"}`), retailFacts(), "named segments"},
		{"program rule", setBlock(retail, BlockSelect, `{"rule":"program"}`), retailFacts(), "migrated program"},
		{"select rule", setBlock(retail, BlockSelect, `{"rule":"best"}`), retailFacts(), "must be one of top_n"},
		{"schedule", setBlock(retail, BlockTrain, `{"schedule":"hourly"}`), retailFacts(), "blocks.train.settings.schedule"},
		{"free sql", setBlock(retail, BlockFilter, `{"rules":[{"name":"uk","rule":"country = 'UK'; DROP TABLE x"}]}`), retailFacts(), "rule uk"},
		{"leakage", setBlock(retail, BlockFeatures, `{"numbers":["refund"]}`), retailFacts(), "leakage column refund"},
		{"unknown setting", setBlock(retail, BlockSelect, `{"rule":"top_n","sql":"x"}`), retailFacts(), "blocks.select.settings"},
		{"unknown block", setBlock(retail, "cleanup", `{}`), retailFacts(), "blocks.cleanup: is not a block"},
		{"rate limit", func() Recipe { r := retail; r.RateLimit = RateLimit{}; return r }(), retailFacts(), "rateLimit"},
		{"remedy", func() Recipe { r := retail; r.Remedy = "sometimes"; return r }(), retailFacts(), "remedy"},
	}
	for _, c := range cases {
		if got := problemsOf(c.r, c.f); !strings.Contains(got, c.want) {
			t.Errorf("%s: problems %q do not contain %q", c.name, got, c.want)
		}
	}
}

func withBlock(r Recipe, name string, b Block) Recipe {
	blocks := map[string]Block{}
	for k, v := range r.Blocks {
		blocks[k] = v
	}
	blocks[name] = b
	r.Blocks = blocks
	return r
}

func TestSourceRules(t *testing.T) {
	nyc := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	retail := loadRecipe(t, "retail-repeat-buyers")
	app := &AppRef{App: "my-select", SHA256: strings.Repeat("a", 64)}
	cases := []struct {
		name string
		r    Recipe
		f    Facts
		want string
	}{
		{"judge is CEAP's", withBlock(retail, BlockJudge, Block{Source: SourcePrompt, Version: 1}), retailFacts(), "runs CEAP's own code only"},
		{"arm is CEAP's", withBlock(retail, BlockArm, Block{Source: SourceCode, Version: 1, App: app}), retailFacts(), "runs CEAP's own code only"},
		{"forecast data", withBlock(nyc, BlockFeatures, Block{Source: SourceCode, Version: 1, App: app}), nycFacts(), "a forecast takes CEAP's settings"},
		{"code needs app", withBlock(retail, BlockSelect, Block{Source: SourceCode, Version: 1}), retailFacts(), "names its app"},
		{"person code send", withBlock(retail, BlockSend, Block{Source: SourceCode, Version: 1, App: app}), retailFacts(), "takes no code send"},
		{"filter takes no code", withBlock(retail, BlockFilter, Block{Source: SourceCode, Version: 1, App: app}), retailFacts(), "takes no code"},
		{"source", withBlock(retail, BlockFilter, Block{Source: "ai", Version: 1}), retailFacts(), "must be default, prompt or code"},
		{"app on default", withBlock(retail, BlockFilter, Block{Source: SourceDefault, Version: 1, App: app}), retailFacts(), "only a code block"},
		{"version", withBlock(retail, BlockFilter, Block{Source: SourceDefault}), retailFacts(), "must be 1 or more"},
	}
	for _, c := range cases {
		if got := problemsOf(c.r, c.f); !strings.Contains(got, c.want) {
			t.Errorf("%s: problems %q do not contain %q", c.name, got, c.want)
		}
	}
	prog := retail
	prog.Arms = Arms{Kind: ArmsProgram, Holdout: 0.1, Program: "p"}
	if got := problemsOf(withBlock(prog, BlockScore, Block{Source: SourceCode, Version: 1, App: app}), retailFacts()); !strings.Contains(got, "worked out") {
		t.Errorf("program code score: %s", got)
	}
	zoneSend := withBlock(nyc, BlockSend, Block{Source: SourceCode, Version: 1, App: app})
	if got := problemsOf(zoneSend, nycFacts()); got != "" {
		t.Errorf("a zone-hour code send is allowed: %s", got)
	}
	fee := setBlock(nyc, BlockSend, `{"kind":"route","text":"fares"}`)
	if got := problemsOf(fee, Facts{Units: nycFacts().Units, FeePolicy: true}); got != "" {
		t.Errorf("a fee policy allows fee words: %s", got)
	}
}

func TestParseRefusesUnknownFieldsAndTwoObjects(t *testing.T) {
	if _, err := Parse([]byte(`{"schema":1,"extra":true}`)); err == nil {
		t.Fatal("unknown field saved")
	}
	if _, err := Parse([]byte(`{"schema":1} {"schema":1}`)); err == nil {
		t.Fatal("two objects saved")
	}
}
