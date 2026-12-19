package pipeline

import (
	"cmp"
	"strings"
	"time"
)

const (
	StartsAfterCube  = "after_cube"
	StartsSchedule   = "schedule"
	StartsPerson     = "person"
	StartsInsideLoad = "inside_load"
	StartsNotRun     = "not_run"
)

// FlowTimes is what the flows reader knows of one flow: its title, its first trigger, its last and next run.
type FlowTimes struct {
	Title, Trigger string
	Last, Next     time.Time
}

// StepRuns says who starts a step and when it runs, in full words, for the Pipeline tab.
type StepRuns struct {
	Starts, Flow, Trigger, Next, Words string
	Last                               time.Time
}

// stepStart is how one step of the step table starts: on its own inside a flow, on a schedule, or by a person.
type stepStart struct {
	starts, flow, trigger, person string
}

var stepStarts = map[[2]int]stepStart{
	{LoopColdStart, 0}:  {starts: StartsPerson, person: "a person writes the brief"},
	{LoopColdStart, 1}:  {starts: StartsInsideLoad, flow: FlowNewData},
	{LoopColdStart, 2}:  {starts: StartsInsideLoad, flow: FlowNewData},
	{LoopColdStart, 3}:  {starts: StartsInsideLoad, flow: FlowNewData},
	{LoopColdStart, 4}:  {starts: StartsAfterCube, flow: FlowNewData, trigger: "after each load, once the summary is built"},
	{LoopColdStart, 5}:  {starts: StartsSchedule, flow: FlowRelearn},
	{LoopColdStart, 6}:  {starts: StartsSchedule, flow: FlowRelearn},
	{LoopColdStart, 7}:  {starts: StartsPerson, person: "a person accepts an action"},
	{LoopProduction, 1}: {starts: StartsInsideLoad, flow: FlowHealthCheck},
	{LoopProduction, 2}: {starts: StartsSchedule, flow: FlowTrainScore, trigger: "Every day 02:00 UTC"},
	{LoopProduction, 3}: {starts: StartsInsideLoad, flow: FlowHealthCheck},
	{LoopProduction, 4}: {starts: StartsPerson, flow: FlowHealthCheck, person: "a person approves a repair"},
	{LoopProduction, 5}: {starts: StartsSchedule, flow: FlowRelearn},
}

// RunsOfStep reads a step's run line from the flows reader's times. A step the table does not name says not run.
func RunsOfStep(s Step, flows map[string]FlowTimes) StepRuns {
	st, ok := stepStarts[[2]int{s.Loop, s.Number}]
	if !ok {
		return StepRuns{Starts: StartsNotRun, Words: "Not run yet."}
	}
	f := flows[st.flow]
	out := StepRuns{Starts: st.starts, Flow: st.flow, Last: f.Last, Next: "After the next load"}
	switch st.starts {
	case StartsPerson:
		out.Trigger, out.Next = "When "+st.person, "When "+st.person
		out.Words = "Runs when " + st.person + "." + lastWords(f.Last, false)
		return out
	case StartsSchedule:
		out.Trigger = cmp.Or(st.trigger, f.Trigger, CronWords(BrainCron))
		out.Next = cmp.Or(nextWords(f.Next), out.Trigger)
		out.Words = "Runs on its own " + lower(out.Trigger) + "." + lastWords(f.Last, true) + " Next: " + out.Next + "."
	case StartsInsideLoad:
		out.Trigger = cmp.Or(f.Trigger, "When you load a new version")
		title := cmp.Or(f.Title, "When new data lands")
		out.Words = "Runs inside the load, in the flow " + title + "." + lastWords(f.Last, true) + " Next: after the next load."
	default:
		out.Trigger = cmp.Or(st.trigger, f.Trigger)
		out.Words = "Runs on its own " + lower(out.Trigger) + "." + lastWords(f.Last, true) + " Next: after the next load."
	}
	if f.Last.IsZero() && st.starts != StartsPerson {
		out.Starts = StartsNotRun
	}
	return out
}

func lastWords(last time.Time, auto bool) string {
	switch {
	case !last.IsZero():
		return " Last run " + last.UTC().Format("2 Jan 15:04") + " UTC."
	case auto:
		return " Not run yet."
	}
	return ""
}

func nextWords(next time.Time) string {
	if next.IsZero() {
		return ""
	}
	return next.UTC().Format("Mon 2 Jan 15:04") + " UTC"
}

func lower(s string) string {
	if s == "" || strings.HasPrefix(s, "UTC") {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
