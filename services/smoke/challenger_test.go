//go:build smoke

package smoke

import (
	"context"
	"fmt"
	"testing"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/glue"

	"github.com/quannh0308/ceap/services/internal/models/candidate"
	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func seedChallenger(ctx context.Context, t *testing.T, reg *candidate.Registry, programID string) {
	t.Helper()
	at := time.Now().UTC().Format(time.RFC3339)
	champ := candidate.Candidate{Program: programID, Kind: candidate.KindFillMethod, ID: "auto_fill:lookup_same_key", Status: candidate.StatusChampion, ScoredAt: at}
	trial := candidate.Candidate{Program: programID, Kind: candidate.KindFillMethod, ID: "ask:", Status: candidate.StatusOfflinePassed, ScoredAt: at}
	for _, c := range []*candidate.Candidate{&champ, &trial} {
		if err := reg.PutCandidate(ctx, *c); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.SetChampion(ctx, programID, candidate.KindFillMethod, champ.ID, at); err != nil {
		t.Fatal(err)
	}
}

func TestChallengerArmInALiveRun(t *testing.T) {
	ctx := context.Background()
	api := signInAPI(ctx, t)
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	programID := "smoke-challenger-" + time.Now().UTC().Format("200601021504")
	draft := draftFromTemplate(ctx, t, api, readGroundedDataset(), programID)
	if _, _, err := api.CreateProgram(ctx, draft.SpecYaml, draft.GapsSql); err != nil {
		t.Fatal(err)
	}
	seedChallenger(ctx, t, candidate.NewRegistry(dynamodb.NewFromConfig(awsCfg), fmt.Sprintf("ceap-%s-state", stage)), programID)
	run := startApprovedLiveRun(ctx, t, api, programID)
	runDay, err := time.Parse(time.DateOnly, run.RunDay)
	if err != nil || run.Status != "succeeded" {
		t.Fatalf("run = %+v, err %v", run, err)
	}
	r := measureChallenger(ctx, t, api, glue.NewFromConfig(awsCfg), stage, programID, runDay)
	if r.Arms.Challenger == nil || r.Arms.Challenger.Outcomes == 0 || r.Live == nil {
		t.Fatalf("readout arms %+v live %+v", r.Arms, r.Live)
	}
	c := r.Arms.Challenger
	t.Logf("champion %d/%d challenger %d/%d holdout %d/%d holdout share %.3f target %.3f",
		r.Arms.Treated.Successes, r.Arms.Treated.Outcomes, c.Successes, c.Outcomes,
		r.Arms.Holdout.Successes, r.Arms.Holdout.Outcomes, r.HoldoutShare.Actual, r.HoldoutShare.Target)
	t.Logf("live check of %s: %s, %s", r.Live.Challenger, r.Live.Decision, r.Live.Reason)
}

func measureChallenger(ctx context.Context, t *testing.T, api *client.API, jobs *glue.Client, stage, programID string, runDay time.Time) gen.Readout {
	t.Helper()
	asOf := runDay.AddDate(0, 0, outcomeDays).Format(time.DateOnly)
	var r gen.Readout
	for range 4 {
		runOutcomeJob(ctx, t, jobs, fmt.Sprintf("ceap-%s-outcomes", stage), programID, asOf)
		if r = readReadout(ctx, t, api, programID, runDay); r.Arms.Challenger != nil {
			return r
		}
		time.Sleep(time.Minute)
	}
	return r
}
