package app

import (
	"testing"
	"testing/fstest"

	"github.com/quannh0308/ceap/apps"
)

func buildStageApp() (Manifest, fstest.MapFS) {
	m := Manifest{
		App: "my-features", Version: "1.0.0", Publisher: "p", Summary: "Features.", Contract: 1,
		Provides: Provides{Stages: []Stage{
			{Stage: StageFeatures, Outcomes: []string{"column", "event"}, Runtime: RuntimeGlue, Entry: "features/job.py", Cost: StageCost{RowsPerWorkerSecond: 20000}, Reports: []string{"rows"}},
			{Stage: StageModel, Outcomes: []string{"column"}, Runtime: RuntimeGlue, Entry: "model/job.py", Output: OutputScores, Cost: StageCost{RowsPerWorkerSecond: 5000}, Reports: []string{"auc"}},
		}},
	}
	files := fstest.MapFS{"features/job.py": {Data: []byte("def build(spark, rows, ctx): return rows\n")}, "model/job.py": {Data: []byte("x = 1\n")}}
	return m, files
}

func TestValidateManifestAcceptsAStageApp(t *testing.T) {
	m, files := buildStageApp()
	if got := ValidateManifest(&m, files); len(got) != 0 {
		t.Fatalf("problems: %v", got)
	}
	if m.Runtime() != RuntimeGlue {
		t.Fatalf("runtime %s", m.Runtime())
	}
	if st, ok := m.FindStage(StageModel, "column"); !ok || st.Output != OutputScores {
		t.Fatalf("model stage %v %v", st, ok)
	}
	if _, ok := m.FindStage(StageModel, "event"); ok {
		t.Fatal("the model stage serves column outcomes only")
	}
}

func TestValidateManifestStageRules(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Manifest)
		path string
	}{
		{"clean is not a slot", func(m *Manifest) { m.Provides.Stages[0].Stage = "clean" }, "provides.stages[0].stage"},
		{"twice", func(m *Manifest) { m.Provides.Stages[1] = m.Provides.Stages[0] }, "provides.stages[1].stage"},
		{"no outcome kind", func(m *Manifest) { m.Provides.Stages[0].Outcomes = nil }, "provides.stages[0].outcomes"},
		{"bad outcome kind", func(m *Manifest) { m.Provides.Stages[0].Outcomes = []string{"image"} }, "provides.stages[0].outcomes"},
		{"lambda runtime", func(m *Manifest) { m.Provides.Stages[0].Runtime = RuntimeLambda }, "provides.stages[0].runtime"},
		{"entry outside the stage folder", func(m *Manifest) { m.Provides.Stages[0].Entry = "model/job.py" }, "provides.stages[0].entry"},
		{"missing entry file", func(m *Manifest) { m.Provides.Stages[0].Entry = "features/other.py" }, "provides.stages[0].entry"},
		{"entry path escape", func(m *Manifest) { m.Provides.Stages[0].Entry = "features/../x.py" }, "provides.stages[0].entry"},
		{"model without output", func(m *Manifest) { m.Provides.Stages[1].Output = "" }, "provides.stages[1].output"},
		{"features with output", func(m *Manifest) { m.Provides.Stages[0].Output = OutputTrees }, "provides.stages[0].output"},
		{"zero cost rate", func(m *Manifest) { m.Provides.Stages[0].Cost.RowsPerWorkerSecond = 0 }, "provides.stages[0].cost.rowsPerWorkerSecond"},
		{"unknown report", func(m *Manifest) { m.Provides.Stages[0].Reports = []string{"auc"} }, "provides.stages[0].reports"},
		{"a host", func(m *Manifest) { m.Permissions = []Permission{{Network: []string{"example.com"}}} }, "permissions"},
		{"also a template", func(m *Manifest) { m.Provides.Templates = []Template{{Name: "sample", Dir: "template"}} }, "provides"},
	}
	for _, tc := range cases {
		m, files := buildStageApp()
		for k, v := range buildFiles() {
			files[k] = v
		}
		tc.edit(&m)
		problems := ValidateManifest(&m, files)
		found := false
		for _, p := range problems {
			found = found || p.Path == tc.path
		}
		if !found {
			t.Errorf("%s: want %s, got %v", tc.name, tc.path, problems)
		}
	}
}

func TestTheCatalogListsTheStageApps(t *testing.T) {
	c, err := LoadCatalog(apps.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, stage := range []string{StageFeatures, StageModel} {
		for _, e := range c.StageApps(stage, "column") {
			got[stage] = append(got[stage], e.Manifest.App)
		}
	}
	if want := "features-sql,fraud-check-features,slot-probe"; join(got[StageFeatures]) != want {
		t.Fatalf("features apps %v", got[StageFeatures])
	}
	if want := "logistic-model"; join(got[StageModel]) != want {
		t.Fatalf("model apps %v", got[StageModel])
	}
	fraud, _ := c.FindApp("fraud-check")
	if len(fraud.Manifest.Provides.Stages) != 0 {
		t.Fatal("the Fraud check app is unchanged")
	}
}

func join(s []string) string {
	out := ""
	for i, v := range s {
		if i > 0 {
			out += ","
		}
		out += v
	}
	return out
}
