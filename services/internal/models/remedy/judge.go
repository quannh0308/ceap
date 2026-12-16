package remedy

import (
	"fmt"

	"github.com/quannh0308/ceap/services/internal/models/health"
)

// Next is the next step for one model, in plain words: the rung the ladder picks, or why none is needed.
func Next(f Facts, d Decision, rows []Row) string {
	if f.Proposal != nil && f.Proposal.State == "waiting" && f.Proposal.Version > f.Champion {
		p := f.Proposal
		return fmt.Sprintf("Accept the retrain proposal: version %d beat the champion, version %d, on its own test split (AUC %.3f against %.3f).", p.Version, p.Current, p.AUC, p.CurrentAUC)
	}
	if f.Attention != "" {
		return f.Attention
	}
	if d.Rung == None {
		return restText(f.Health)
	}
	name := Names[d.Rung]
	switch {
	case d.Action == ActRun && d.Rung == RuleDecides:
		return "CEAP lets the rule decide: it beats the champion on new labels."
	case d.Rung == Retrain && f.Path == PathBrain && f.Champion == 0:
		return fmt.Sprintf("CEAP learns it again at the next weekly relearn, Monday 03:00 UTC, because %s. %s", Triggers(d), NoChampionNote)
	case d.Rung == Retrain && (d.Action == ActRun || len(rows) > d.Rung && rows[d.Rung].Gate == GateNotRun):
		return fmt.Sprintf("CEAP retrains it with replay at the next weekly relearn, Monday 03:00 UTC, because %s.%s", Triggers(d), waitNote(f.Mode))
	case d.Action == ActRun:
		return fmt.Sprintf("CEAP runs rung %d, %s, on its own within its cap.", d.Rung, lower(name))
	case d.Rung == FixFeatures && Accepted(f.Events, FixFeatures):
		return acceptedFixText(f.Gaps)
	case d.Rung == FixFeatures:
		return fixText(f.Gaps)
	case d.Rung == NewModel:
		return "Plan a new model: the retrain and the feature fix both failed their gates."
	case d.Capped:
		return fmt.Sprintf("%s waits for you: %s.", name, d.Reason)
	case rows[d.Rung].Gate == GatePassed:
		return fmt.Sprintf("Accept rung %d, %s: its gate passed.", d.Rung, lower(name))
	}
	return fmt.Sprintf("Rung %d, %s, fits (%s), but its gate has not passed yet. %s", d.Rung, lower(name), Triggers(d), rows[d.Rung].Detail)
}

// Triggers is the trigger part of a decision's reason.
func Triggers(d Decision) string {
	for i := 0; i < len(d.Reason); i++ {
		if d.Reason[i] == ';' {
			return d.Reason[:i]
		}
	}
	return d.Reason
}

func waitNote(mode string) string {
	if mode == Auto {
		return " If it passes its gate, it becomes the champion."
	}
	return " If it passes its gate, it waits for you."
}

func lower(s string) string {
	if s == "" {
		return s
	}
	return string(s[0]+'a'-'A') + s[1:]
}

func restText(r *health.Record) string {
	switch {
	case r == nil:
		return "Nothing to repair yet: the first health check runs on the next data version."
	case r.State == health.Healthy:
		return fmt.Sprintf("Nothing to do: the model is healthy on data version %d.", r.DataVersion)
	}
	return fmt.Sprintf("No repair yet: no rung's trigger holds on data version %d. CEAP checks again on the next data version.", r.DataVersion)
}

// NoChampionNote says what the weekly relearn does for a model with no champion, in every mode but off.
const NoChampionNote = "With no champion yet, nothing waits for your Accept: a version that passes the champion bar becomes the champion, in propose and in auto mode."

// builtFrom names the columns a derived feature is built from, so a feature fix names what to check.
var builtFrom = map[string]string{
	"days_late":        "the delivery date and the promised date",
	"days_to_delivery": "the purchase date and the delivery date",
}

func fixText(g *Gaps) string {
	if g == nil || len(g.Features) == 0 {
		return "Review a feature fix: the retrain failed its gate."
	}
	return "Review a feature fix for " + fixSubject(g) + " A person accepts it; CEAP changes no model."
}

func acceptedFixText(g *Gaps) string {
	if g == nil || len(g.Features) == 0 {
		return "A person accepted the feature fix. The data owner changes how the feature is built; CEAP learns again at the next weekly relearn, and What ran shows it. CEAP changes no model until then."
	}
	return "A person accepted the feature fix for " + fixSubject(g) + " The data owner changes how it is built; CEAP learns again at the next weekly relearn, and What ran shows it. CEAP changes no model until then."
}

// fixSubject names the top feature by drift impact, its PSI, what it is built from, the other drifted features and the slice with the most error.
func fixSubject(g *Gaps) string {
	top := g.Features[0]
	out := fmt.Sprintf("%s: PSI %.3f, %.0f%% of the drift impact.", lower(health.LabelOf(top.Feature)), top.PSI, 100*top.Impact)
	if from := builtFrom[top.Feature]; from != "" {
		out += " It is built from " + from + "."
	}
	for _, f := range g.Features[1:] {
		if f.PSI > top.PSI {
			out += fmt.Sprintf(" %s moved more (PSI %.3f)", health.LabelOf(f.Feature), f.PSI)
			if from := builtFrom[f.Feature]; from != "" {
				out += "; it is built from " + from
			}
			out += "."
			break
		}
	}
	if len(g.Confirmed) > 0 {
		c := g.Confirmed[0]
		out += fmt.Sprintf(" The error comes most from %s = %s.", lower(health.LabelOf(c.Feature)), c.Value)
	}
	return out
}

// AutoRollback says whether the previous champion beat the change on enough labelled shadow records.
func AutoRollback(f Facts) (rollBack bool, why string) {
	if f.Repurchase() {
		return false, "No automatic roll back: repurchase labels arrive after 180 days, so a person rolls it back."
	}
	since, ok := lastChange(f.Events)
	if !ok || f.Health == nil || f.Previous == 0 {
		return false, "No change to judge yet."
	}
	n, newest := 0, (*health.Point)(nil)
	for i := range f.Health.Shadow.Points {
		p := &f.Health.Shadow.Points[i]
		if p.DataVersion <= since || p.DataVersion > since+MaxVersions || p.ChallengerVersion == nil || *p.ChallengerVersion != f.Previous {
			continue
		}
		n += p.Records
		newest = p
	}
	if n < MinShadow || newest == nil {
		return false, fmt.Sprintf("Not judged yet: %d of %d newly labelled shadow records within %d data versions.", n, MinShadow, MaxVersions)
	}
	if newest.Gap != nil && newest.Gap.Low > 0 {
		return true, fmt.Sprintf("The previous champion, version %d, beat the change on %d labelled shadow records (AUC gap %.3f to %.3f), so CEAP rolled back.", f.Previous, n, newest.Gap.Low, newest.Gap.High)
	}
	return false, fmt.Sprintf("Judged on %d labelled shadow records: the change holds.", n)
}

func lastChange(events []Event) (int, bool) {
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Rung == Retrain && (e.Action == "applied" || e.Action == "accepted") && e.DataVersion > 0 {
			return e.DataVersion, true
		}
	}
	return 0, false
}
