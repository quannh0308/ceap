//go:build smoke

package smoke

import (
	"context"
	"testing"
	"time"
)

const trainingModel = "response-propensity"

func TestTrainingOfResponsePropensity(t *testing.T) {
	ctx := context.Background()
	api := signInAPI(ctx, t)
	before, _ := api.FetchModel(ctx, trainingModel)
	if _, err := api.StartTraining(ctx, trainingModel); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Minute)
	for time.Now().Before(deadline) {
		m, err := api.FetchModel(ctx, trainingModel)
		if err == nil && len(m.Versions) > len(before.Versions) {
			t.Logf("model %s version %d is %s", m.Name, m.Versions[0].Version, m.Versions[0].Status)
			return
		}
		time.Sleep(30 * time.Second)
	}
	t.Fatalf("no new version of %s within 20 minutes", trainingModel)
}
