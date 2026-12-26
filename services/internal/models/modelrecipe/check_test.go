package modelrecipe

import (
	"encoding/json"
	"fmt"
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

func setBlock(r Recipe, name, settings string) Recipe {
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

type ruleCase struct {
	name string
	r    Recipe
	f    Facts
	want string
}

func runRuleCases(t *testing.T, cases []ruleCase) {
	t.Helper()
	for i := range cases {
		c := &cases[i]
		if got := problemsOf(c.r, c.f); !strings.Contains(got, c.want) {
			t.Errorf("%s: problems %q do not contain %q", c.name, got, c.want)
		}
	}
}

func TestSaveRulesNameTheFieldAndTheReason(t *testing.T) {
	runRuleCases(t, saveRuleCases(t))
}

func saveRuleCases(t *testing.T) []ruleCase {
	nyc := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	retail := loadRecipe(t, "retail-repeat-buyers")
	return []ruleCase{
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

func TestARowListThatNamesPeopleTakesNoCodeSendOnSave(t *testing.T) {
	r := withBlock(loadRecipe(t, "retail-repeat-buyers"), BlockSend, Block{Source: SourceCode, Version: 1, App: &AppRef{App: "my-send", SHA256: strings.Repeat("a", 64)}})
	r.Unit.Kind = UnitRow
	if got := fmt.Sprint(Check(r, retailFacts())); !strings.Contains(got, "takes no code send") {
		t.Errorf("a row recipe with a code send saved: %s", got)
	}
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

func TestNewSaveRules(t *testing.T) {
	nyc := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	retail := loadRecipe(t, "retail-repeat-buyers")
	slow := setBlock(setBlock(setBlock(nyc, BlockSelect, `{"rule":"bottom_n_per_group","n":10,"group":"day"}`), BlockTarget, `{"measures":["speed","rides"]}`),
		BlockFilter, `{"rules":[{"name":"busy","rule":"rides >= 50"}]}`)
	slow.Approve = ApproveAcceptedVersion
	if p := problemsOf(slow, nycFacts()); p != "" {
		t.Fatalf("proof 2: %s", p)
	}
	cases := []struct {
		name string
		r    Recipe
		f    Facts
		want string
	}{
		{"zone group", setBlock(slow, BlockSelect, `{"rule":"bottom_n_per_group","n":10,"group":"week"}`), nycFacts(), "day or hour"},
		{"person group", setBlock(retail, BlockSelect, `{"rule":"top_n_per_group","n":10,"group":"planet"}`), retailFacts(), "must be a column"},
		{"undeclared measure", setBlock(slow, BlockFilter, `{"rules":[{"name":"fare","rule":"fare_amount > 5"}]}`), nycFacts(), "rule fare"},
		{"no measures", setBlock(nyc, BlockTarget, `{"horizonDays":14}`), nycFacts(), "names its measures"},
		{"label shape", setBlock(retail, BlockTarget, `{"label":"churn"}`), retailFacts(), "fits neither shape"},
		{"custom label", setBlock(retail, BlockTarget, `{"label":"custom","table":"online_retail_full"}`), retailFacts(), "needs a condition"},
		{"custom grammar", setBlock(retail, BlockTarget, `{"label":"custom","table":"online_retail_full","condition":"x; drop","horizonDays":3}`), retailFacts(), "settings.condition"},
		{"pick", setBlock(nyc, BlockScore, `{"pick":"latest_order"}`), nycFacts(), "latest_order is the only pick"},
	}
	for _, c := range cases {
		if got := problemsOf(c.r, c.f); !strings.Contains(got, c.want) {
			t.Errorf("%s: problems %q do not contain %q", c.name, got, c.want)
		}
	}
	first := retail
	first.Approve = ApproveFirstRun
	if p := problemsOf(first, retailFacts()); p != "" {
		t.Fatalf("first_run: %s", p)
	}
	if CompileProgram(first).Approve != "first_run" {
		t.Fatal("first_run does not reach the program")
	}
}

func finderRecipe(purpose string) Recipe {
	return Recipe{Schema: Schema, RecipeID: "changes-olist-order-items", Title: "The changes finder", Family: "olist_order_items", Table: "olist_order_items",
		Purpose: purpose, Unit: Unit{Kind: UnitDataset, Key: []string{}}, Approve: ApproveAcceptedVersion, RateLimit: RateLimit{PerSecond: 5, Burst: 10},
		Arms: Arms{Kind: ArmsSalted, Holdout: 0.1}, Blocks: map[string]Block{
			BlockData:  defaultBlock(DataSettings{Table: "olist_order_items"}),
			BlockTrain: defaultBlock(TrainSettings{Schedule: ScheduleOnNewVersion, Model: "changes@olist_order_items"}),
			BlockSend:  defaultBlock(SendSettings{Kind: SendListOnly})}}
}

func TestAFinderWithNoSelectPassesAndAWholeDatasetUnitIsForFindersOnly(t *testing.T) {
	for _, p := range []string{PurposeAnomaly, PurposeChanges} {
		if got := problemsOf(finderRecipe(p), Facts{}); got != "" {
			t.Fatalf("%s: %s", p, got)
		}
	}
	picks := setBlock(finderRecipe(PurposeAnomaly), BlockSelect, `{"rule":"top_n","n":5}`)
	if got := problemsOf(picks, Facts{}); !strings.Contains(got, "picks nothing") {
		t.Fatalf("select on a finder: %q", got)
	}
	if got := problemsOf(finderRecipe(PurposeClassify), Facts{}); !strings.Contains(got, "for the anomaly and changes finders only") {
		t.Fatalf("dataset unit on a model: %q", got)
	}
	if got := problemsOf(finderRecipe("guess"), Facts{}); !strings.Contains(got, "anomaly, changes") {
		t.Fatalf("purpose list: %q", got)
	}
}

func TestAFinderPageSaysNoHoldoutAndTaxiTimesReadAsTrips(t *testing.T) {
	for _, s := range Words(finderRecipe(PurposeChanges)) {
		if strings.Contains(s.Sentence, "holds out") || strings.Contains(s.Sentence, "one row per") {
			t.Fatalf("%s: %q", s.Block, s.Sentence)
		}
	}
	if !strings.Contains(dataWords(finderRecipe(PurposeChanges)), "the whole of olist_order_items") {
		t.Fatal(dataWords(finderRecipe(PurposeChanges)))
	}
	for _, key := range [][]string{{"tpep_pickup_datetime"}, {"lpep_dropoff_datetime"}} {
		if got := unitOf(key); got != UnitTrip {
			t.Errorf("%v: %s", key, got)
		}
	}
	if unitOf([]string{"customer_id"}) != UnitCustomer {
		t.Error("a customer key")
	}
}
