package brain

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func counted(name, kind string, distinct int64) dataset.ColumnProfile {
	return dataset.ColumnProfile{Name: name, Type: kind, DistinctCount: distinct}
}

func cardFamily() (home.Family, business.Label) {
	t := business.Table{Dataset: "card_history", Version: 2, Rows: 24_937_300, Key: []string{"row_id"}, Time: "timestamp", Columns: []dataset.ColumnProfile{
		counted("row_id", "bigint", 24_712_145), counted("user", "bigint", 2013), counted("card_index", "int", 9), counted("card", "bigint", 6143),
		counted("timestamp", "timestamp_ntz", 7_974_307), counted("amount", "double", 104_530), counted("use_chip", "string", 3), counted("mcc", "int", 109),
		counted("merchant_id", "bigint", 99_488), counted("merchant_city", "string", 13_519), counted("merchant_state", "string", 223),
		counted("errors", "string", 28), counted("is_fraud", "int", 2), counted("scenario_id", "int", 15), counted("scenario", "string", 15),
		counted("origin", "string", 5), counted("split", "string", 3), counted("episode", "int", 15_496), counted("is_probe", "boolean", 2)}}
	episodes := business.Table{Dataset: "card_episodes", Version: 2, Rows: 15_500, Columns: []dataset.ColumnProfile{counted("card", "bigint", 3314)}}
	f := home.Family{ID: "card_history", Members: []home.Member{{Table: t}, {Table: episodes}}, Nouns: map[string]string{"card_history": "card payment"},
		Group: business.Group{Links: []business.Link{{From: "card_history", To: "card_episodes", Column: "card"}}}}
	var leaks []business.Leak
	for _, c := range []string{"scenario_id", "scenario", "origin", "split", "episode", "is_probe"} {
		leaks = append(leaks, business.Leak{Dataset: "card_history", Column: c})
	}
	l := business.Label{Dataset: "card_history", Column: "is_fraud", Positive: "1", Positives: 105_740, Rows: 24_937_300, Leakage: leaks}
	f.Labels = []business.Label{l}
	return f, l
}

func TestCardSpecLeavesOutKeysIDsTimesAndLeakage(t *testing.T) {
	f, l := cardFamily()
	s := LabelSpec(f, l)
	if s.Label.Condition != "is_fraud = 1" || s.History["key"] != "card" || s.Entity.Time != "timestamp" || s.Label.Version != 2 {
		t.Fatalf("spec %+v", s)
	}
	features := slices.Concat(s.Numbers, s.Categories)
	for _, banned := range []string{"row_id", "user", "card_index", "card", "timestamp", "merchant_id", "merchant_city", "is_fraud", "scenario", "episode", "is_probe"} {
		if slices.Contains(features, banned) {
			t.Fatalf("%s is a feature: %v", banned, features)
		}
	}
	if !slices.Equal(s.Numbers, []string{"amount"}) || !slices.Contains(s.Categories, "mcc") || !slices.Contains(s.Categories, "use_chip") {
		t.Fatalf("numbers %v categories %v", s.Numbers, s.Categories)
	}
	if !slices.Equal(s.Distinct, []string{"mcc", "merchant_id"}) && !slices.Equal(s.Distinct, []string{"merchant_id", "mcc"}) {
		t.Fatalf("distinct %v", s.Distinct)
	}
	if s.Rule.Kind != RuleCard || s.Rule.Code != "mcc" || s.Rule.Merchant != "merchant_id" || s.Rule.Amount != "amount" {
		t.Fatalf("rule %+v", s.Rule)
	}
	if reason := s.Check(f.Table("card_history"), 0); reason != "" {
		t.Fatal(reason)
	}
}

func TestChecksRefuseBeforeAnySpend(t *testing.T) {
	f, l := cardFamily()
	table := f.Table("card_history")
	cases := map[string]func(*Spec){
		"is not in card_history":       func(s *Spec) { s.Numbers = append(s.Numbers, "missing") },
		"not a column of this dataset": func(s *Spec) { s.Population = "nope = 1" },
		"listed as a feature": func(s *Spec) {
			s.Numbers = append(s.Numbers, "scenario_id")
			s.Leakage = append(s.Leakage, "scenario_id")
		},
		"horizon must be above 0": func(s *Spec) { s.Label.Kind = KindEvent },
		"over a third":            func(s *Spec) { s.Label.Kind, s.HorizonDays = KindEvent, 400 },
		"no time column":          func(s *Spec) { s.Entity.Time = "" },
	}
	for want, edit := range cases {
		s := LabelSpec(f, l)
		edit(&s)
		if got := s.Check(table, 900); !strings.Contains(got, want) {
			t.Fatalf("want %q, got %q", want, got)
		}
	}
	if _, reason := InputSpec(f, SpecRequest{Name: "taxi-tip", Table: "nyc_yellow", Condition: "tip > 1"}); !strings.Contains(reason, "not in the family") {
		t.Fatal(reason)
	}
}

func TestPaysimSpecUsesTheSourceRuleFlag(t *testing.T) {
	tbl := business.Table{Dataset: "paysim_full", Version: 2, Rows: 6_362_620, Key: []string{"step", "name_orig"}, Time: "step", Columns: []dataset.ColumnProfile{
		counted("step", "bigint", 738), counted("type", "string", 5), counted("amount", "double", 5_310_899), counted("name_orig", "string", 6_392_165),
		counted("is_fraud", "bigint", 2), counted("is_flagged_fraud", "bigint", 2), counted("bank_id", "bigint", 5)}}
	f := home.Family{ID: "paysim_full", Members: []home.Member{{Table: tbl}}}
	s := LabelSpec(f, business.Label{Dataset: "paysim_full", Column: "is_fraud", Positive: "1", Rule: "is_flagged_fraud"})
	if s.Rule.Kind != RuleFlag || s.Rule.Columns[0] != "is_flagged_fraud" || s.History != nil || slices.Contains(s.Numbers, "is_flagged_fraud") || slices.Contains(s.Numbers, "bank_id") {
		t.Fatalf("spec %+v", s)
	}
}

type claims struct{ fakeBlobs }

func (c *claims) CreateBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) (bool, error) {
	if _, ok := c.items[pk+"/"+sk]; ok {
		return false, nil
	}
	return true, c.PutBlob(ctx, pk, sk, body, at)
}

func TestTheFirstModelRunsOncePerVersionUnderTheCapAndWritesOnlyItsItem(t *testing.T) {
	ctx, now := context.Background(), time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	f, l := cardFamily()
	b, jobs := &claims{}, &fakeJobs{}
	for range 2 {
		if _, err := StartFirst(ctx, b, jobs, f, l, ModeFirst, now); err != nil {
			t.Fatal(err)
		}
	}
	if len(jobs.plans) != 1 || jobs.plans[0].Mode != ModeFirst || jobs.plans[0].CapUSD != FirstCapUSD || jobs.plans[0].Record != "FIRST#label-card_history-is_fraud#2" {
		t.Fatalf("runs %+v", jobs.plans)
	}
	if usd := RunUSD(jobs.plans[0].Steps); usd > FirstCapUSD || jobs.plans[0].Steps["all"].Class != ClassFlex {
		t.Fatalf("card first model reserves %.2f USD: %+v", usd, jobs.plans[0].Steps)
	}
	for k := range b.items {
		if !strings.HasPrefix(k, "BRAIN#card_history/FIRST#") {
			t.Fatalf("a first model wrote %s before Accept", k)
		}
	}
	f.Members[0].Version = 3
	f.Labels[0].Positives = 300
	if _, err := StartFirst(ctx, b, jobs, f, f.Labels[0], ModeFirst, now); err != nil || len(jobs.plans) != 1 {
		t.Fatalf("under the positive bar no run starts: %d %v", len(jobs.plans), err)
	}
	if s := SizeOutcome(962_681_221, 300_000_000, 30, ModeFirst); RunUSD(s) <= FirstCapUSD {
		t.Fatalf("a billion-row first model must not fit the cap: %+v", s)
	}
}

func TestAcceptPromotesAPassedFirstModelWithoutRetrainingElseStartsTheRun(t *testing.T) {
	ctx, now := context.Background(), time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	f, l := cardFamily()
	b, jobs := &claims{}, &fakeJobs{}
	if _, err := Accept(ctx, b, jobs, f, l, now); err != nil || len(jobs.plans) != 1 || jobs.plans[0].Mode != ModeFull {
		t.Fatalf("no first model: Accept starts the gated run: %+v %v", jobs.plans, err)
	}
	card, _ := json.Marshal(OutcomeCard{State: "passed", Mode: ModeFirst, Model: json.RawMessage(`{"modelUri":"s3://b/m"}`)})
	if err := b.PutBlob(ctx, Key(f.ID), FirstKey("label-card_history-is_fraud", 2), card, now); err != nil {
		t.Fatal(err)
	}
	st, err := Accept(ctx, b, jobs, f, l, now)
	if err != nil || len(jobs.plans) != 1 || string(st.Champion) != `{"modelUri":"s3://b/m"}` {
		t.Fatalf("passed first model: %+v %v", st, err)
	}
	names, _ := ListOutcomes(ctx, b, f.ID)
	if !slices.Equal(names, []string{"label-card_history-is_fraud"}) {
		t.Fatalf("names %v", names)
	}
	for range 2 {
		if err := StartScore(ctx, b, b, jobs, f, names[0], now); err != nil {
			t.Fatal(err)
		}
	}
	if len(jobs.scores) != 1 || jobs.scores[0].Steps["score"].Workers < 2 {
		t.Fatalf("one score run per version: %+v", jobs.scores)
	}
}

func TestADriftedVersionStartsOneChallenger(t *testing.T) {
	ctx, now := context.Background(), time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	f, l := cardFamily()
	b, jobs := &claims{}, &fakeJobs{}
	spec, _ := json.Marshal(LabelSpec(f, l))
	st := OutcomeState{Spec: spec, Champion: json.RawMessage(`{"run":"r1"}`), Scores: json.RawMessage(`{"dataVersion":2,"drift":{"flags":[]}}`)}
	if err := WriteOutcome(ctx, b, f.ID, "label-card_history-is_fraud", st, now); err != nil {
		t.Fatal(err)
	}
	if started, err := RelearnOnDrift(ctx, b, b, jobs, f, "label-card_history-is_fraud", now); err != nil || started {
		t.Fatalf("no drift, no challenger: %v %v", started, err)
	}
	st.Scores = json.RawMessage(`{"dataVersion":2,"drift":{"flags":["drift:chance"]}}`)
	if err := WriteOutcome(ctx, b, f.ID, "label-card_history-is_fraud", st, now); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := RelearnOnDrift(ctx, b, b, jobs, f, "label-card_history-is_fraud", now); err != nil {
			t.Fatal(err)
		}
	}
	if len(jobs.plans) != 1 || jobs.plans[0].Mode != ModeFull {
		t.Fatalf("one challenger per drifted version: %+v", jobs.plans)
	}
}

type slotJobs struct {
	fakeJobs
	slots []LearnRun
}

func (f *slotJobs) StartSlot(_ context.Context, r LearnRun) error {
	f.slots = append(f.slots, r)
	return nil
}

func TestANewVersionScoresThroughAFeaturesAppChampion(t *testing.T) {
	ctx, now := context.Background(), time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	f, l := cardFamily()
	name := "label-card_history-is_fraud"
	spec, _ := json.Marshal(LabelSpec(f, l))
	b, jobs := &claims{}, &slotJobs{}
	champion := `{"run":"r1","stage":{"stage":"features","app":"features-sql","config":{"sql":"SELECT 1"},"rowsPerWorkerSecond":20000}}`
	if err := WriteOutcome(ctx, b, f.ID, name, OutcomeState{Spec: spec, Champion: json.RawMessage(champion)}, now); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := StartScore(ctx, b, b, jobs, f, name, now); err != nil {
			t.Fatal(err)
		}
	}
	if len(jobs.scores) != 0 || len(jobs.slots) != 1 {
		t.Fatalf("a features-app champion scores through one slot run: %d scores, %d slots", len(jobs.scores), len(jobs.slots))
	}
	run := jobs.slots[0]
	if run.Kind != KindSlot || run.Mode != ModeScore || run.Slot.App != "features-sql" || run.Slot.Config["sql"] != "SELECT 1" {
		t.Fatalf("slot score run %+v", run)
	}
	if run.Record != ScoreKey(name, 2) || run.Steps["input"].Workers < 2 || run.Steps["app"].Minutes < 1 || run.Steps["judge"].Workers < 2 {
		t.Fatalf("record and steps %+v", run)
	}
}

func TestAFeaturesAppChampionWithNoKeptConfigSaysWhyItDidNotScore(t *testing.T) {
	ctx, now := context.Background(), time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	f, l := cardFamily()
	name := "label-card_history-is_fraud"
	spec, _ := json.Marshal(LabelSpec(f, l))
	b, jobs := &claims{}, &slotJobs{}
	champion := `{"run":"r1","stage":{"stage":"features","app":"features-sql"}}`
	if err := WriteOutcome(ctx, b, f.ID, name, OutcomeState{Spec: spec, Champion: json.RawMessage(champion)}, now); err != nil {
		t.Fatal(err)
	}
	if err := StartScore(ctx, b, b, jobs, f, name, now); err != nil {
		t.Fatal(err)
	}
	body, _, _ := b.GetBlob(ctx, Key(f.ID), ScoreKey(name, 2))
	if len(jobs.slots) != 0 || !strings.Contains(string(body), "config was not kept") {
		t.Fatalf("refused score: %s, %d slots", body, len(jobs.slots))
	}
}

func TestAddLeakageTakesTheColumnOutOfEveryFeatureRole(t *testing.T) {
	s := Spec{Numbers: []string{"amount", "newbalance_orig"}, Amounts: []string{"newbalance_orig"}, Leakage: []string{}}
	s.AddLeakage([]string{"newbalance_orig", "newbalance_orig"})
	if len(s.Leakage) != 1 || len(s.Numbers) != 1 || len(s.Amounts) != 0 {
		t.Fatalf("spec = %+v", s)
	}
}

func TestCheckShapeIsTheTrainJobsSpecCheckInWords(t *testing.T) {
	base := Spec{Label: SpecLabel{Kind: KindColumn}, Entity: SpecEntity{Key: []string{"id"}, Time: "at"}, Numbers: []string{"amount"}}
	if got := base.CheckShape(); got != "" {
		t.Fatal(got)
	}
	cases := map[string]Spec{"no time column": {Label: base.Label, Entity: SpecEntity{Key: []string{"id"}}},
		"is not a column name": {Label: base.Label, Entity: base.Entity, Numbers: []string{"a;b"}},
		"names no key column":  {Label: base.Label, Entity: SpecEntity{Time: "at"}},
		"leakage column x":     {Label: base.Label, Entity: base.Entity, Distinct: []string{"x"}, Leakage: []string{"x"}}}
	for want, s := range cases {
		if got := s.CheckShape(); !strings.Contains(got, want) {
			t.Errorf("%q: %q", want, got)
		}
	}
}
