package remedy

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/health"
)

const (
	GatePassed  = "passed"
	GateFailed  = "failed"
	GateNotRun  = "not_run"
	GatePerson  = "person"
	MinShadow   = 500
	MaxVersions = 3
	RetrainUSD  = 0.06
)

// Facts is everything the API read for one model; the view functions read nothing themselves.
type Facts struct {
	Ref, Path, Decider, Mode string
	Health                   *health.Record
	Gaps                     *Gaps
	Drivers                  map[string]float64
	Events                   []Event
	Proposal                 *Proposal
	Spent                    [6]float64
	Champion, Previous       int
	Override                 *Override
	Attention                string
	Now                      time.Time
}

// Row is one rung of the ladder as the Remedies view shows it.
type Row struct {
	Rung                      int
	Name                      string
	Applies, Trigger          bool
	TriggerText, Gate, Detail string
	Who                       string
	CostUSD, CapUSD, UsedUSD  float64
	Proposal, Accepted        bool
}

// Repurchase labels arrive after 180 days, so its changes are rolled back by a person only.
func (f Facts) Repurchase() bool { return strings.HasPrefix(f.Ref, "repurchase@") }

// EvidenceOf turns the newest health record, the slice job and the rung 3 history into the triggers.
func EvidenceOf(f Facts) Evidence {
	var e Evidence
	if r := f.Health; r != nil {
		e.ConceptDrift = r.Concept.State == health.Drifted
		e.TopFeature = topDrifted(r, f.Drivers)
		e.TopFeatureDrifted = e.TopFeature != ""
		l := r.Ladder
		e.RuleBeats = l.Rule != nil && l.Rule.Triggered
		if l.Recalibrate != nil {
			e.Calibration, e.RecalibFailed = &l.Recalibrate.Error, l.Recalibrate.Gate == GateFailed
		}
		if l.Retune != nil {
			e.TopRateMove, e.RetuneFailed = &l.Retune.Move, l.Retune.Gate == GateFailed
		}
	}
	if f.Gaps != nil && len(f.Gaps.Features) > 0 {
		e.TopDriftImpact = f.Gaps.Features[0].Impact
	}
	e.RetrainFailed = lastAction(f.Events, Retrain) == "failed"
	return e
}

func topDrifted(r *health.Record, drivers map[string]float64) string {
	names := make([]string, 0, len(drivers))
	for n := range drivers {
		names = append(names, n)
	}
	slices.SortFunc(names, func(a, b string) int {
		if drivers[a] != drivers[b] {
			if drivers[a] > drivers[b] {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	for _, n := range names[:min(3, len(names))] {
		if slices.Contains(r.Flags, "drift:"+n) {
			return n
		}
	}
	return ""
}

// gateActions are the events that carry a gate result; a cap, a roll back or an accept carries none.
var gateActions = map[string]bool{"proposed": true, "applied": true, "failed": true}

func lastAction(events []Event, rung int) string {
	if e := lastGate(events, rung); e != nil {
		return e.Action
	}
	return ""
}

func lastGate(events []Event, rung int) *Event {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Rung == rung && gateActions[events[i].Action] {
			return &events[i]
		}
	}
	return nil
}

// Accepted says whether a person accepted a rung after its trigger last came up.
func Accepted(events []Event, rung int) bool {
	for i := len(events) - 1; i >= 0; i-- {
		switch {
		case events[i].Rung == rung && events[i].Action == "accepted":
			return true
		case events[i].Rung == Retrain && events[i].Action == "failed":
			return false
		}
	}
	return false
}

// RetrainThisWeek says whether a retrain ran or was accepted in the ISO week of now.
func RetrainThisWeek(events []Event, now time.Time) bool {
	y, w := now.UTC().ISOWeek()
	for _, e := range events {
		at, err := time.Parse(time.RFC3339, e.At)
		if err != nil || e.Rung != Retrain || !gateActions[e.Action] {
			continue
		}
		if ey, ew := at.ISOWeek(); ey == y && ew == w {
			return true
		}
	}
	return false
}

// InputOf builds what Decide needs from the facts; the weekly schedule sets weekly.
func InputOf(f Facts, weekly bool) Input {
	e := EvidenceOf(f)
	e.Weekly = weekly
	in := Input{Path: f.Path, Decider: f.Decider, Mode: f.Mode, Evidence: e, SpentUSD: f.Spent, RetrainThisWeek: RetrainThisWeek(f.Events, f.Now)}
	in.EstimateUSD[Retrain] = RetrainUSD
	for _, s := range f.Spent {
		in.FamilySpentUSD += s
	}
	return in
}

// Rows draws all six rungs: whether each applies here, its trigger, its gate and who runs it.
func Rows(f Facts, e Evidence) []Row {
	out := make([]Row, 0, NewModel+1)
	for rung := RuleDecides; rung <= NewModel; rung++ {
		held, why := Triggered(rung, e)
		r := Row{Rung: rung, Name: Names[rung], Applies: Applies(rung, f.Path, f.Decider), Trigger: held, TriggerText: why, CapUSD: CapUSD[rung], UsedUSD: f.Spent[rung]}
		r.Gate, r.Detail = gateOf(f, rung)
		r.Who = whoRuns(rung, f)
		if rung == Retrain {
			r.CostUSD = RetrainUSD
		}
		if !r.Applies {
			r.Detail = notHere(rung, f.Path)
		}
		r.Proposal = r.Applies && r.Gate == GatePassed && waits(f, rung, held)
		r.Accepted = rung >= FixFeatures && Accepted(f.Events, rung)
		out = append(out, r)
	}
	return out
}

func waits(f Facts, rung int, held bool) bool {
	if rung == Retrain {
		return f.Proposal != nil && f.Proposal.State == "waiting"
	}
	return rung > RuleDecides && rung < Retrain && f.Mode != Auto && held
}

func notHere(rung int, path string) string {
	switch {
	case path == PathProgram && rung == RuleDecides:
		return "Not on the response model path: no rule baseline is in use there."
	case path == PathProgram:
		return "Not on the response model path: it serves raw scores."
	case rung == RuleDecides:
		return "The rule decides already."
	}
	return "Not while the rule decides: the rule's band rates are what it serves."
}

func whoRuns(rung int, f Facts) string {
	mode := f.Mode
	switch {
	case mode == Off:
		return "nobody: the mode is off"
	case rung == RuleDecides:
		return "CEAP, in propose and auto"
	case rung >= FixFeatures:
		return "a person"
	case rung == Retrain && f.Path == PathBrain && f.Champion == 0:
		return "the weekly relearn; with no champion yet, a version that passes the champion bar becomes the champion"
	case rung == Retrain && mode == Auto:
		return "the weekly relearn, within its cap; a passed gate makes it the champion"
	case rung == Retrain:
		return "the weekly relearn; a passed gate waits for a person"
	case mode == Auto:
		return "CEAP, within its cap"
	}
	return "a person accepts the proposal"
}

func gateOf(f Facts, rung int) (state, detail string) {
	var l health.Ladder
	if f.Health != nil {
		l = f.Health.Ladder
	}
	switch rung {
	case RuleDecides:
		return ruleGate(l.Rule)
	case Recalibrate:
		return calibGate(l.Recalibrate)
	case Retune:
		return tuneGate(l.Retune)
	case Retrain:
		return retrainGate(f.Proposal, f.Events)
	}
	return GatePerson, "A person reviews and accepts; it changes no model on its own."
}

func ruleGate(g *health.RuleGate) (state, detail string) {
	if g == nil {
		return GateNotRun, "Measured on new labels only; there are not enough yet."
	}
	text := fmt.Sprintf("The rule finds %+.1f%% of the champion's positives in the top 10%% (%+.1f%% to %+.1f%%).", 100*g.Gain, 100*g.Low, 100*g.High)
	if g.Triggered {
		return GatePassed, text + " The lower bound is above 0, so the rule wins."
	}
	return GateFailed, text + " The lower bound is not above 0, so the champion stays."
}

func calibGate(g *health.CalibGate) (state, detail string) {
	if g == nil {
		return GateNotRun, "Measured on new labels only; there are not enough yet."
	}
	head := fmt.Sprintf("Calibration error %.3f on the new labels.", g.Error)
	if g.Gate == GateNotRun || g.Gate == "" {
		return GateNotRun, head + " " + g.Why + "."
	}
	return g.Gate, fmt.Sprintf("%s A new map fitted on the oldest 70%% gives %.3f against %.3f on the newest 30%%; the gain is %.3f to %.3f.", head, g.New, g.Current, g.Low, g.High)
}

func tuneGate(g *health.TuneGate) (state, detail string) {
	if g == nil {
		return GateNotRun, "Measured on new labels only; there are not enough yet."
	}
	head := fmt.Sprintf("The top 10%% held %.1f%% positives on the test set and %.1f%% on the new labels (a move of %.0f%%).", 100*g.TestRate, 100*g.NewRate, 100*g.Move)
	if g.Gate == GateNotRun || g.Gate == "" {
		return GateNotRun, head + " " + g.Why + "."
	}
	return g.Gate, fmt.Sprintf("%s A cut of %.4f picked on the oldest 70%% against today's %.4f changes the positive rate by %+.3f to %+.3f on the newest 30%%.", head, g.NewCut, g.OldCut, g.Low, g.High)
}

func retrainGate(p *Proposal, events []Event) (state, detail string) {
	if e := lastGate(events, Retrain); e != nil {
		if e.Action == "failed" {
			return GateFailed, e.Text
		}
		return GatePassed, e.Text
	}
	if p != nil && p.State == "capped" {
		return GateNotRun, "The retrain waits: " + p.Reason + "."
	}
	return GateNotRun, "Runs with the weekly relearn, each Monday at 03:00 UTC."
}
