package modelrecipe

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
)

const judgedOutput = `{"model":["models/r/7/card.json"],"card":"models/r/7/card.json","split":{"kind":"hash","seed":51},
	"measured":{"kind":"candidates","winner":"c2"},
	"candidates":[{"id":"c1","learner":"xgboost","backend":"glue","status":"lost"},
		{"id":"c2","learner":"finetune","backend":"sagemaker","status":"won","jobArn":"arn:aws:sagemaker:us-east-1:1:training-job/ceap-dev-r-c2"}]}`

func decode(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestTheJudgeStepsWinnerSaysHowTheVersionWasMade(t *testing.T) {
	m, ok := MadeFromJudged(decode(t, judgedOutput))
	if !ok || m.Learner != "finetune" || m.Backend != "sagemaker" || m.JobArn != "arn:aws:sagemaker:us-east-1:1:training-job/ceap-dev-r-c2" ||
		m.CardKey != "models/r/7/card.json" || m.Split != "hash" {
		t.Fatalf("made %+v ok %v", m, ok)
	}
	glue, ok := MadeFromJudged(decode(t, `{"card":"k","candidates":[{"id":"g","learner":"xgboost","backend":"glue","status":"won","modelKey":"models/r/1/trees.json"}]}`))
	if !ok || glue.Backend != "glue" || !slices.Equal(glue.Artifacts, []string{"models/r/1/trees.json"}) {
		t.Fatalf("a Glue winner reads %+v", glue)
	}
	if _, ok := MadeFromJudged(decode(t, `{"candidates":[{"id":"c1","learner":"xgboost","backend":"glue","status":"failed"}]}`)); ok {
		t.Fatal("an output with no winner named one")
	}
	if _, ok := MadeFromJudged(decode(t, `{"model":["models/r/1/"]}`)); ok {
		t.Fatal("today's Glue train output named a winner")
	}
}

type fakeJobs struct{ asked []string }

func (f *fakeJobs) TrainingJob(_ context.Context, arn string) (modelDataURL, image string, err error) {
	f.asked = append(f.asked, arn)
	return "s3://b/sagemaker/out/" + arn[len(arn)-2:] + "/output/model.tar.gz", "img@sha256:9", nil
}

func TestAVersionThatNamesOnlyItsJobGetsAPackage(t *testing.T) {
	g, p, r := registryFixture(t, "job-only-recipe")
	ctx := context.Background()
	jobOnly := Model{Version: 5, RecipeVersion: 1, Ref: "r", Path: "models/x/5/", Passed: true,
		Made: Made{Backend: "sagemaker", Learner: "xgboost", JobArn: "arn:aws:sagemaker:us-east-1:1:training-job/ceap-dev-j5"}}
	if err := g.Store.PutModel(ctx, r.RecipeID, jobOnly); err != nil {
		t.Fatal(err)
	}
	jobs := &fakeJobs{}
	g.Jobs = jobs
	_, got := moveAndSync(t, g, p, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 5}, By: "owner"})
	if got[5] != Approved || len(jobs.asked) != 1 {
		t.Fatalf("approvals %v, jobs read %v", got, jobs.asked)
	}
	group := PackageGroupName("dev", r.RecipeID)
	for _, pk := range p.pkgs[group] {
		if pk.Version == 5 && pk.ModelDataURL != "s3://b/sagemaker/out/j5/output/model.tar.gz" {
			t.Fatalf("package data %q", pk.ModelDataURL)
		}
	}
}
