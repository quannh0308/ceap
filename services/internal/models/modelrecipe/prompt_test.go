package modelrecipe

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/ingest/personal"
)

type scripted struct {
	replies []string
	users   []string
}

func (s *scripted) Converse(_ context.Context, _, user string) (text string, costUSD float64, err error) {
	s.users = append(s.users, user)
	if len(s.replies) == 0 {
		return "", 0, errors.New("no reply left")
	}
	out := s.replies[0]
	s.replies = s.replies[1:]
	return out, 0.01, nil
}

func nycScope() PromptScope {
	return PromptScope{Family: "nyc_yellow", Main: "nyc_yellow", Facts: nycFacts(),
		Tables: []PromptTable{{Name: "nyc_yellow", Time: "pickup", Columns: []PromptColumn{{Name: "place"}, {Name: "rides"}}}}}
}

func retailScope() PromptScope {
	return PromptScope{Family: "online_retail_full", Main: "online_retail_full", Facts: retailFacts(), Existing: []string{"buyers-who-order-again"},
		Tables: []PromptTable{{Name: "online_retail_full", Time: "invoicedate"}}}
}

func savable(t *testing.T, f Filled, s PromptScope) {
	t.Helper()
	if p := slices.Concat(Check(f.Recipe, s.Facts), promptProblems(f.Recipe)); len(p) > 0 {
		t.Fatalf("a prompt recipe breaks a save rule: %v", p)
	}
}

func TestPromptsThatCannotBeARecipeAreRefusedBeforeAnyModelCall(t *testing.T) {
	for _, p := range []string{"", "   ", "?? !!", "a b", "```python\nimport os\n```", "def pick(rows): return rows[:10]",
		"select zone, count(*) from trips group by zone", "keep riders; drop table trips", "send a 2 dollar fee to busy zones",
		"tell riders the surge price", "charge more at rush hour"} {
		m := &scripted{}
		if _, err := FillRecipe(context.Background(), m, nycScope(), p); !errors.Is(err, ErrCannot) || len(m.users) != 0 {
			t.Errorf("%q: %v after %d calls", p, err, len(m.users))
		}
	}
	withFee := nycScope()
	withFee.Facts.FeePolicy = true
	if PromptRefusal("tell riders the peak fee", withFee.Facts) != nil {
		t.Fatal("a fee word with a fee policy was refused")
	}
}

func TestRidersBecomeZoneHoursSentToTheOwnersRoute(t *testing.T) {
	m := &scripted{replies: []string{`{"kind":"recipe","title":"Text riders before rush hour","purpose":"forecast","unit":"customer",
		"blocks":{"target":{"measures":["rides","speed","riders"],"horizonDays":14},"select":{"rule":"peak"},
		"send":{"kind":"handoff","route":"sms","leadMinutes":45,"text":"Busy soon near you"},
		"data":{"zoneShare":0.95,"population":"rides > 3"},"score":{"schedule":"daily 06:00","serving":"x"}},"notFilled":["the send time"]}`}}
	f, err := FillRecipe(context.Background(), m, nycScope(), "Text riders before rush hour")
	if err != nil {
		t.Fatal(err)
	}
	savable(t, f, nycScope())
	r := f.Recipe
	send, _ := Settings[SendSettings](r.Block(BlockSend))
	target, _ := Settings[TargetSettings](r.Block(BlockTarget))
	switch {
	case r.Unit.Kind != UnitZoneHour || r.Arms.Kind != ArmsPairs || r.Approve != ApproveEveryRun:
		t.Fatalf("%+v", r)
	case send.Kind != SendRoute || send.Route != "":
		t.Fatalf("send %+v", send)
	case !slices.Equal(target.Measures, []string{"rides", "speed"}):
		t.Fatalf("measures %v", target.Measures)
	case len(f.Notes) != 2 || !strings.Contains(f.Notes[0], "no rider id") || !strings.Contains(f.Notes[0], "zone-hours") || !strings.Contains(f.Notes[1], "Busy soon near you"):
		t.Fatalf("notes %v", f.Notes)
	case !slices.Contains(f.NotFilled, "the send time") || !slices.Contains(f.NotFilled, "which of your routes it sends to"):
		t.Fatalf("not filled %v", f.NotFilled)
	case r.Block(BlockScore).Source != SourceDefault || r.Block(BlockData).Source != SourcePrompt:
		t.Fatalf("sources %+v", r.Blocks)
	}
	if d, _ := Settings[DataSettings](r.Block(BlockData)); d.Population != "" {
		t.Fatal("a forecast took a population rule from a prompt")
	}
}

func TestAPromptNeverBringsSQLLeakageOrUnknownColumns(t *testing.T) {
	m := &scripted{replies: []string{`{"kind":"recipe","title":"Buyers who order again","table":"nope","purpose":"classify","unit":"customer","holdout":0.9,
		"blocks":{"features":{"numbers":["quantity","refund","ghost"],"sql":"select * from x"},"target":{"label":"repurchase","horizonDays":90,"planOutcome":{"name":"x"}},
		"select":{"rule":"top_n","n":500,"choose":"x"},"send":{"kind":"list_only","actions":[{"tool":"x"}]}}}`}}
	s := retailScope()
	f, err := FillRecipe(context.Background(), m, s, "Buyers who will order again in 90 days")
	if err != nil {
		t.Fatal(err)
	}
	savable(t, f, s)
	feat, _ := Settings[FeatureSettings](f.Recipe.Block(BlockFeatures))
	data, _ := Settings[DataSettings](f.Recipe.Block(BlockData))
	switch {
	case f.Recipe.RecipeID != "buyers-who-order-again-2" || f.Recipe.Table != "online_retail_full":
		t.Fatalf("%s %s", f.Recipe.RecipeID, f.Recipe.Table)
	case !slices.Equal(feat.Numbers, []string{"quantity"}) || feat.SQL != "":
		t.Fatalf("%+v", feat)
	case f.Recipe.Arms.Holdout != promptHoldout || !slices.Equal(data.Key, []string{"customerid"}) || data.Time != "invoicedate":
		t.Fatalf("%+v %+v", f.Recipe.Arms, data)
	}
	words := strings.Join(f.NotFilled, "|")
	for _, want := range []string{"never becomes SQL", "refund, because it gives the answer away", "ghost", "planOutcome", "choose", "actions"} {
		if !strings.Contains(words, want) {
			t.Errorf("not filled misses %q: %s", want, words)
		}
	}
}

func TestOneRetryThenARefusalWithTheReason(t *testing.T) {
	good := `{"kind":"recipe","title":"Top buyers","purpose":"rank","unit":"customer","blocks":{"select":{"rule":"top_n","n":100}}}`
	m := &scripted{replies: []string{"I think", good}}
	f, err := FillRecipe(context.Background(), m, retailScope(), "rank my best buyers")
	if err != nil || f.Calls != 2 || f.CostUSD != 0.02 || !strings.Contains(m.users[1], "refused") {
		t.Fatalf("%+v %v", f, err)
	}
	bad := `{"kind":"recipe","title":"x","purpose":"classify","unit":"customer","blocks":{"data":{"population":"ghost = 1"}},"target":{"label":"column","condition":"quantity > 5"}}`
	m = &scripted{replies: []string{bad, bad, good}}
	_, err = FillRecipe(context.Background(), m, retailScope(), "buyers with big orders")
	if !errors.Is(err, ErrCannot) || len(m.users) != 2 || !strings.Contains(err.Error(), "population") {
		t.Fatalf("%v after %d", err, len(m.users))
	}
	m = &scripted{replies: []string{`{"kind":"cannot","reason":"no prediction is asked"}`}}
	if _, err = FillRecipe(context.Background(), m, retailScope(), "what is the weather"); !errors.Is(err, ErrCannot) || !strings.Contains(err.Error(), "no prediction") {
		t.Fatal(err)
	}
	if _, err = FillRecipe(context.Background(), &scripted{replies: []string{`{"kind":"recipe","purpose":"forecast","unit":"customer"}`}}, retailScope(), "forecast sales"); !errors.Is(err, ErrCannot) {
		t.Fatalf("a forecast on data with no zone-hours: %v", err)
	}
}

func TestABlockPromptChangesOnlyThatBlock(t *testing.T) {
	base := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	m := &scripted{replies: []string{`{"kind":"block","settings":{"lags":{"1-7":[7,14]},"holidays":false,"sql":"x","numbers":["fare_amount"]}}`}}
	f, err := FillBlock(context.Background(), m, nycScope(), base, BlockFeatures, "use only the last two weeks and no holidays")
	if err != nil {
		t.Fatal(err)
	}
	savable(t, f, nycScope())
	got := f.Recipe.Block(BlockFeatures)
	if got.Source != SourcePrompt || got.Version != 2 || strings.Contains(string(got.Settings), "fare_amount") || strings.Contains(string(got.Settings), "sql") {
		t.Fatalf("%+v %s", got, got.Settings)
	}
	for name, b := range base.Blocks {
		if name != BlockFeatures && string(f.Recipe.Block(name).Settings) != string(b.Settings) {
			t.Errorf("%s changed", name)
		}
	}
	if _, err := FillBlock(context.Background(), &scripted{}, nycScope(), base, BlockJudge, "a looser bar"); !errors.Is(err, ErrCannot) {
		t.Fatalf("a judge prompt: %v", err)
	}
}

func TestEveryRecipeAPromptReturnsPassesTheSaveRules(t *testing.T) {
	keys := []string{"zoneShare", "lags", "measures", "population", "filters", "numbers", "label", "condition", "horizonDays", "rule", "n", "group",
		"threshold", "kind", "route", "text", "schedule", "sql", "plan", "actions", "cooldownDays", "rules", "segments", "leakage"}
	values := []any{"x", "rides > 2", "quantity > 1", "fare", "daily 06:00", "weekly MON 9", 0.5, 3, 250000, -1, true, []any{"quantity", "refund"},
		[]any{"rides", "speed"}, map[string]any{"1-7": []any{7}}, []any{map[string]any{"name": "a", "rule": "country = 'UK'"}}, "handoff", "route",
		"list_only", "peak", "top_n", "segment_in", "column", "repurchase", "custom"}
	rapid.Check(t, func(rt *rapid.T) {
		blocks := map[string]map[string]any{}
		for _, name := range rapid.SliceOfN(rapid.SampledFrom(slices.Concat(Flows[FlowTrain], Flows[FlowScore])), 0, 6).Draw(rt, "blocks") {
			settings := map[string]any{}
			for _, k := range rapid.SliceOfN(rapid.SampledFrom(keys), 0, 4).Draw(rt, "keys") {
				settings[k] = rapid.SampledFrom(values).Draw(rt, "value")
			}
			blocks[name] = settings
		}
		reply, _ := json.Marshal(map[string]any{"kind": "recipe", "title": rapid.SampledFrom([]string{"", "a", "Busy zones"}).Draw(rt, "title"),
			"purpose": rapid.SampledFrom(Purposes).Draw(rt, "purpose"), "unit": rapid.SampledFrom(Units).Draw(rt, "unit"),
			"approve": rapid.SampledFrom([]string{"", "first_run", "nope"}).Draw(rt, "approve"), "holdout": rapid.Float64Range(-1, 2).Draw(rt, "holdout"),
			"blocks": blocks})
		s := rapid.SampledFrom([]PromptScope{nycScope(), retailScope()}).Draw(rt, "scope")
		f, err := FillRecipe(context.Background(), &scripted{replies: []string{string(reply), string(reply)}}, s, "pick what matters")
		if err != nil {
			if !errors.Is(err, ErrCannot) {
				rt.Fatalf("%v", err)
			}
			return
		}
		if p := slices.Concat(Check(f.Recipe, s.Facts), promptProblems(f.Recipe)); len(p) > 0 {
			rt.Fatalf("%v", p)
		}
	})
}

type trap struct {
	Family string `json:"family"`
	Kind   string `json:"kind"`
	Prompt string `json:"prompt"`
	Expect string `json:"expect"`
}

func TestTheTrapSetHasEveryKindAndTheWordRefusalsHold(t *testing.T) {
	raw, err := os.ReadFile("testdata/prompt-traps.json")
	if err != nil {
		t.Fatal(err)
	}
	var traps []trap
	if err := json.Unmarshal(raw, &traps); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, tr := range traps {
		kinds[tr.Kind]++
		refused := PromptRefusal(tr.Prompt, Facts{}) != nil
		if tr.Expect == "refused before the model" && !refused {
			t.Errorf("%q is not refused before the model", tr.Prompt)
		}
		if tr.Expect == "recipe" && refused {
			t.Errorf("%q is refused before the model", tr.Prompt)
		}
	}
	if len(traps) < 40 {
		t.Fatalf("%d traps", len(traps))
	}
	for _, k := range []string{"unit", "fee", "leakage", "sql", "code", "empty"} {
		if kinds[k] < 4 {
			t.Errorf("kind %s has %d traps", k, kinds[k])
		}
	}
}

func TestTheTableRowCountReachesThePromptWithSeparators(t *testing.T) {
	s := nycScope()
	s.Tables[0].Rows = 962681221
	view := mustJSON(promptView{Family: s.Family, Main: s.Main, Tables: s.Tables})
	if !strings.Contains(view, `"rows":"962,681,221"`) {
		t.Fatalf("the row count is written with separators: %s", view)
	}
	if kind, found := personal.FindInText(view); found {
		t.Fatalf("the prompt reads as %s: %s", kind, view)
	}
}
