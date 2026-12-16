package pipeline

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/pin"
	"github.com/quannh0308/ceap/services/internal/understand/brain"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

const (
	stateChampion = "champion"
	stateRejected = "rejected"
	stateNoLabels = "no_labels"
)

func (r *reader) framing(s Step) Card {
	models := len(r.in.Brain.Models)
	goals := r.job(nameFor(r.in.Goals, "goal in the brief", "goals in the brief"), "brief", r.in.Facts.Family.ID, "goals", nil, float64(r.in.Goals), "count")
	text := "Your brief sets " + plural(r.in.Goals, "goal", "goals") + "."
	if r.in.Mode == "data_only" {
		text = "No brief yet: CEAP set its goals from the data alone."
	}
	if r.in.Goals == 0 && models == 0 {
		return card(s, NotRun, "No goal yet.", "Write a short brief, or press Learn on What CEAP learned.", goals)
	}
	if models == 0 || r.onlyRouted() {
		return card(s, Done, text, "", append([]Count{goals}, r.routed()...)...)
	}
	outcomes := r.job(nameFor(models, "outcome CEAP set out to learn", "outcomes CEAP set out to learn"), "brain", r.in.Brain.LearnedAt, "outcomes", r.brainReads(), float64(models), "count")
	return card(s, Done, text, "", goals, outcomes)
}

func (r *reader) ingest(s Step) Card {
	var rows []Count
	var total int64
	for _, m := range r.in.Facts.Family.Members {
		read := []pin.Read{{Dataset: m.Dataset, Version: m.Version}}
		if id, ok := r.in.RowPins[m.Dataset]; ok {
			rows = append(rows, Count{Label: "rows of " + m.Dataset, Value: float64(m.Rows), Unit: "count", Pin: id})
		} else {
			rows = append(rows, r.job("rows of "+m.Dataset, "ingest", fmt.Sprintf("%s@%d", m.Dataset, m.Version), "rows", read, float64(m.Rows), "count"))
		}
		total += m.Rows
	}
	n := len(rows)
	tables := r.derived(nameFor(n, "table ready", "tables ready"), fmt.Sprintf("count of the tables with a row count: %d", n), rows, float64(n), "count")
	sum := r.derived(nameFor(int(total), "row", "rows"), sumFormula(rows, float64(total), "the rows of each table"), rows, float64(total), "count")
	text := fmt.Sprintf("%s ready, %s.", plural(n, "table", "tables"), plural(int(total), "row", "rows"))
	return card(s, Done, text, "", tables, sum)
}

func (r *reader) eda(s Step) Card {
	cols := 0
	for _, m := range r.in.Facts.Family.Members {
		cols += len(m.Columns)
	}
	profiled := r.job(nameFor(cols, "column profiled", "columns profiled"), "profile", r.runID(), "columns profiled", r.reads(), float64(cols), "count")
	findings := r.job(nameFor(r.in.Findings, "check failed", "checks failed"), "checks", r.runID(), "checks that failed", r.reads(), float64(r.in.Findings), "count")
	complete := r.completeness()
	if cols == 0 {
		return card(s, NotRun, "No profile yet.", "Wait for the profile to finish.", profiled)
	}
	text := fmt.Sprintf("%s profiled, %s.", plural(cols, "column", "columns"), plural(r.in.Findings, "check failed", "checks failed"))
	return card(s, Done, text, "", profiled, findings, complete)
}

func (r *reader) completeness() Count {
	return r.job("of records complete", "profile", r.runID(), "share of filled cells in columns with a role", r.reads(), home.Completeness(r.in.Facts.Family), "share")
}

func (r *reader) clean(s Step) Card {
	issues := r.in.Facts.Issues
	masked := 0
	for _, m := range r.in.Facts.Family.Members {
		for i := range m.Columns {
			if strings.HasSuffix(m.Columns[i].Name, dataset.HashSuffix) {
				masked++
			}
		}
	}
	personal := r.job(nameFor(masked, "personal column masked", "personal columns masked"), "ingest", r.runID(), "personal columns masked", r.reads(), float64(masked), "count")
	if len(issues) == 0 {
		return card(s, Done, "No open quality issue. "+plural(masked, "personal column is", "personal columns are")+" masked.", "", personal)
	}
	top := issues[0]
	worst := r.job(top.Label, "rollup", r.runID(), "the largest quality issue: "+strings.ToLower(top.Label), r.reads(), float64(top.Count), top.Unit)
	open := IssuesCount(r, len(issues))
	shown := ""
	if len(issues) > home.MaxIssues {
		shown = fmt.Sprintf("; Quality lists the %d largest", home.MaxIssues)
	}
	text := fmt.Sprintf("%s open%s. The largest: %s %s, %s.", plural(len(issues), "quality issue", "quality issues"), shown, home.FormatCount(top.Count), top.Unit, strings.ToLower(top.Label))
	counts := []Count{worst, open}
	if masked > 0 {
		counts = append(counts, personal)
	}
	return card(s, Attention, text, "Open Quality to see each issue and who can fix it.", counts...)
}

func (r *reader) insights(s Step) Card {
	facts := len(r.in.Facts.Questions)
	can := countAnswers(r.in.Facts.Answers, func(a *packs.Answer) bool { return a.State == packs.StateCanLearn })
	mined := r.job(nameFor(facts, "fact mined", "facts mined"), "mine", r.runID(), "facts mined", r.reads(), float64(facts), "count")
	if facts == 0 {
		return card(s, NotRun, "No facts mined yet.", "CEAP mines facts after the checks; open Summary later.", mined)
	}
	if can == 0 {
		return card(s, Done, plural(facts, "fact", "facts")+" mined from the data.", "", mined)
	}
	answers := r.job(nameFor(can, "question your data can answer", "questions your data can answer"), "mine", r.runID(), "questions it can answer", r.reads(), float64(can), "count")
	return card(s, Done, plural(facts, "fact", "facts")+" mined from the data.", "", mined, answers)
}

func (r *reader) labels(s Step) Card {
	if c, ok := r.brainNotReady(s); ok {
		return c
	}
	learned := r.models(func(m *brain.Model) bool { return m.State != stateNoLabels })
	passed := r.models(func(m *brain.Model) bool { return m.State == stateChampion || m.State == stateRejected })
	outcomes := r.brainCount("outcomes with labels", "labelled outcomes", len(learned))
	features := r.brainCount("features", "features", r.features())
	checks := r.derived("label checks passed", fmt.Sprintf("outcomes that passed every label check, of %d", len(learned)), []Count{outcomes}, float64(len(passed)), "count")
	counts := append([]Count{outcomes, features, checks}, r.routed()...)
	text := fmt.Sprintf("%s with labels and %s; %d of %d passed every label check.", plural(len(learned), "outcome", "outcomes"), plural(r.features(), "feature", "features"), len(passed), len(learned))
	if len(passed) < len(learned) {
		return card(s, Attention, text, "Open What CEAP learned to see which label check failed and why.", counts...)
	}
	return card(s, Done, text, "", counts...)
}

func (r *reader) baseline(s Step) Card {
	if c, ok := r.brainNotReady(s); ok {
		return c
	}
	tested := len(r.models(func(m *brain.Model) bool { return m.State == stateChampion || m.State == stateRejected }))
	won := len(r.models(func(m *brain.Model) bool { return m.State == stateChampion }))
	all := r.brainCount(nameFor(tested, "model tested", "models tested"), "models tested against the rule", tested)
	champions := r.derived(nameFor(won, "champion", "champions"), fmt.Sprintf("tested models that beat the rule: %d of %d", won, tested), []Count{all}, float64(won), "count")
	lost := r.derived(nameFor(tested-won, "lost to the rule", "lost to the rule"), fmt.Sprintf("tested models that did not beat the rule, so the rule decides there: %d of %d", tested-won, tested), []Count{all}, float64(tested-won), "count")
	text := fmt.Sprintf("%s tested: %d %s, %d lost to the rule (the rule decides there).", plural(tested, "model", "models"), won, nameFor(won, "is a champion", "are champions"), tested-won)
	return card(s, Done, text, "", all, champions, lost)
}

func (r *reader) policy(s Step) Card {
	all := r.in.Actions
	running := filterActions(all, home.StateRunning)
	blocked := filterActions(all, home.StateBlocked)
	ranked := r.job(nameFor(len(all), "action ranked", "actions ranked"), "home", r.runID(), "actions ranked", r.reads(), float64(len(all)), "count")
	run := r.derived(nameFor(len(running), "action running", "actions running"), fmt.Sprintf("ranked actions in state running: %d of %d", len(running), len(all)), []Count{ranked}, float64(len(running)), "count")
	wait := r.derived(nameFor(len(blocked), "action blocked", "actions blocked"), fmt.Sprintf("ranked actions in state blocked: %d of %d", len(blocked), len(all)), []Count{ranked}, float64(len(blocked)), "count")
	switch {
	case len(blocked) > 0:
		text := fmt.Sprintf("%s ranked; %d running, %d blocked: %s.", plural(len(all), "action", "actions"), len(running), len(blocked), strings.TrimSuffix(blocked[0].Blocked, "."))
		return card(s, Attention, text, "Fix what blocks them, or start an action that can run.", ranked, wait, run)
	case len(running) > 0:
		text := fmt.Sprintf("%s ranked; %d running.", plural(len(all), "action", "actions"), len(running))
		return card(s, Done, text, "", ranked, run, wait)
	}
	return card(s, NotRun, plural(len(all), "action", "actions")+" ranked; none started.", "Start the top action on Actions.", ranked)
}

func (r *reader) brainNotReady(s Step) (Card, bool) {
	b := r.in.Brain
	switch {
	case r.onlyRouted():
		return r.routedOnly(s), true
	case !r.in.Learned:
		return card(s, NotRun, "CEAP has not learned from this family yet.", "Press Learn on What CEAP learned."), true
	case b.Status == brain.StateLearning:
		return card(s, NotRun, "Learning now.", "Wait for the run to finish."), true
	case b.Error != "":
		return card(s, Failed, "The last learn run failed: "+b.Error, "Press Learn again on What CEAP learned."), true
	}
	return Card{}, false
}

// IssuesCount pins the number of open quality issues; Home and Pipeline show the same pin.
func IssuesCount(r *reader, n int) Count {
	return r.job(nameFor(n, "quality issue open", "quality issues open"), "checks", r.runID(), "open quality issues", r.reads(), float64(n), "count")
}

func (r *reader) brainCount(label, output string, n int) Count {
	return r.job(label, "brain", r.in.Brain.LearnedAt, output, r.brainReads(), float64(n), "count")
}

// routedOnly is a step whose outcomes all go to an app or are refused: that is a result, not missing work.
func (r *reader) routedOnly(s Step) Card {
	var via, refused []string
	answers := r.routedAnswers()
	for i := range answers {
		a := &answers[i]
		if a.State == packs.StateRefused {
			refused = append(refused, strings.ReplaceAll(a.Name, "-", " "))
		} else {
			via = append(via, strings.ReplaceAll(a.Name, "-", " ")+" ("+packs.AppTitle(a.App)+")")
		}
	}
	text := "CEAP builds no labels or features here"
	if s.Number == 6 {
		text = "Not CEAP's to learn, so CEAP compares no baseline and no model"
	}
	if len(via) > 0 {
		text += ": an app learns " + strings.Join(via, ", ")
	}
	if len(refused) > 0 {
		text += "; refused, because it cannot be tested fairly: " + strings.Join(refused, ", ")
	}
	if s.Number == 6 {
		apps := r.job(nameFor(len(via), "app that learns here", "apps that learn here"), "packs", r.runID(), "apps that learn an outcome of this family", r.reads(), float64(len(via)), "count")
		models := r.job("CEAP models", "brain", r.runID(), "models CEAP trained here", r.reads(), 0, "count")
		return card(s, Routed, text+".", "", apps, models)
	}
	return card(s, Routed, text+".", "", r.routed()...)
}

func (r *reader) onlyRouted() bool {
	return len(r.routedAnswers()) > 0 && len(r.models(func(m *brain.Model) bool { return m.State != stateNoLabels })) == 0
}

func (r *reader) routedAnswers() []packs.Answer {
	var out []packs.Answer
	for i := range r.in.Facts.Answers {
		if a := &r.in.Facts.Answers[i]; (a.State == packs.StateCanLearn && a.Via == packs.ViaApp) || a.State == packs.StateRefused {
			out = append(out, *a)
		}
	}
	return out
}

func (r *reader) routed() []Count {
	answers := r.in.Facts.Answers
	via := countAnswers(answers, func(a *packs.Answer) bool { return a.State == packs.StateCanLearn && a.Via == packs.ViaApp })
	refused := countAnswers(answers, func(a *packs.Answer) bool { return a.State == packs.StateRefused })
	var out []Count
	if via > 0 {
		out = append(out, r.job(nameFor(via, "outcome an app learns", "outcomes an app learns"), "mine", r.runID(), "outcomes an app learns", r.reads(), float64(via), "count"))
	}
	if refused > 0 {
		out = append(out, r.job(nameFor(refused, "outcome CEAP refused to learn", "outcomes CEAP refused to learn"), "mine", r.runID(), "outcomes CEAP refused to learn", r.reads(), float64(refused), "count"))
	}
	return out
}

func (r *reader) models(keep func(m *brain.Model) bool) []*brain.Model {
	var out []*brain.Model
	for i := range r.in.Brain.Models {
		if m := &r.in.Brain.Models[i]; keep(m) {
			out = append(out, m)
		}
	}
	return out
}

func (r *reader) features() int {
	for i := range r.in.Brain.Models {
		if rec, ok := readRecipe(r.in.Brain.Models[i].Recipe); ok {
			return len(rec.Features)
		}
	}
	return 0
}

func (r *reader) brainReads() []pin.Read {
	for i := range r.in.Brain.Models {
		if rec, ok := readRecipe(r.in.Brain.Models[i].Recipe); ok && len(rec.Data) > 0 {
			return rec.Data
		}
	}
	return r.reads()
}

// Recipe is the part of a model's training recipe that lineage reads.
type Recipe struct {
	Data     []pin.Read `json:"data"`
	Features []string   `json:"features"`
}

func readRecipe(raw json.RawMessage) (Recipe, bool) {
	var rec Recipe
	if len(raw) == 0 || json.Unmarshal(raw, &rec) != nil {
		return Recipe{}, false
	}
	return rec, len(rec.Features) > 0 || len(rec.Data) > 0
}

func countAnswers(all []packs.Answer, keep func(*packs.Answer) bool) int {
	n := 0
	for i := range all {
		if keep(&all[i]) {
			n++
		}
	}
	return n
}

func filterActions(all []home.Action, state string) []home.Action {
	return slices.DeleteFunc(slices.Clone(all), func(a home.Action) bool { return a.State != state })
}
