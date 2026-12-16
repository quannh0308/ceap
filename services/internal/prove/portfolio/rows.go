package portfolio

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/models/health"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/prove/memo"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// Learned makes the row of one model CEAP learned on a family, with its actions and the pins of what is at stake.
func Learned(ctx context.Context, p Pinner, family string, reads []pin.Read, m *brain.Model, actions []home.Action) (Row, error) {
	r := Row{Ref: m.Name + "@" + family, Name: m.Name, Path: PathLearned, Family: family, Version: m.Version, Outcome: m.Name,
		Decider: deciderOf(m), Drives: []Drive{}, Health: Health{State: NotMonitored, Reason: health.NotYet},
		Link: "/data/" + family + "/brain"}
	failed := FailedChecks(m.Trust)
	r.Trust = Trust{Trusted: len(failed) == 0, Flags: failed}
	if len(failed) > 0 {
		r.Health = Health{State: Attention, Reason: "The newest version failed its label checks."}
	}
	var used *home.Action
	for i := range actions {
		if brain.UsesModel(&actions[i], m) {
			a := &actions[i]
			r.Drives = append(r.Drives, Drive{ID: a.ID, Title: a.Title, State: a.State, Blocked: Blocked(a)})
			used = cmpAction(used, a)
		}
	}
	stake, err := buildStake(ctx, p, family, reads, used)
	if err != nil {
		return Row{}, err
	}
	r.AtStake, r.Verdict = stake, describeLearned(m, used, failed, brain.UseOf(m, actions))
	return r, nil
}

func cmpAction(old, a *home.Action) *home.Action {
	if old == nil || (a.ExpectedValue != nil && (old.ExpectedValue == nil || *a.ExpectedValue > *old.ExpectedValue)) {
		return a
	}
	return old
}

func deciderOf(m *brain.Model) string {
	switch d := brain.DeciderOf(m); {
	case d != "":
		return d
	case m.State == "champion":
		return brain.DeciderModel
	case m.State == "rejected":
		return brain.DeciderRule
	}
	return "none"
}

func describeLearned(m *brain.Model, a *home.Action, failed []string, use brain.Use) string {
	gain := 0.0
	if m.GainAtTop != nil {
		gain = *m.GainAtTop
	}
	switch {
	case len(failed) > 0:
		return fmt.Sprintf("Not trusted yet: version %d failed its label checks (the health badge says which).", m.Version)
	case deciderOf(m) == brain.DeciderRule && a == nil:
		return "The rule decides, and no action uses it yet."
	case deciderOf(m) == brain.DeciderRule && gain < 0:
		return use.Text + " The model finds fewer outcomes than the rule."
	case deciderOf(m) == brain.DeciderRule:
		return fmt.Sprintf("%s The model finds %s more than the rule (a relative gain), and the bar is 10%%.", use.Text, percentText(gain))
	case a != nil && Blocked(a) != "":
		return fmt.Sprintf("Not in use: its action is blocked (%s). The model is %s better than the rule.", Blocked(a), percentText(gain))
	case a == nil:
		return fmt.Sprintf("Champion: %s better than the rule, and no action uses it yet.", percentText(gain))
	}
	return fmt.Sprintf("In use: %s better than the rule.", percentText(gain))
}

func buildStake(ctx context.Context, p Pinner, family string, reads []pin.Read, a *home.Action) (AtStake, error) {
	switch {
	case a == nil:
		return AtStake{Unit: "outcomes", Text: noActionReason}, nil
	case Blocked(a) != "":
		zero := 0.0
		return AtStake{Value: &zero, Unit: a.OutcomeUnit, Text: "0: the action is blocked, " + Blocked(a)}, nil
	case a.ExpectedValue == nil:
		return AtStake{Unit: "outcomes", Text: "Not counted: the action has no expected outcomes."}, nil
	}
	ev, err := p.Job(ctx, a.OutcomeUnit+" expected from "+a.Title, "home", family, "expected outcomes of the action "+a.Title, reads,
		map[string]string{"family": family, "action": a.ID, "model": a.Model}, *a.ExpectedValue)
	if err != nil {
		return AtStake{}, err
	}
	days := WindowDays(a)
	week := *a.ExpectedValue / float64(days) * DaysInWeek
	if days == DefaultWindow {
		wp, err := p.Derived(ctx, a.OutcomeUnit+" per week of "+a.Title, fmt.Sprintf("expected outcomes of one weekly run / %d days × 7", days), []string{ev.ID}, week)
		if err != nil {
			return AtStake{}, err
		}
		return AtStake{Value: &week, Unit: a.OutcomeUnit, Pin: wp.ID, Text: perWeekText(week, a.OutcomeUnit)}, nil
	}
	formula, err := watchFormula(ctx, p, family, reads, a, ev.ID)
	if err != nil {
		return AtStake{}, err
	}
	text := fmt.Sprintf("about %s %s in the %s %s open now, one %d-day window (about %s a week): %s", memo.FormatValue(*a.ExpectedValue, memo.UnitCount), a.OutcomeUnit, home.FormatCount(a.Count), a.Unit, days,
		strings.TrimSuffix(fmt.Sprintf("%.1f", week), ".0"), formula.text)
	return AtStake{Value: &week, Unit: a.OutcomeUnit, Pin: formula.pin, Text: text}, nil
}

type stakeFormula struct{ text, pin string }

// watchFormula pins the expected outcomes of the watch as the orders it reaches times their average chance, both from the newest learn run.
func watchFormula(ctx context.Context, p Pinner, family string, reads []pin.Read, a *home.Action, evID string) (stakeFormula, error) {
	if a.Chance == nil {
		return stakeFormula{text: "the expected outcomes of the newest learn run", pin: evID}, nil
	}
	treated := home.Treated(a.Count, a.Holdout)
	reach := home.FormatCount(treated) + " " + a.Unit
	if treated != a.Count {
		reach += " outside the comparison group"
	}
	params := map[string]string{"family": family, "action": a.ID, "model": a.Model}
	chance, err := p.Job(ctx, "average chance of the outcome on the "+a.Unit+" of "+a.Title, "home", family,
		"mean chance of the "+a.Unit+" above the top cut, from the newest learn run", reads, params, *a.Chance)
	if err != nil {
		return stakeFormula{}, err
	}
	text := fmt.Sprintf("%s × %.1f%% average chance of the outcome", reach, 100**a.Chance)
	d, err := p.Derived(ctx, a.OutcomeUnit+" in the "+a.Unit+" open now of "+a.Title, text, []string{evID, chance.ID}, *a.ExpectedValue)
	return stakeFormula{text: text, pin: d.ID}, err
}

// Program makes the row of a model that ranks a program's records.
func Program(programID string, view registry.View) Row {
	r := Row{Ref: view.Name, Name: view.Name, Path: PathProgram, Program: programID, Outcome: "ranks the records of " + programID,
		Drives: []Drive{{ID: programID, Title: "program " + programID, State: "ranks"}}, Health: Health{State: NotMonitored, Reason: health.NotYet},
		Link: "/programs/" + programID, Decider: "none"}
	newest := newestVersion(view)
	failed := []string{}
	if newest != nil {
		r.Version = newest.Version
		failed = FailedChecks([]byte(newest.Trust))
	}
	flags := append([]string{"simulated answers: the answers it learned from are replayed, not real"}, failed...)
	r.Trust = Trust{Trusted: false, Flags: flags}
	r.AtStake = AtStake{Unit: "outcomes", Text: "Not counted: simulated answers"}
	switch {
	case len(failed) > 0:
		r.Health = Health{State: Attention, Reason: "Version " + strconv.Itoa(newest.Version) + " failed its label checks: " + failed[0] + "."}
		r.Verdict = fmt.Sprintf("Not trusted yet: it learned from simulated answers, and version %d failed its label checks (the health badge says which).", newest.Version)
	case view.Champion != nil:
		r.Decider = brain.DeciderModel
		r.Verdict = fmt.Sprintf("In use for %s, but not trusted yet: it learned from simulated answers.", programID)
	default:
		r.Verdict = "No version is in use yet."
	}
	return r
}

func newestVersion(view registry.View) *registry.Version {
	var out *registry.Version
	for i := range view.Versions {
		if out == nil || view.Versions[i].Version > out.Version {
			out = &view.Versions[i]
		}
	}
	return out
}
