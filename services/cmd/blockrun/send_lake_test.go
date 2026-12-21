package main

import (
	"context"
	"errors"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

func TestASendHandsItsListAndRejectsToTheListsJobAndAPersonListGoesToThePersonalBucket(t *testing.T) {
	g := newRig(t)
	rec := personRecipe(t, "people-lake", mr.ApproveAcceptedVersion, "route")
	g.live(t, rec, nil)
	g.exec.connected[rec.RecipeID] = true
	g.lake.answer = personScores(20)
	res := g.drive(t, scoreRun(rec, "r-lake", mr.ModeRun))
	if res.state != mr.RunPassed || len(g.lakeKeys) != 1 || g.lakeKeys[0] != "executions/r-lake/send/lake.json" {
		t.Fatalf("flow %s: %v, lake keys %v", res.state, res.err, g.lakeKeys)
	}
	var m lakeManifest
	if err := g.lake.GetJSON(context.Background(), g.lakeKeys[0], &m); err != nil {
		t.Fatal(err)
	}
	if !m.Personal || m.TargetsTable != "ds_online_retail_full__targets_people_lake" || m.RejectsTable != "ds_online_retail_full__rejects_people_lake" ||
		m.ListKey != "executions/r-lake/send/list.json" || m.RejectsKey != "executions/r-lake/filter/rejects.json" || m.RunID != "r-lake" {
		t.Fatalf("%+v", m)
	}
	env, _ := sendOutput(t, g, res)
	if env.Data["lakeJob"] != "jr_executions/r-lake/send/lake.json" {
		t.Fatalf("send %v", env.Data)
	}
}

func TestAListsJobThatDoesNotStartLeavesTheSendPassedAndSaysSo(t *testing.T) {
	g := newRig(t)
	rec := personRecipe(t, "people-nolake", mr.ApproveAcceptedVersion, "route")
	g.live(t, rec, nil)
	g.exec.connected[rec.RecipeID] = true
	g.lake.answer = personScores(10)
	g.lakeErr = errors.New("throttled")
	res := g.drive(t, scoreRun(rec, "r-nolake", mr.ModeRun))
	env, _ := sendOutput(t, g, res)
	if res.state != mr.RunPassed || env.Data["lakeJob"] != "not started: throttled" || g.invokes == 0 {
		t.Fatalf("flow %s: %v, send %v", res.state, res.err, env.Data)
	}
}
