// Package pipeline draws the two loops an applied scientist runs, as one card per step with its run state and pinned counts.
package pipeline

const (
	Built   = "built"
	Partial = "partial"
	Missing = "missing"

	Done      = "done"
	Attention = "attention"
	NotRun    = "not_run"
	Failed    = "failed"
	Blocked   = "blocked"
	Routed    = "routed"

	LoopColdStart  = 1
	LoopProduction = 2
)

// Step is one row of the step table: what the step does and, for builders, how much of it CEAP has.
type Step struct {
	Loop       int
	Number     int
	Name       string
	Does       string
	Link       string
	Capability string
	Planned    string
	Milestone  string
}

// Steps is the one table a new milestone edits: one row per step of loop 1 and loop 2.
var Steps = []Step{
	{LoopColdStart, 0, "Problem framing", "decision, target, unit of analysis, cost of error", "brief", Partial, "cost of error per goal: planned, no milestone yet", ""},
	{LoopColdStart, 1, "Ingest and parse", "files to tables, schema, versions", "details/tables", Partial, "log template mining", "39c"},
	{LoopColdStart, 2, "First look at the data (EDA)", "distributions, missing values, distinct counts, time coverage", "quality", Built, "", ""},
	{LoopColdStart, 3, "Clean and resolve", "quality issues, status columns, personal data masked", "quality", Partial, "entity resolution across systems", "39b"},
	{LoopColdStart, 4, "Insights", "mined facts and the questions your data can answer", "", Built, "", ""},
	{LoopColdStart, 5, "Label and features", "labels, point-in-time features, label checks", "brain", Built, "", ""},
	{LoopColdStart, 6, "Baseline vs model", "time-based split, AUC, calibration, the champion bar", "brain", Built, "", ""},
	{LoopColdStart, 7, "Decision policy", "actions ranked by expected outcomes, holdout test", "actions", Partial, "uplift model: planned, no milestone yet", ""},
	{LoopProduction, 1, "Monitor", "data drift and label delay per model", "brain", Partial, "drift checks on the brain path", "40b"},
	{LoopProduction, 2, "Shadow inference", "score new data with the champion and a challenger", "brain", Missing, "shadow scores for each new data version", "40b"},
	{LoopProduction, 3, "Gap analysis", "where the error comes from, by slice and feature", "brain", Missing, "slice error analysis", "40c"},
	{LoopProduction, 4, "Remedy ladder", "the cheapest repair whose trigger holds", "brain", Partial, "rungs 0 to 3 picked automatically", "40c"},
	{LoopProduction, 5, "Gate", "a model must pass the bar before an action uses it", "brain", Built, "rung gates and roll back", "40c"},
}
