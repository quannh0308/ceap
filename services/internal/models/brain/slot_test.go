package brain

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type fakeSlots struct{ runs []LearnRun }

func (f *fakeSlots) StartSlot(_ context.Context, r LearnRun) error {
	f.runs = append(f.runs, r)
	return nil
}

func paysimFamily() home.Family {
	tbl := business.Table{Dataset: "paysim_full", Version: 3, Rows: 6_362_620, Key: []string{"step", "name_orig"}, Time: "step", Columns: []dataset.ColumnProfile{
		counted("step", "bigint", 738), counted("amount", "double", 5_310_899), counted("is_fraud", "bigint", 2)}}
	return home.Family{ID: "paysim_full", Members: []home.Member{{Table: tbl}}}
}

func featuresApp() app.Manifest {
	return app.Manifest{App: "features-sql", Config: []app.ConfigKey{{Key: "sql", Required: true}}, Provides: app.Provides{Stages: []app.Stage{
		{Stage: app.StageFeatures, Outcomes: []string{"column"}, Runtime: app.RuntimeGlue, Entry: "features/job.py", Cost: app.StageCost{RowsPerWorkerSecond: 20000}}}}}
}

func acceptedOutcome(t *testing.T, b *fakeBlobs, champion string) {
	t.Helper()
	spec, _ := json.Marshal(Spec{Name: "label-paysim_full-is_fraud", Dataset: "paysim_full", Label: SpecLabel{Table: "paysim_full", Version: 2}})
	st := OutcomeState{Spec: spec}
	if champion != "" {
		st.Champion = json.RawMessage(champion)
	}
	if err := WriteOutcome(context.Background(), b, "paysim_full", "label-paysim_full-is_fraud", st, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestStartSlotSizesThreeStepsOnTheNewestVersionAndMarksTheCardRunning(t *testing.T) {
	ctx, now := context.Background(), time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	b, r := &fakeBlobs{}, &fakeSlots{}
	acceptedOutcome(t, b, `{"counts":{"train":{"positives":3175},"calibration":{"positives":780},"test":{"positives":4258}}}`)
	m := featuresApp()
	if err := StartSlot(ctx, b, r, paysimFamily(), "label-paysim_full-is_fraud", &m, app.StageFeatures, map[string]string{"sql": "select 1"}, now); err != nil {
		t.Fatal(err)
	}
	if len(r.runs) != 1 {
		t.Fatalf("runs %v", r.runs)
	}
	run := r.runs[0]
	if run.Kind != KindSlot || run.Mode != ModeJudge || run.Record != "SLOT#label-paysim_full-is_fraud#features-sql" || run.Slot.Config["sql"] != "select 1" {
		t.Fatalf("run %+v", run)
	}
	var spec Spec
	if json.Unmarshal(run.Spec, &spec) != nil || spec.Label.Version != 3 || run.Rows != 6_362_620 {
		t.Fatalf("spec %s rows %d", run.Spec, run.Rows)
	}
	for _, step := range []string{"input", "app", "judge"} {
		s := run.Steps[step]
		if s.Workers < 2 || s.Minutes < 2*StartMinutes {
			t.Fatalf("%s step %+v", step, s)
		}
	}
	card, ok, _ := b.GetBlob(ctx, Key("paysim_full"), run.Record)
	if !ok || !strings.Contains(string(card), `"state":"running"`) || !strings.Contains(string(card), "estimateUsd") {
		t.Fatalf("card %s", card)
	}
}

func TestStartSlotJudgesOnTheVersionTheChampionLearnedFrom(t *testing.T) {
	b, r := &fakeBlobs{}, &fakeSlots{}
	acceptedOutcome(t, b, `{"dataVersion":2,"counts":{"train":{"positives":3175,"negatives":3789646},"calibration":{"positives":780,"negatives":1275496},"test":{"positives":4258,"negatives":1289265}}}`)
	m := featuresApp()
	if err := StartSlot(context.Background(), b, r, paysimFamily(), "label-paysim_full-is_fraud", &m, app.StageFeatures, map[string]string{"sql": "x"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var spec Spec
	if json.Unmarshal(r.runs[0].Spec, &spec) != nil || spec.Label.Version != 2 || r.runs[0].Rows != 6_362_620 {
		t.Fatalf("spec %s rows %d", r.runs[0].Spec, r.runs[0].Rows)
	}
}

func TestStartSlotRefusesBeforeAnySpend(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	m := featuresApp()
	cases := []struct {
		name, champion, stage string
		config                map[string]string
		want                  string
	}{
		{"no champion", "", app.StageFeatures, map[string]string{"sql": "x"}, "no champion"},
		{"no such stage", `{}`, app.StageModel, map[string]string{"sql": "x"}, "does not provide the model stage"},
		{"missing config", `{}`, app.StageFeatures, nil, "needs the config value sql"},
	}
	for _, tc := range cases {
		b, r := &fakeBlobs{}, &fakeSlots{}
		acceptedOutcome(t, b, tc.champion)
		err := StartSlot(ctx, b, r, paysimFamily(), "label-paysim_full-is_fraud", &m, tc.stage, tc.config, now)
		if err == nil || !strings.Contains(err.Error(), tc.want) || len(r.runs) != 0 {
			t.Errorf("%s: err %v runs %d", tc.name, err, len(r.runs))
		}
	}
	b, r := &fakeBlobs{}, &fakeSlots{}
	if err := StartSlot(ctx, b, r, paysimFamily(), "label-paysim_full-is_fraud", &m, app.StageFeatures, nil, now); err == nil || !strings.Contains(err.Error(), "not accepted") {
		t.Fatalf("unaccepted: %v", err)
	}
}

func TestSizeSlotRunsAFeaturesAppFourTimesAndAModelAppOnTheSample(t *testing.T) {
	feat := SizeSlot(6_362_620, 8_213, 8, Slot{Stage: app.StageFeatures, RowsPerWorkerSecond: 20000})
	model := SizeSlot(6_362_620, 8_213, 8, Slot{Stage: app.StageModel, RowsPerWorkerSecond: 20000})
	if feat["app"].Minutes <= model["app"].Minutes || feat["input"].Minutes <= model["input"].Minutes {
		t.Fatalf("features %+v model %+v", feat, model)
	}
	if usd := RunUSD(feat); usd <= 0 || usd > 5 {
		t.Fatalf("PaySim features slot reserves %.2f USD", usd)
	}
}
