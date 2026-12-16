package health

import "fmt"

// Card is one loop 2 step of one model, with the run states of the pipeline view.
type Card struct {
	Number           int
	Name, Does       string
	State, Text      string
	Next, Link, Unit string
}

const (
	done      = "done"
	attention = "attention"
	notRun    = "not_run"
)

// Cards draws the five loop 2 steps of one model from its newest record.
func Cards(r *Record, champion bool) []Card {
	return []Card{monitorCard(r), shadowCard(r), {Number: 3, Name: "Gap analysis", Does: "where the error comes from, by slice and feature", State: notRun, Text: "No slice error analysis has run yet."},
		{Number: 4, Name: "Remedy ladder", Does: "the cheapest repair whose trigger holds", State: notRun, Text: "No remedy rung is picked from a trigger yet. The weekly relearn is the retrain step and still promotes on its own."},
		gateCard(r, champion)}
}

func monitorCard(r *Record) Card {
	c := Card{Number: 1, Name: "Monitor", Does: "data drift and label delay per model", Link: "#drift"}
	switch {
	case r == nil:
		c.State, c.Text = notRun, NotYet
	case r.Drift.TooFew:
		c.State, c.Text = notRun, Verdict(r)
	case r.State == Attention || r.State == Watch:
		c.State, c.Text = attention, Verdict(r)
		c.Next = "Check the drifted features below against what changed in the data."
	default:
		c.State, c.Text = done, fmt.Sprintf("%d features checked on data version %d; none moved beyond noise.", len(r.Drift.Features), r.DataVersion)
	}
	return c
}

func shadowCard(r *Record) Card {
	c := Card{Number: 2, Name: "Shadow inference", Does: "score new data with the champion and a challenger", Link: "#shadow"}
	switch {
	case r == nil || r.Path == "program":
		c.State, c.Text = notRun, "No challenger scores new data yet."
	case r.Shadow.Challenger == nil:
		c.State, c.Text = notRun, "No challenger: no earlier champion and no other version that passed the label checks has a saved model."
	default:
		c.State = done
		c.Text = fmt.Sprintf("Version %d scored %d records of data version %d next to what decides now. No action reads these scores.", *r.Shadow.Challenger, r.Shadow.Scored, r.DataVersion)
	}
	return c
}

func gateCard(r *Record, champion bool) Card {
	c := Card{Number: 5, Name: "Gate", Does: "a model must pass the bar before an action uses it", Link: "brain"}
	switch {
	case champion:
		c.State, c.Text = done, "The champion passed the bar before any action used it."
	case r != nil && r.Decider == "rule":
		c.State, c.Text = done, "No version passed the bar, so the rule decides."
	default:
		c.State, c.Text = notRun, "No model has met the bar yet."
	}
	return c
}
