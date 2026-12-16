package brief

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/brain"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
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
	ID, Title, Kind, Unit, Cadence, State, Note string
	Count                                       int64
	Holdout                                     float64
}

// Accept says what accepting a proposal starts, or why it starts nothing.
type Accept struct {
	Enabled bool
	Text    string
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
	Enforced, Applies            bool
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
	Titles   []string  `json:"titles,omitempty"`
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
	Accept    Accept
	Shared    []string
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
	for i := range out {
		out[i].Shared = sharedWith(out, i)
	}
	return out
}

func sharedWith(all []Proposal, i int) []string {
	var out []string
	for j := range all {
		if j != i && slices.ContainsFunc(all[i].Steps, func(s Step) bool {
			return Startable(s.Kind) && slices.ContainsFunc(all[j].Steps, func(o Step) bool { return o.ID == s.ID })
		}) {
			out = append(out, all[j].Goal.Title)
		}
	}
	return out
}

// Startable says whether Accept can start an action of this kind.
func Startable(kind string) bool {
	return kind == home.KindCampaign || kind == home.KindDataRequest || kind == home.KindStatus
}

func assembleOne(in Inputs, g Goal, limits []Limit) Proposal {
	rec := in.Records[g.ID]
	p := Proposal{Goal: g, State: cmpOr(rec.State, ProposalOpen), Decisions: rec.Decisions}
	p.Goal.Outcome = learnedOutcome(g.Outcome, in.Brain)
	served := ActionsFor(g, in.Actions)
	for _, f := range g.Facts {
		if !slices.ContainsFunc(served, func(a home.Action) bool {
			return strings.EqualFold(strings.TrimRight(a.Title, "."), strings.TrimRight(f, "."))
		}) {
			p.Saw = append(p.Saw, Seen{Text: f, Source: SourceData})
		}
	}
	relied := reliedClaims(g, in.Claims)
	for n := range relied {
		c := &relied[n]
		p.Goal.Claims = appendNew(p.Goal.Claims, c.ID)
		if c.Check.Result == Confirmed {
			p.Saw = append(p.Saw, Seen{Text: fmt.Sprintf("Your brief says %q, and the data agrees: %s.", c.Sentence, c.Check.Detail), Source: SourceBoth})
		}
	}
	cadence := limitValue(limits, "cadence")
	contact := hasAction(in.Actions, home.ActionContact)
	for n := range served {
		a := &served[n]
		p.Steps = append(p.Steps, toStep(*a, cadence, contact))
	}
	p.Limits = applyLimits(limits, p.Steps)
	p.Expected = expect(p.Goal, in)
	p.Risks = listRisks(p)
	p.Questions = listQuestions(in.Claims, limits)
	p.Summary = cmpOr(g.Summary, summarize(p))
	p.Accept = acceptText(p, Settings(limits))
	return p
}

func applyLimits(limits []Limit, steps []Step) []Limit {
	campaign := slices.ContainsFunc(steps, func(s Step) bool { return s.Kind == home.KindCampaign })
	out := make([]Limit, len(limits))
	for i, l := range limits {
		l.Applies = !l.Enforced || campaign
		out[i] = l
	}
	return out
}

// TestRun is what a campaign does while the family has no contact column.
const TestRun = "as a test: no one is contacted until a contact column exists"

func acceptText(p Proposal, set CampaignSettings) Accept {
	var parts, running, skipped []string
	for n := range p.Steps {
		s := &p.Steps[n]
		switch {
		case !Startable(s.Kind):
			skipped = append(skipped, s.Title)
		case s.State == home.StateRunning:
			running = append(running, stepWords(s, set))
		default:
			parts = append(parts, stepWords(s, set))
		}
	}
	switch {
	case len(parts) > 0:
		return Accept{Enabled: true, Text: "Accept starts: " + strings.Join(parts, "; ") + "."}
	case len(running) > 0:
		return Accept{Enabled: true, Text: "Accept records your decision and starts nothing new. Already running: " + strings.Join(running, "; ") + "."}
	case len(skipped) > 0 && p.Goal.Outcome.App != "":
		return Accept{Enabled: true, Text: fmt.Sprintf("Accept records your decision and starts nothing. %s.", p.Goal.Outcome.Reason)}
	case len(skipped) > 0:
		return Accept{Enabled: true, Text: fmt.Sprintf("Accept records your decision and starts nothing: %s is not something CEAP can start from here.", strings.Join(skipped, ", "))}
	}
	o := p.Goal.Outcome
	if o.App != "" {
		return Accept{Text: "Nothing to start yet: " + o.Reason + "."}
	}
	if o.Reason != "" && (o.State == OutcomeCannotLearn || o.State == OutcomeFailed) {
		return Accept{Text: "Nothing to start yet: " + o.Reason + "."}
	}
	return Accept{Text: "Nothing to start yet: no suggested action serves this goal."}
}

func stepWords(s *Step, set CampaignSettings) string {
	words := []string{s.Title}
	if s.Cadence != "" {
		words = append(words, s.Cadence)
	}
	if s.Count > 0 {
		words = append(words, strings.TrimSpace(count(float64(s.Count))+" "+s.Unit))
	}
	if s.Kind == home.KindCampaign {
		if held := max(s.Holdout, set.Holdout); held > 0 {
			words = append(words, fmt.Sprintf("%.0f%% held out as a control group", held*100))
		}
		if s.Note != "" {
			words = append(words, s.Note)
		}
	}
	return strings.Join(words, ", ")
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
		o.Basis = modelBasis(m)
		if o.State == OutcomeLearnable && m.State != "no_labels" {
			o.State = OutcomeLearned
		}
		if m.State == "failed_checks" {
			o.State, o.Reason = OutcomeFailed, m.Reason
		}
	}
	if o.Spec != nil {
		return CheckBaseRate(o)
	}
	return o
}

func modelBasis(m *brain.Model) string {
	day, _, _ := strings.Cut(m.TrainedAt, "T")
	if day == "" {
		return fmt.Sprintf("counted by CEAP's model version %d", m.Version)
	}
	return fmt.Sprintf("counted by CEAP's model version %d, trained on %s", m.Version, day)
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

var cadenceWord = regexp.MustCompile(`(?i)^(daily|weekly)\s+`)

func toStep(a home.Action, cadence string, noContact bool) Step {
	s := Step{ID: a.ID, Title: a.Title, Kind: a.Kind, Unit: a.Unit, Cadence: a.Cadence, State: a.State, Count: a.Count, Holdout: a.Holdout}
	if a.Kind != home.KindCampaign {
		return s
	}
	if cadence != "" {
		s.Cadence = cadence
	}
	if t := cadenceWord.ReplaceAllString(s.Title, ""); t != s.Title && t != "" {
		s.Title = strings.ToUpper(t[:1]) + t[1:]
	}
	if noContact {
		s.Note = TestRun
	}
	return s
}

func expect(g Goal, in Inputs) Expected {
	best := Expected{Decider: DeciderNone}
	served := ActionsFor(g, in.Actions)
	for n := range served {
		a := &served[n]
		if a.ExpectedValue == nil || !MeasuresGoal(g, *a) || best.Value != nil && *best.Value >= *a.ExpectedValue {
			continue
		}
		v := math.Round(*a.ExpectedValue)
		best = Expected{Decider: cmpOr(a.Decider, DeciderModel), Value: &v, Noun: a.OutcomeUnit}
	}
	if best.Value == nil {
		if d := deciderOf(g.Outcome.Name, in.Brain); d != "" {
			best.Decider = d
		}
		best.Text = noValueText(g, best.Decider, len(served) > 0)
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

func noValueText(g Goal, decider string, served bool) string {
	o := g.Outcome
	switch {
	case o.App != "":
		return "No expected result from CEAP: " + packs.AppTitle(o.App) + " ranks these records once it is installed."
	case o.State == OutcomeFailed || o.State == OutcomeCannotLearn:
		return "No expected result yet: " + o.Reason + "."
	case o.State == OutcomeLearnable:
		return "No expected result yet: CEAP's models are learning this outcome."
	case o.Spec != nil && served && o.Examples > 0:
		return fmt.Sprintf("No expected result for this goal yet: CEAP's models have not scored the people these actions reach for this outcome. In the data, %s of orders met it (%s positives in %s examples).",
			share(float64(o.Positives), float64(o.Examples)), count(float64(o.Positives)), count(float64(o.Examples)))
	case decider == DeciderRule:
		return "The simple rule ranks the records; no action reports an expected result yet."
	}
	return "No action reports an expected result yet."
}

func listRisks(p Proposal) []string {
	var out []string
	o := p.Goal.Outcome
	if o.Examples > 0 && o.Examples < SmallSample {
		out = append(out, fmt.Sprintf("Small sample: %d examples, under %d.", o.Examples, SmallSample))
	}
	if p.Expected.Decider == DeciderRule {
		out = append(out, "The simple rule decides, because the learned model did not meet the bar.")
	}
	if o.App == "" && (o.State == OutcomeFailed || o.State == OutcomeCannotLearn) {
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
	if !Startable(s.Kind) {
		return "CEAP suggests: " + lowerFirst(s.Title) + "."
	}
	if s.Cadence != "" {
		return fmt.Sprintf("CEAP would start the %s, %s.", lowerFirst(s.Title), s.Cadence)
	}
	return "CEAP would start: " + lowerFirst(s.Title) + "."
}

func lowerFirst(t string) string {
	if t == "" {
		return t
	}
	return strings.ToLower(t[:1]) + t[1:]
}

// BreaksLimit says which enforced limit a chosen campaign cadence breaks, if any.
func BreaksLimit(limits []Limit, cadence string) (Limit, bool) {
	for _, l := range limits {
		if l.Enforced && l.Setting == "cadence" && l.Value == "weekly" && cadence == "daily" {
			return l, true
		}
	}
	return Limit{}, false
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
