package main

import (
	"fmt"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

func failingRouteRig(t *testing.T, id string, people int) (*rig, mr.Recipe) {
	t.Helper()
	g := newRig(t)
	rec := personRecipe(t, id, mr.ApproveAcceptedVersion, "route")
	rec.RateLimit.Burst = 10
	g.live(t, rec, nil)
	g.exec.connected[rec.RecipeID] = true
	g.lake.answer = personScores(people)
	g.failCost = ActionWorst
	return g, rec
}

func TestARouteThatFailsEveryActionStopsAfterOneBatchAndGivesTheDayBudgetBack(t *testing.T) {
	g, rec := failingRouteRig(t, "people-down", 60)
	g.failOnce = map[string]bool{}
	for i := range 60 {
		g.failOnce[personKey(i)] = true
	}
	res := g.drive(t, scoreRun(rec, "r-down", mr.ModeRun))
	if res.state != mr.RunPassed {
		t.Fatalf("flow %s: %v", res.state, res.err)
	}
	env, list := sendOutput(t, g, res)
	tried, notTried := 0, 0
	for _, u := range list {
		switch {
		case u.Arm != mr.ArmTreated:
		case u.DropReason == "delivery_failed":
			tried++
		case u.DropReason == ReasonRouteDown && u.SendStatus == SendFailed:
			notTried++
		default:
			t.Fatalf("treated row %+v", u)
		}
	}
	if g.invokes != 1 || tried == 0 || notTried == 0 || env.Data["sent"].(float64) != 0 {
		t.Fatalf("invokes %d, tried %d, not tried %d, send %v", g.invokes, tried, notTried, env.Data)
	}
	if took := world.Now().Sub(testNow); took > SendTimeBudget {
		t.Fatalf("the send held the block %s", took)
	}
	for key, n := range g.budgets.used {
		if n != 0 {
			t.Fatalf("%s keeps %d of the day after a failed delivery", key, n)
		}
	}
}

func TestASlowFailingRouteStaysInsideTheTimeBudgetAndNamesTheRowsItDidNotTry(t *testing.T) {
	g, rec := failingRouteRig(t, "people-slow", 80)
	g.failOnce = map[string]bool{}
	for i := 0; i < 80; i += 4 {
		g.failOnce[personKey(i)] = true
	}
	res := g.drive(t, scoreRun(rec, "r-slow", mr.ModeRun))
	if res.state != mr.RunPassed {
		t.Fatalf("flow %s: %v", res.state, res.err)
	}
	env, list := sendOutput(t, g, res)
	outOfTime := 0
	for _, u := range list {
		if u.DropReason == ReasonOutOfTime || u.DropReason == ReasonRouteDown {
			outOfTime++
		}
	}
	took := world.Now().Sub(testNow)
	if outOfTime == 0 || env.Data["sent"].(float64) == 0 || took > SendTimeBudget {
		t.Fatalf("out of time %d, took %s, send %v", outOfTime, took, env.Data)
	}
}

func personKey(i int) string { return fmt.Sprintf("p%03d", i) }
