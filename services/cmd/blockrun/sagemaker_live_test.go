package main

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

// TestWriteLiveTrainingJob writes the CreateTrainingJob request blockrun would give the state machine for one
// candidate, with live quotas and the live role broker, so a proof can start the same job on a stage. It runs only
// with CEAP_SM_LIVE_OUT set, plus the stage's CEAP_SM_* settings.
func TestWriteLiveTrainingJob(t *testing.T) {
	out := os.Getenv("CEAP_SM_LIVE_OUT")
	if out == "" {
		t.Skip("writes a live training job only with CEAP_SM_LIVE_OUT")
	}
	kinds := []map[string]string{}
	for _, k := range strings.Split(os.Getenv("CEAP_SM_LIVE_KINDS"), ",") {
		if k != "" {
			kinds = append(kinds, map[string]string{"column": "c", "inputKind": k})
		}
	}
	features, _ := json.Marshal(map[string]any{"inputs": kinds})
	recipe := os.Getenv("CEAP_SM_LIVE_RECIPE")
	r := mr.Recipe{RecipeID: recipe, Family: os.Getenv("CEAP_SM_LIVE_FAMILY"), Purpose: mr.PurposeClassify,
		Blocks: map[string]mr.Block{mr.BlockFeatures: {Settings: features}}}
	b := &runner.BlockInput{Recipe: r, Flow: mr.FlowInput{RecipeID: recipe, RunID: os.Getenv("CEAP_SM_LIVE_RUN"), ModelVersion: 1},
		Main: &runner.Envelope{Data: map[string]any{}}}
	version, _ := strconv.Atoi(os.Getenv("CEAP_SM_LIVE_MODEL"))
	newModelOf = func(context.Context, *runner.BlockInput) (int, error) { return max(version, 1), nil }
	learner := os.Getenv("CEAP_SM_LIVE_LEARNER")
	if instance := os.Getenv("CEAP_SM_LIVE_INSTANCE"); instance != "" {
		l := Learners[learner]
		l.Instances = []string{instance}
		Learners[learner] = l
	}
	c := mr.Candidate{ID: learner + "-sagemaker", Learner: learner, Backend: mr.BackendSageMaker}
	got, err := sageMakerCandidate(b, c, runner.CandidateTask{ID: c.ID, Minutes: 60}, 1)
	if err != nil {
		_ = os.WriteFile(out, []byte(`{"refused":`+strconv.Quote(err.Error())+`}`), 0o600)
		t.Fatal(err)
	}
	raw, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}
