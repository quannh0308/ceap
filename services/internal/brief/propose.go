package brief

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/brain"
	"github.com/quannh0308/ceap/services/internal/home"
)

const (
	MaxQuestions = 3
	SmallSample  = 500

	ProposalOpen     = "open"
	ProposalAccepted = "accepted"
	ProposalEdited   = "edited"
	ProposalRejected = "rejected"

	DecideAccept = "accept"
	DecideEdit   = "edit"
	DecideReject = "reject"

	DeciderModel = "model"
	DeciderRule  = "rule"
	DeciderNone  = "none"
)

// Seen is one thing CEAP saw, with where it came from.
type Seen struct {
	Text   string `json:"text"`
	Source string `json:"source"`
}

// Step is one action a proposal would run.
type Step struct {
	ID, Title, Kind, Unit, Cadence, State string
	Count                                 int64
}

// Expected is the result a proposal expects and who decides the ranking.
type Expected struct {
	Decider string
	Value   *float64
	Noun    string
	Text    string
}

// Limit is one limit of the brief and whether CEAP can enforce it.
type Limit struct {
	Text, Setting, Value, Reason string
	Enforced                     bool
}

// Decision is one person's accept, edit or reject of a proposal.
type Decision struct {
	Decision string    `json:"decision"`
	At       time.Time `json:"at"`
	Actor    string    `json:"actor,omitempty"`
	Note     string    `json:"note,omitempty"`
	Cadence  string    `json:"cadence,omitempty"`
	Actions  []string  `json:"actions,omitempty"`
	Started  []string  `json:"started,omitempty"`
}

// Record is the stored state of one proposal: its decisions and the last edit.
type Record struct {
	State     string     `json:"state"`
	Decisions []Decision `json:"decisions"`
}

// Proposal is one goal with what CEAP saw, what it would do, the expected result and who decides it, risks and open questions.
type Proposal struct {
	Goal      Goal
	State     string
	Summary   string
	Saw       []Seen
	Steps     []Step
	Expected  Expected
	Risks     []string
	Questions []string
	Limits    []Limit
	Decisions []Decision
}

// Inputs are the stored facts a proposal is assembled from; nothing in them comes from the language model.
type Inputs struct {
	Family  home.Family
	Plan    brain.Plan
	Brain   brain.State
	Actions []home.Action
	Claims  []Claim
	Records map[string]Record
}

// Assemble builds one proposal per goal.
func Assemble(in Inputs, goals []Goal) []Proposal {
	limits := ReadLimits(in.Claims)
	out := make([]Proposal, 0, len(goals))
	for n := range goals {
		g := &goals[n]
		out = append(out, assembleOne(in, *g, limits))
	}
	return out
}

func assembleOne(in Inputs, g Goal, limits []Limit) Proposal {
	rec := in.Records[g.ID]
	p := Proposal{Goal: g, State: cmpOr(rec.State, ProposalOpen), Limits: limits, Decisions: rec.Decisions}
	p.Goal.Outcome = learnedOutcome(g.Outcome, in.Brain)
	for _, f := range g.Facts {
		p.Saw = append(p.Saw, Seen{Text: f, Source: SourceData})
	}
	relied := reliedClaims(g, in.Claims)
	for n := range relied {
		c := &relied[n]
		p.Saw = append(p.Saw, Seen{Text: fmt.Sprintf("The brief says %q; the data: %s.", c.Sentence, c.Check.Detail), Source: SourceBoth})
		p.Goal.Claims = appendNew(p.Goal.Claims, c.ID)
	}
	cadence := limitValue(limits, "cadence")
	served := ActionsFor(g, in.Actions)
	for n := range served {
		a := &served[n]
		p.Steps = append(p.Steps, toStep(*a, cadence))
	}
	p.Expected = expect(g, in)
	p.Risks = listRisks(p, in, relied)
	p.Questions = listQuestions(in.Claims, limits)
	p.Summary = cmpOr(g.Summary, summarize(p))
	return p
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func appendNew(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

func learnedOutcome(o Outcome, st brain.State) Outcome {
	for i := range st.Models {
		m := &st.Models[i]
		if m.Name != o.Name {
			continue
		}
		o.Examples, o.Positives = m.Examples, m.Positives
		if o.State == OutcomeLearnable && m.State != "no_labels" {
			o.State = OutcomeLearned
		}
		if m.State == "failed_checks" {
			o.State, o.Reason = OutcomeFailed, m.Reason
		}
	}
	return o
}

func reliedClaims(g Goal, claims []Claim) []Claim {
	var out []Claim
	for n := range claims {
		c := &claims[n]
		if c.Kind != KindDefinition || c.Check.Result == CannotTest {
			continue
		}
		if slices.Contains(g.Claims, c.ID) || slices.ContainsFunc(c.Columns(), func(col string) bool { return slices.Contains(g.Columns, col) }) ||
			conditionTouches(*c, g.Columns) {
			out = append(out, *c)
		}
	}
	return out
}

func conditionTouches(c Claim, cols []string) bool {
	for _, col := range cols {
		if col != "" && (mentions(c.Condition, col) || mentions(c.Scope, col)) {
			return true
		}
	}
	return false
}

func toStep(a home.Action, cadence string) Step {
	s := Step{ID: a.ID, Title: a.Title, Kind: a.Kind, Unit: a.Unit, Cadence: a.Cadence, State: a.State, Count: a.Count}
	if a.Kind == home.KindCampaign && cadence != "" {
		s.Cadence = cadence
	}
	return s
}

func expect(g Goal, in Inputs) Expected {
	best := Expected{Decider: DeciderNone}
	served := ActionsFor(g, in.Actions)
	for n := range served {
		a := &served[n]
		if a.ExpectedValue == nil || best.Value != nil && *best.Value >= *a.ExpectedValue {
			continue
		}
		v := math.Round(*a.ExpectedValue)
		best = Expected{Decider: cmpOr(a.Decider, DeciderModel), Value: &v, Noun: a.OutcomeUnit}
	}
	if best.Value == nil {
		if d := deciderOf(g.Outcome.Name, in.Brain); d != "" {
			best.Decider = d
		}
		best.Text = noValueText(g, best.Decider)
		return best
	}
	who := "a learned model ranks the records"
	if best.Decider == DeciderRule {
		who = "the simple rule ranks the records, because the learned model did not meet the bar"
	}
	best.Text = fmt.Sprintf("About %s %s expected among the treated records; %s.", strconv.FormatFloat(*best.Value, 'f', 0, 64), cmpOr(best.Noun, "outcomes"), who)
	return best
}

func deciderOf(name string, st brain.State) string {
	for i := range st.Models {
		if st.Models[i].Name == name {
			return brain.DeciderOf(&st.Models[i])
		}
	}
	return ""
}

func noValueText(g Goal, decider string) string {
	switch {
	case g.Outcome.State == OutcomeFailed || g.Outcome.State == OutcomeCannotLearn:
		return "No expected result yet: " + g.Outcome.Reason + "."
	case g.Outcome.State == OutcomeLearnable:
		return "No expected result yet: CEAP is learning this outcome."
	case decider == DeciderRule:
		return "The simple rule ranks the records; no action reports an expected result yet."
	}
	return "No action reports an expected result yet."
}

func listRisks(p Proposal, in Inputs, relied []Claim) []string {
	var out []string
	o := p.Goal.Outcome
	if o.Examples > 0 && o.Examples < SmallSample {
		out = append(out, fmt.Sprintf("Small sample: %d examples, under %d.", o.Examples, SmallSample))
	}
	if p.Expected.Decider == DeciderRule {
		out = append(out, "The simple rule decides, because the learned model did not meet the bar.")
	}
	for n := range relied {
		c := &relied[n]
		if c.Check.Result == Contradicted {
			out = append(out, fmt.Sprintf("The brief says %q, but the data says %s. CEAP keeps the data's reading.", c.Sentence, c.Check.Detail))
		}
	}
	if slices.ContainsFunc(p.Steps, func(s Step) bool { return s.Kind == home.KindCampaign }) && hasAction(in.Actions, home.ActionContact) {
		out = append(out, "No contact column yet, so campaigns run as tests without sending.")
	}
	if o.State == OutcomeFailed || o.State == OutcomeCannotLearn {
		out = append(out, "The outcome cannot be learned yet: "+o.Reason+".")
	}
	if len(p.Steps) == 0 {
		out = append(out, "No suggested action serves this goal yet.")
	}
	return out
}

func hasAction(actions []home.Action, id string) bool {
	return slices.ContainsFunc(actions, func(a home.Action) bool { return a.ID == id })
}

func listQuestions(claims []Claim, limits []Limit) []string {
	var out []string
	for n := range claims {
		c := &claims[n]
		if c.Kind == KindDefinition && c.Check.Result == CannotTest {
			out = append(out, fmt.Sprintf("How can CEAP check %q against the data?", c.Sentence))
		}
	}
	for _, l := range limits {
		if !l.Enforced {
			out = append(out, fmt.Sprintf("CEAP cannot enforce %q yet. Should the actions wait until it can?", l.Text))
		}
	}
	return out[:min(len(out), MaxQuestions)]
}

func summarize(p Proposal) string {
	parts := []string{p.Goal.Title + "."}
	if len(p.Steps) > 0 {
		parts = append(parts, startText(p.Steps[0]))
	}
	parts = append(parts, p.Expected.Text)
	return strings.Join(parts, " ")
}

func startText(s Step) string {
	if s.Cadence != "" {
		return fmt.Sprintf("CEAP would start %s, run %s.", strings.ToLower(s.Title), s.Cadence)
	}
	return "CEAP would start " + strings.ToLower(s.Title) + "."
}

// ReadLimits maps each limit claim to a setting CEAP can enforce, or says it cannot yet.
func ReadLimits(claims []Claim) []Limit {
	var out []Limit
	for n := range claims {
		c := &claims[n]
		if c.Kind != KindLimit {
			continue
		}
		l := Limit{Text: c.Sentence, Setting: c.Setting, Value: strings.ToLower(strings.TrimSpace(c.Value))}
		l.Enforced, l.Reason = enforce(l)
		if !l.Enforced {
			l.Setting = cmpOr(l.Setting, TemplateNone)
		}
		out = append(out, l)
	}
	return out
}

func enforce(l Limit) (enforced bool, reason string) {
	switch l.Setting {
	case "cadence":
		if l.Value == "daily" || l.Value == "weekly" {
			return true, "campaigns run " + l.Value
		}
		return false, "cadence must be daily or weekly"
	case "holdout":
		if v, ok := parseShare(l.Value); ok && v >= home.MinHoldout && v < 1 {
			return true, fmt.Sprintf("%.0f%% of people are held out", v*100)
		}
		return false, "holdout must be a share from 10% to 99%"
	case "cooldown":
		if d, err := strconv.Atoi(strings.Fields(l.Value + " x")[0]); err == nil && d > 0 {
			return true, fmt.Sprintf("a person is asked at most once in %d days", d)
		}
		return false, "cooldown must be a number of days"
	}
	return false, "CEAP has no setting for this yet"
}

func parseShare(v string) (float64, bool) {
	pct := strings.HasSuffix(v, "%")
	f, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
	if err != nil {
		return 0, false
	}
	if pct || f > 1 {
		f /= 100
	}
	return f, true
}

func limitValue(limits []Limit, setting string) string {
	for _, l := range limits {
		if l.Enforced && l.Setting == setting {
			return l.Value
		}
	}
	return ""
}

// CampaignSettings are the limits a started campaign gets.
type CampaignSettings struct {
	Cadence      string
	Holdout      float64
	CooldownDays int
}

// Settings reads the enforced limits into campaign settings.
func Settings(limits []Limit) CampaignSettings {
	var s CampaignSettings
	s.Cadence = limitValue(limits, "cadence")
	if v, ok := parseShare(limitValue(limits, "holdout")); ok {
		s.Holdout = v
	}
	if d, err := strconv.Atoi(strings.Fields(limitValue(limits, "cooldown") + " x")[0]); err == nil {
		s.CooldownDays = d
	}
	return s
}

func RecordKey(id, goal string) string { return "PROPOSAL#" + id + "#" + goal }

func ReadRecord(ctx context.Context, b home.BlobStore, id, goal string) (Record, error) {
	body, ok, err := b.GetBlob(ctx, RecordKey(id, goal), latestSK)
	if err != nil || !ok {
		return Record{}, err
	}
	var r Record
	if err := json.Unmarshal(body, &r); err != nil {
		return Record{}, fmt.Errorf("decode proposal %s of %s: %w", goal, id, err)
	}
	return r, nil
}

// AddDecision stores a decision on a proposal and the state it leads to.
func AddDecision(ctx context.Context, b home.BlobStore, id, goal string, d Decision, now time.Time) (Record, error) {
	r, err := ReadRecord(ctx, b, id, goal)
	if err != nil {
		return Record{}, err
	}
	r.Decisions = append(r.Decisions, d)
	r.State = map[string]string{DecideAccept: ProposalAccepted, DecideEdit: ProposalEdited, DecideReject: ProposalRejected}[d.Decision]
	body, err := json.Marshal(r)
	if err != nil {
		return Record{}, fmt.Errorf("encode proposal %s of %s: %w", goal, id, err)
	}
	return r, b.PutBlob(ctx, RecordKey(id, goal), latestSK, body, now)
}

// LastEdit is the newest edit, which an accept uses for its cadence and actions.
func (r Record) LastEdit() (Decision, bool) {
	for i := len(r.Decisions) - 1; i >= 0; i-- {
		if r.Decisions[i].Decision == DecideEdit {
			return r.Decisions[i], true
		}
	}
	return Decision{}, false
}
