package pipeline

import (
	"testing"
	"time"
)

func TestEveryStepHasARunLineInFullWords(t *testing.T) {
	last := time.Date(2026, 12, 18, 22, 20, 0, 0, time.UTC)
	flows := map[string]FlowTimes{
		FlowNewData: {Title: "When new data lands", Trigger: "When you upload a file", Last: last},
		FlowRelearn: {Title: "Every Monday: relearn", Trigger: "Every Monday 03:00 UTC", Last: last, Next: time.Date(2026, 12, 21, 3, 0, 0, 0, time.UTC)},
	}
	want := map[[2]int]StepRuns{
		{LoopColdStart, 1}:  {Starts: StartsInsideLoad, Words: "Runs inside the load, in the flow When new data lands. Last run 18 Dec 22:20 UTC. Next: after the next load."},
		{LoopColdStart, 4}:  {Starts: StartsAfterCube, Words: "Runs on its own after each load, once the summary is built. Last run 18 Dec 22:20 UTC. Next: after the next load."},
		{LoopColdStart, 6}:  {Starts: StartsSchedule, Words: "Runs on its own every Monday 03:00 UTC. Last run 18 Dec 22:20 UTC. Next: Mon 21 Dec 03:00 UTC."},
		{LoopColdStart, 7}:  {Starts: StartsPerson, Words: "Runs when a person accepts an action."},
		{LoopProduction, 2}: {Starts: StartsNotRun, Words: "Runs on its own every day 02:00 UTC. Not run yet. Next: Every day 02:00 UTC."},
	}
	for _, s := range Steps {
		r := RunsOfStep(s, flows)
		if r.Words == "" || r.Starts == "" {
			t.Errorf("step %d.%d has no run line", s.Loop, s.Number)
		}
		if w, ok := want[[2]int{s.Loop, s.Number}]; ok && (w.Words != r.Words || w.Starts != r.Starts) {
			t.Errorf("step %d.%d: %s %q, want %s %q", s.Loop, s.Number, r.Starts, r.Words, w.Starts, w.Words)
		}
	}
}
