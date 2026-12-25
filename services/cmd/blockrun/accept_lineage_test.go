package main

import (
	"context"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

func TestAModelGetsTheDataVersionItsRunTrainedOn(t *testing.T) {
	ctx := context.Background()
	run := &runner.Envelope{Data: map[string]any{"dataVersion": float64(2)}}
	if v := runDataVersion(ctx, mr.Made{}, run, "any-recipe"); v != 2 {
		t.Fatalf("a made record with no data version reads %d, want the run's 2", v)
	}
	if v := runDataVersion(ctx, mr.Made{DataVersion: 5}, run, "any-recipe"); v != 5 {
		t.Fatalf("a made record's own data version reads %d, want 5", v)
	}
}

func TestADataVersionNeitherSourceNamesStaysNotRecorded(t *testing.T) {
	v := runDataVersion(context.Background(), mr.Made{}, &runner.Envelope{Data: map[string]any{}}, "any-recipe")
	if v != 0 {
		t.Fatalf("got %d", v)
	}
	if w := (mr.Made{DataVersion: v}).Words()["dataVersion"]; w != mr.NotRecorded {
		t.Fatalf("reads %q", w)
	}
}

func TestMadeReadsEitherShapeOfTheTrainOutput(t *testing.T) {
	glue := madeOf(&runner.Envelope{Data: map[string]any{"made": map[string]any{"backend": "glue", "learner": "xgboost", "dataVersion": float64(3)}}})
	if glue.Backend != "glue" || glue.DataVersion != 3 {
		t.Fatalf("a made record reads %+v", glue)
	}
	judged := madeOf(&runner.Envelope{Data: map[string]any{"card": "models/r/2/card.json", "split": map[string]any{"kind": "time"},
		"candidates": []any{map[string]any{"id": "c1", "learner": "xgboost", "backend": "sagemaker", "status": "won", "jobArn": "arn:j"}}}})
	if judged.Backend != "sagemaker" || judged.JobArn != "arn:j" || judged.CardKey != "models/r/2/card.json" || judged.Split != "time" {
		t.Fatalf("a judge step output reads %+v", judged)
	}
	if none := madeOf(&runner.Envelope{Data: map[string]any{"model": []any{"models/r/1/"}}}); none.Backend != "" {
		t.Fatalf("today's Glue train output reads %+v", none)
	}
}
