package api

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/memo"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/prove/portfolio"
	"github.com/quannh0308/ceap/services/internal/understand/brief"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const bandMatch = 1e-4

// memoSubject is what a memo is about: the model, its action and, for a goal, the proposal.
type memoSubject struct {
	x        home.Facts
	model    *brain.Model
	action   *home.Action
	proposal *brief.Proposal
	outcome  brain.Outcome
}

func (s *Server) memoFacts(ctx context.Context, src memo.Source) (memo.Facts, *pin.Writer, error) {
	sub, err := s.readMemoSubject(ctx, src)
	if err != nil {
		return memo.Facts{}, nil, err
	}
	w := s.pinWriter(sub.x.Family)
	mp := memoPins{s: s, ctx: ctx, w: w, f: sub.x.Family, m: sub.model, reads: brainReadsOf(sub.model, sub.x.Family)}
	f := memo.Facts{Source: src, Title: "Model " + sub.model.Name, Outcome: cmpText(sub.outcome.Label == "", sub.model.Name, sub.outcome.Label),
		Noun: cmpText(sub.outcome.Noun == "", "outcomes", sub.outcome.Noun), Decider: brain.DeciderOf(sub.model), Model: sub.model.Name}
	f.Period, f.AsOf = describePeriod(sub.x.Family, sub.action)
	if p := sub.proposal; p != nil {
		f.Title, f.Risks, f.Limits = p.Goal.Title, p.Risks, limitTexts(p.Limits)
	}
	mp.fill(&f)
	mp.bands = f.Bands
	if sub.action != nil {
		if f.Action, err = mp.action(sub.action); err != nil {
			return memo.Facts{}, nil, err
		}
		f.Noun = cmpText(sub.action.OutcomeUnit == "", f.Noun, sub.action.OutcomeUnit)
		f.Readout = s.memoReadout(ctx, mp, sub.action)
	}
	if failed := portfolio.FailedChecks(sub.model.Trust); len(failed) > 0 {
		f.Trust = []string{"Untrusted labels: the newest version failed a label check (" + failed[0] + ")."}
	}
	return f, w, mp.err
}

func (s *Server) readMemoSubject(ctx context.Context, src memo.Source) (memoSubject, error) {
	x, actions, err := s.suggestActions(ctx, src.Family)
	if err != nil {
		return memoSubject{}, err
	}
	st, _, err := s.readBrainState(ctx, x.Family.ID)
	if err != nil {
		return memoSubject{}, err
	}
	sub := memoSubject{x: x}
	name := src.ID
	if src.Kind == "goal" {
		if sub.proposal, err = s.findProposal(ctx, src); err != nil {
			return memoSubject{}, err
		}
		name = sub.proposal.Goal.Outcome.Name
		if len(sub.proposal.Steps) > 0 {
			sub.action = findActionPtr(actions, sub.proposal.Steps[0].ID)
		}
	}
	if sub.model = findBrainModel(st, name); sub.model == nil {
		return memoSubject{}, fmt.Errorf("model %s on %s: %w", name, src.Family, dataset.ErrNotFound)
	}
	sub.outcome = s.outcomeOf(ctx, x.Family, name)
	if sub.action == nil {
		sub.action = actionUsing(actions, sub.model)
	}
	return sub, nil
}

func (s *Server) findProposal(ctx context.Context, src memo.Source) (*brief.Proposal, error) {
	_, proposals, err := s.buildProposals(ctx, src.Family)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(proposals, func(p brief.Proposal) bool { return p.Goal.ID == src.ID })
	if i < 0 {
		return nil, fmt.Errorf("goal %s on %s: %w", src.ID, src.Family, dataset.ErrNotFound)
	}
	return &proposals[i], nil
}

func findActionPtr(actions []home.Action, id string) *home.Action {
	if a, ok := home.FindAction(actions, id); ok {
		return &a
	}
	return nil
}

func (s *Server) outcomeOf(ctx context.Context, f home.Family, name string) brain.Outcome {
	plan, err := s.planFor(ctx, f)
	if err != nil {
		return brain.Outcome{Name: name}
	}
	for oi := range plan.Outcomes {
		o := plan.Outcomes[oi]
		if o.Name == name {
			return o
		}
	}
	return brain.Outcome{Name: name}
}

func findBrainModel(st brain.State, name string) *brain.Model {
	for i := range st.Models {
		if st.Models[i].Name == name {
			return &st.Models[i]
		}
	}
	return nil
}

func actionUsing(actions []home.Action, m *brain.Model) *home.Action {
	for i := range actions {
		if a := &actions[i]; a.Model == fmt.Sprintf("%s@%d", m.Name, m.Version) || a.Model == "rule: "+brain.RuleOf(m.Name) {
			return a
		}
	}
	return nil
}

func limitTexts(limits []brief.Limit) []string {
	out := []string{}
	for _, l := range limits {
		if l.Applies {
			out = append(out, l.Text)
		}
	}
	return out
}

func brainReadsOf(m *brain.Model, f home.Family) []pin.Read {
	if rec := decodeAs[pipeline.Recipe](m.Recipe); rec != nil && len(rec.Data) > 0 {
		return rec.Data
	}
	return familyReads(f)
}

// memoPins writes the job pins of the numbers a memo shows; the first error stops the rest.
type memoPins struct {
	s     *Server
	ctx   context.Context
	w     *pin.Writer
	f     home.Family
	m     *brain.Model
	reads []pin.Read
	bands []memo.Band
	err   error
}

func (mp *memoPins) job(label, output string, value float64, unit string) memo.Number {
	if mp.err != nil {
		return memo.Number{}
	}
	run := fmt.Sprintf("%s@%d", mp.m.Name, mp.m.Version)
	p, err := mp.w.Job(mp.ctx, label, "brain", run, output, mp.reads, map[string]string{"family": mp.f.ID, "unit": unit, "model": run, "runStarted": mp.m.TrainedAt}, value)
	mp.err = err
	return memo.NewNumber(p, unit)
}

func (mp *memoPins) fill(f *memo.Facts) {
	m := mp.m
	base := float64(m.Positives) / math.Max(1, float64(m.Examples))
	f.Base = mp.job("base rate of "+m.Name, "positives / examples on the training split", base, memo.UnitShare)
	f.Examples = mp.job("examples "+m.Name+" learned from", "examples", float64(m.Examples), memo.UnitCount)
	if m.GainAtTop != nil {
		g := mp.job("top-10% gain of "+m.Name+" over the rule", "top-10% gain over the rule on the test set", *m.GainAtTop, memo.UnitShare)
		f.Gain = &g
	}
	for _, b := range m.Bands {
		f.Bands = append(f.Bands, memo.Band{Label: b.Label, Examples: b.Examples, Rate: mp.job("rate of the band "+b.Label, "rate of the band "+b.Label+" on its training examples", b.Rate, memo.UnitShare)})
	}
	if i := topBand(f.Bands); i >= 0 {
		b := &f.Bands[i]
		count := mp.job("examples in the band "+b.Label, "training examples in the band "+b.Label, float64(b.Examples), memo.UnitCount)
		pos := mp.job("examples with the outcome in the band "+b.Label, "training examples with the outcome in the band "+b.Label, math.Round(b.Rate.Value*float64(b.Examples)), memo.UnitCount)
		b.Count, b.Positives = &count, &pos
	}
	if len(m.Bands) > 0 {
		f.BandsPin = mp.job("rule bands of "+m.Name, "rates of every rule band", float64(len(m.Bands)), memo.UnitCount).Pin
	}
}

func (mp *memoPins) action(a *home.Action) (*memo.Action, error) {
	id, err := mp.s.pinActionCount(mp.ctx, mp.w, mp.f, a.Title, a.Evidence, float64(a.Count))
	if err != nil {
		return nil, err
	}
	treatedPin, err := mp.w.Read(mp.ctx, id)
	if err != nil {
		return nil, err
	}
	treated := memo.NewNumber(treatedPin, memo.UnitCount)
	if n := float64(home.Treated(a.Count, a.Holdout)); n != treated.Value {
		p, err := mp.w.Derived(mp.ctx, "records treated by "+a.Title, fmt.Sprintf("%d records less the %.0f%% control group", a.Count, 100*a.Holdout), []string{id}, n)
		if err != nil {
			return nil, err
		}
		treated = memo.NewNumber(p, memo.UnitCount)
	}
	out := &memo.Action{ID: a.ID, Title: a.Title, Unit: a.Unit, Kind: a.Kind, Treated: treated, Holdout: a.Holdout > 0, Blocked: portfolio.Blocked(a)}
	if a.Chance != nil {
		out.Chance = mp.job("chance of each record of "+a.Title, "chance of the action's records", *a.Chance, memo.UnitShare)
	}
	for _, b := range mp.bands {
		if a.Chance != nil && math.Abs(b.Rate.Value-*a.Chance) < bandMatch && a.Decider == brain.DeciderRule {
			band := b
			band.Rate = out.Chance
			out.Band = &band
		}
	}
	return out, mp.err
}

func (s *Server) memoReadout(ctx context.Context, mp memoPins, a *home.Action) *memo.Readout {
	if a.Holdout <= 0 || a.ProgramID == "" {
		return nil
	}
	got, err := s.GetProgramReadout(ctx, gen.GetProgramReadoutRequestObject{Id: a.ProgramID})
	r, ok := got.(gen.GetProgramReadout200JSONResponse)
	if err != nil || !ok || r.Uplift == nil || r.Status != "ok" || len(r.Uplift.Ci95) != 2 {
		return nil
	}
	uplift, ci := r.Uplift, r.Uplift.Ci95
	return &memo.Readout{From: r.Window.From, To: r.Window.To, Simulated: r.Replayed,
		Uplift: mp.job("uplift of "+a.Title, "readout uplift against the control group", uplift.Abs, memo.UnitShare),
		Low:    mp.job("low end of the uplift of "+a.Title, "readout 95% interval, low end", ci[0], memo.UnitShare),
		High:   mp.job("high end of the uplift of "+a.Title, "readout 95% interval, high end", ci[1], memo.UnitShare)}
}

func topBand(bands []memo.Band) int {
	top := -1
	for i := range bands {
		if top < 0 || bands[i].Rate.Value > bands[top].Rate.Value {
			top = i
		}
	}
	return top
}

// describePeriod says which records the expected count covers: the data period, and for the watch the open orders as of the last order date.
func describePeriod(f home.Family, a *home.Action) (period, asOf string) {
	from, to, ok := home.SpanDates(f)
	if !ok {
		return "", ""
	}
	period = fmt.Sprintf("Data from %s to %s.", from, to)
	if a != nil && a.ID == home.ActionWatchLate {
		return period + fmt.Sprintf(" Open orders: placed in the %d days before %s, the last order date in the data, and not delivered by then.", home.OpenDays, to), "open as of " + to
	}
	return period, ""
}
