package pipeline

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/health"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// Pinner writes the job and derived pins behind the counts of a card.
type Pinner interface {
	Job(ctx context.Context, label, job, runID, output string, reads []pin.Read, params map[string]string, value float64) (pin.Pin, error)
	Derived(ctx context.Context, label, formula string, inputs []string, value float64) (pin.Pin, error)
}

// Input is what CEAP knows about a family when it draws its pipeline.
type Input struct {
	Facts   home.Facts
	Actions []home.Action
	// Tally counts every action, business actions included, by where it stands; zero means count Actions alone.
	Tally    home.Tally
	Brain    brain.State
	Learned  bool
	Mode     string
	Goals    int
	Findings int
	Now      time.Time
	RowPins  map[string]string
	Runs     map[string]Run
	Health   map[string]*health.Record
	Waiting  map[string]int
}

// Run is the job run that made a number: its id and start time, when CEAP keeps them.
type Run struct {
	ID, Started string
}

// Count is one live number on a card, with the pin that says where it comes from.
type Count struct {
	Label string
	Value float64
	Unit  string
	Pin   string
}

// Card is one step as a person sees it: what CEAP did, its run state and what to do next.
type Card struct {
	Step
	State  string
	Text   string
	Next   string
	Counts []Count
}

// Pipeline is loop 1 and loop 2 of one family.
type Pipeline struct {
	Family     string
	Name       string
	Span       string
	ColdStart  []Card
	Production []Card
}

type reader struct {
	ctx context.Context
	p   Pinner
	in  *Input
	err error
}

// Read draws both loops of a family. Every count carries a pin; the first pin error stops the read.
func Read(ctx context.Context, p Pinner, in *Input) (Pipeline, error) {
	r := &reader{ctx: ctx, p: p, in: in}
	f := in.Facts.Family
	out := Pipeline{Family: f.ID, Name: f.Name, Span: home.DescribeSpan(f)}
	cold := []func(Step) Card{r.framing, r.ingest, r.eda, r.clean, r.insights, r.labels, r.baseline, r.policy}
	prod := []func(Step) Card{r.monitor, r.shadow, r.gaps, r.remedy, r.gate}
	for i, s := range StepsOf(LoopColdStart) {
		out.ColdStart = append(out.ColdStart, cold[i](s))
	}
	for i, s := range StepsOf(LoopProduction) {
		out.Production = append(out.Production, prod[i](s))
	}
	blockAfterFailure(out.ColdStart)
	return out, r.err
}

// StepsOf lists the step table rows of one loop, in order.
func StepsOf(loop int) []Step {
	var out []Step
	for _, s := range Steps {
		if s.Loop == loop {
			out = append(out, s)
		}
	}
	return out
}

func blockAfterFailure(cards []Card) {
	for i := 1; i < len(cards); i++ {
		if prev := cards[i-1].State; prev == Failed || prev == Blocked {
			cards[i].State, cards[i].Text = Blocked, "Waits for step "+fmt.Sprint(cards[i-1].Number)+", "+cards[i-1].Name+"."
			cards[i].Next = "Fix step " + fmt.Sprint(cards[i-1].Number) + " first."
		}
	}
}

func (r *reader) job(label, job, runID, output string, reads []pin.Read, value float64, unit string) Count {
	if r.err != nil {
		return Count{Label: label, Value: value, Unit: unit}
	}
	params := map[string]string{"family": r.in.Facts.Family.ID, "unit": unit}
	if run, ok := r.in.Runs[job]; ok {
		runID = run.ID
		if run.Started != "" {
			params["runStarted"] = run.Started
		}
	}
	p, err := r.p.Job(r.ctx, label, job, runID, output, reads, params, value)
	r.err = err
	return Count{Label: label, Value: value, Unit: unit, Pin: p.ID}
}

func sumFormula(inputs []Count, total float64, what string) string {
	parts := make([]string, 0, len(inputs))
	for _, c := range inputs {
		parts = append(parts, home.FormatCount(int64(c.Value)))
	}
	return strings.Join(parts, " + ") + " = " + home.FormatCount(int64(total)) + " (" + what + ")"
}

func (r *reader) derived(label, formula string, inputs []Count, value float64, unit string) Count {
	if r.err != nil {
		return Count{Label: label, Value: value, Unit: unit}
	}
	ids := make([]string, 0, len(inputs))
	for _, c := range inputs {
		ids = append(ids, c.Pin)
	}
	p, err := r.p.Derived(r.ctx, label, formula, ids, value)
	r.err = err
	return Count{Label: label, Value: value, Unit: unit, Pin: p.ID}
}

func (r *reader) reads() []pin.Read {
	f := r.in.Facts.Family
	out := make([]pin.Read, 0, len(f.Members))
	for _, m := range f.Members {
		out = append(out, pin.Read{Dataset: m.Dataset, Version: m.Version})
	}
	return out
}

func (r *reader) runID() string {
	f := r.in.Facts.Family
	parts := make([]string, 0, len(f.Members))
	for _, m := range f.Members {
		parts = append(parts, fmt.Sprintf("%s@%d", m.Dataset, m.Version))
	}
	return strings.Join(parts, ",")
}

func card(s Step, state, text, next string, counts ...Count) Card {
	return Card{Step: s, State: state, Text: text, Next: next, Counts: counts}
}

func nameFor(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return home.FormatCount(int64(n)) + " " + many
}

// SharedCounts pins the counts Home shows too, with the same pin ids as the Pipeline cards.
func SharedCounts(ctx context.Context, p Pinner, in *Input) (complete, issues Count, err error) {
	r := &reader{ctx: ctx, p: p, in: in}
	complete = r.completeness()
	issues = IssuesCount(r, len(home.OpenIssues(in.Facts.Issues)))
	return complete, issues, r.err
}
