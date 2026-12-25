package pipeline

import (
	"context"
	"strings"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func recipeFlowNamed(flows Flows, id string) *Flow {
	for i := range flows.Live {
		if flows.Live[i].ID == id {
			return &flows.Live[i]
		}
	}
	return nil
}

func TestRecipeFlowsDrawEachBlockFromTheRunRecord(t *testing.T) {
	ended := flowNow.Add(-50 * time.Minute)
	score := mr.Run{Flow: mr.FlowScore, RunID: "s1", State: mr.RunWaiting, WaitingBlock: mr.BlockSend, StartedAt: flowNow.Add(-time.Hour), Input: mr.FlowInput{Mode: mr.ModePractice},
		Blocks: map[string]mr.BlockState{
			mr.BlockScore:  {State: "passed", Out: 1300, CostUSD: 0.12, Sentence: "Scored 1,300 zone-hours."},
			mr.BlockFilter: {State: "passed", In: 1300, Out: 1240, Rejected: 60, CostUSD: 0.01},
			mr.BlockSelect: {State: "passed", Out: 10},
			mr.BlockSend:   {State: "waiting"},
		}}
	train := mr.Run{Flow: mr.FlowTrain, RunID: "t1", State: mr.RunFailed, Error: "permanent: the judge found no model over the bar", StartedAt: flowNow.Add(-2 * time.Hour), EndedAt: &ended,
		Blocks: map[string]mr.BlockState{mr.BlockData: {State: "passed"}, mr.BlockFeatures: {State: "carried"}, mr.BlockTarget: {State: "passed"}, mr.BlockTrain: {State: "passed", CostUSD: 0.4}, mr.BlockJudge: {State: "failed"}}}
	single := mr.Run{Flow: mr.FlowScore, RunID: "one", State: mr.RunPassed, StartedAt: flowNow, Input: mr.FlowInput{Mode: mr.ModeSingle}, Blocks: map[string]mr.BlockState{}}
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "nyc_yellow"}, Now: flowNow, Recipes: []RecipeFlow{{
		ID: "busy-zones", Title: "Busy zone-hours", Schedules: map[string]string{mr.FlowScore: "daily 02:00"}, Runs: []mr.Run{score, train, single},
	}}}
	flows := ReadFlows(context.Background(), &fakeLive{states: liveStates()}, in)
	s := recipeFlowNamed(flows, "recipe-score:busy-zones")
	if s == nil || s.Kind != FlowRecipeScore || s.Title != "Busy zone-hours: pick targets" || s.Link != "/data/nyc_yellow/recipes/busy-zones" {
		t.Fatalf("score flow %+v", s)
	}
	if s.Last == nil || s.Last.ID != "s1" || s.Last.Words != "practice run on a past day" || s.Cost.PerRunUSD < 0.129 || !s.Next.Equal(time.Date(2026, 12, 19, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("score last %+v cost %+v next %v", s.Last, s.Cost, s.Next)
	}
	if s.Steps[0].State != StepDoneState || s.Steps[0].Text != "Scored 1,300 zone-hours." || s.Steps[6].State != StepWaiting || !strings.Contains(s.Steps[6].Needs, "Approve") {
		t.Fatalf("score steps %+v", s.Steps)
	}
	if s.Steps[4].Link != "/data/nyc_yellow/recipes/busy-zones?block=select" || s.Steps[7].State != StepNotStarted {
		t.Fatalf("select link or measure state %+v", s.Steps)
	}
	tr := recipeFlowNamed(flows, "recipe-train:busy-zones")
	if tr == nil || tr.Steps[1].State != StepDoneState || tr.Steps[4].State != StepFailedState || tr.Steps[4].Reason != "The judge found no model over the bar" || tr.Last.Result != runFailed {
		t.Fatalf("train flow %+v", tr)
	}
	if recipeFlowNamed(flows, "recipe-experiment:busy-zones") != nil || recipeFlowNamed(flows, "recipe-events:busy-zones") != nil {
		t.Fatal("a flow with no run and no schedule is drawn")
	}
	if tr.Drift || s.Drift {
		t.Fatal("recipe flows drift on the live machine states")
	}
}

func TestAPausedRecipeFlowSaysSoAndHasNoNextRun(t *testing.T) {
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "f"}, Now: flowNow, Recipes: []RecipeFlow{{
		ID: "r1", Title: "R", Schedules: map[string]string{mr.FlowTrain: "weekly MON 03:00"}, Paused: map[string]bool{mr.FlowTrain: true},
	}}}
	f := recipeFlowNamed(ReadFlows(context.Background(), &fakeLive{states: liveStates()}, in), "recipe-train:r1")
	if f == nil || !f.Next.IsZero() || !strings.Contains(f.Note, "Paused after 3 failed runs") || f.Triggers[0].Enabled || f.Triggers[0].Words != "Every Monday 03:00 UTC" {
		t.Fatalf("%+v", f)
	}
}

func TestABlockSentenceReadsWithoutTableIDsAndWithCommas(t *testing.T) {
	if got := plainSentence("Stored 17472 scored units from ds_nyc_yellow__find_forecast."); got != "Stored 17,472 scored units from the forecast table." {
		t.Fatal(got)
	}
	if got := plainSentence("Read version 2 from 2016-12-31 23:00: 17472 zone-hours in 2016."); got != "Read version 2 from 31 Dec 2016 23:00: 17,472 zone-hours in 2016." {
		t.Fatal(got)
	}
}

func TestRecipeSchedulesInWordsAndTheirNextRun(t *testing.T) {
	cases := []struct {
		s, words string
		next     time.Time
	}{
		{"daily 02:00", "Every day 02:00 UTC", time.Date(2026, 12, 19, 2, 0, 0, 0, time.UTC)},
		{"weekly MON 03:00", "Every Monday 03:00 UTC", time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)},
		{"monthly 1 05:00", "Every month on day 1, 05:00 UTC", time.Date(2027, 1, 1, 5, 0, 0, 0, time.UTC)},
		{"on_new_version", "On each new version of the data", time.Time{}},
		{"none", "Only when you start it", time.Time{}},
	}
	for _, c := range cases {
		if got := recipeScheduleWords(c.s); got != c.words {
			t.Errorf("%s: %q", c.s, got)
		}
		if got := recipeNext(c.s, flowNow); !got.Equal(c.next) {
			t.Errorf("%s: next %v", c.s, got)
		}
	}
}

func TestASendWhereEverySendFailedFailsAndAnOpenMeasureIsStillRunning(t *testing.T) {
	run := func(id, send, measure string) mr.Run {
		return mr.Run{Flow: mr.FlowScore, RunID: id, State: mr.RunPassed, StartedAt: flowNow.Add(-time.Hour), Blocks: map[string]mr.BlockState{
			mr.BlockSend: {State: "passed", Sentence: send}, mr.BlockMeasure: {State: "passed", Sentence: measure}}}
	}
	steps := func(r mr.Run) []FlowStep {
		in := &FlowInput{Stage: "dev", Family: home.Family{ID: "nyc_yellow"}, Now: flowNow, Recipes: []RecipeFlow{{ID: "r", Title: "R", Runs: []mr.Run{r}}}}
		return recipeFlowNamed(ReadFlows(context.Background(), &fakeLive{states: liveStates()}, in), "recipe-score:r").Steps
	}
	s := steps(run("a", "Sent 0, 0 deferred by the daily limits, 30 failed, 0 dropped as opted out.", "measuring, 0 of 28 days"))
	if s[6].State != StepFailedState || !strings.Contains(s[6].Reason, "Every send") || s[7].State != StepRunningState {
		t.Fatalf("%+v", s[6:])
	}
	s = steps(run("c", "The app pusher wrote 30 messages. Sent 0, 0 deferred by the daily limits, 30 failed, 0 dropped as opted out.", "measuring, 2 of 28 days"))
	if s[6].State != StepFailedState {
		t.Fatalf("%+v", s[6])
	}
	s = steps(run("b", "Sent 28, 0 deferred by the daily limits, 2 failed, 0 dropped as opted out.", "Rides in pushed zone-hours moved +3.0 points against their held twins (95% interval +1.0 to +5.0, 30 pairs)."))
	if s[6].State != StepDoneState || s[7].State != StepDoneState {
		t.Fatalf("%+v", s[6:])
	}
}

func TestAResumedLearnRunCountsItsWorkAndCarriedCostOnceAMonth(t *testing.T) {
	parkedAt := flowNow.Add(-2 * time.Hour)
	expires := parkedAt.Add(mr.WaitDays * 24 * time.Hour)
	end := flowNow.Add(-time.Hour + time.Second)
	train := mr.BlockState{State: "carried", CostUSD: 0.10, Sentence: "Trained."}
	resumed := mr.Run{Flow: mr.FlowTrain, RunID: "t2", State: mr.RunPassed, StartedAt: flowNow.Add(-time.Hour), EndedAt: &end,
		WorkedBefore: parkedAt.Sub(parkedAt.Add(-13 * time.Minute)), Blocks: map[string]mr.BlockState{mr.BlockTrain: train}}
	first := mr.Run{Flow: mr.FlowTrain, RunID: "t1", State: mr.RunResumed, StartedAt: parkedAt.Add(-13 * time.Minute), WaitExpires: &expires,
		Blocks: map[string]mr.BlockState{mr.BlockTrain: {State: "passed", CostUSD: 0.10, Sentence: "Trained."}}}
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "nyc_yellow"}, Now: flowNow, Recipes: []RecipeFlow{{ID: "r", Title: "R", Test: true, Runs: []mr.Run{resumed, first}}}}
	f := recipeFlowNamed(ReadFlows(context.Background(), &fakeLive{states: liveStates()}, in), "recipe-train:r")
	if f.Last.Seconds != 13*60+1 || !f.Test || f.Cost.PerRunUSD != 0.10 || f.Cost.PerMonthUSD != 0.10 {
		t.Fatalf("last %+v test %v cost %+v", f.Last, f.Test, f.Cost)
	}
}

func TestARefusedOutcomeSaysItsScheduledRunIsRefusedAgain(t *testing.T) {
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "telco"}, Now: flowNow, Recipes: []RecipeFlow{{
		ID: "churn", Title: "Churn", Schedules: map[string]string{mr.FlowTrain: "weekly MON 03:00"}, Refused: "248 positives, needs 500",
	}}}
	f := recipeFlowNamed(ReadFlows(context.Background(), &fakeLive{states: liveStates()}, in), "recipe-train:churn")
	if f == nil || !strings.Contains(f.Note, "CEAP refused the last run: 248 positives, needs 500.") {
		t.Fatalf("%+v", f)
	}
}

func TestARefusedTrainRunShowsEachStepRefusedWithTheReason(t *testing.T) {
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "club"}, Now: flowNow, Recipes: []RecipeFlow{{
		ID: "renewals", Title: "Members who renew", Schedules: map[string]string{mr.FlowTrain: "weekly MON 02:00"}, Refused: "the train window has 12 positives and 40 negatives",
	}}}
	f := recipeFlowNamed(ReadFlows(context.Background(), &fakeLive{states: liveStates()}, in), "recipe-train:renewals")
	if f == nil || len(f.Steps) == 0 {
		t.Fatalf("no train flow %+v", f)
	}
	for _, s := range f.Steps {
		if s.State != StepRefused || !strings.Contains(s.Reason, "CEAP refused the last run: the train window has 12 positives") {
			t.Fatalf("step %+v", s)
		}
	}
}

func TestADraftRecipeDrawsItsFlowsAsNotLiveYet(t *testing.T) {
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "club"}, Now: flowNow, Recipes: []RecipeFlow{{ID: "renewals", Title: "Members who renew", Draft: true}}}
	flows := ReadFlows(context.Background(), &fakeLive{states: liveStates()}, in)
	for _, id := range []string{"recipe-train:renewals", "recipe-score:renewals"} {
		f := recipeFlowNamed(flows, id)
		if f == nil || !strings.HasPrefix(f.Note, "Not live yet") || f.Steps[0].State != StepNotStarted {
			t.Fatalf("%s: %+v", id, f)
		}
	}
}
