package askceap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/personal"
)

const (
	USDPerTB       = 5.0
	MinScanBytes   = 10 << 20
	CubeReserveUSD = 0.01
	MaxHeavyUSD    = 1.0
	ModelCheckUSD  = 0.01
	RetrieveTop    = 12
	DefaultWait    = 12 * time.Second
	pollEvery      = 500 * time.Millisecond
	KindAthena     = "athena"
)

// NoSafeQuery is the plain answer when no plan for a question passes the checks.
const NoSafeQuery = "CEAP could not build a query it can check for this question, so it shows no number. Ask it in other words."

var totalAsked = regexp.MustCompile(`(?i)\b(total|in all|overall|altogether)\b`)

// storedTotal says whether a stored question's answer holds a total among its numbers.
func storedTotal(qs []StoredQuestion, id string) bool {
	for _, q := range qs {
		if q.ID != id {
			continue
		}
		for name := range q.Numbers {
			if strings.Contains(name, "total") || name == "rows" {
				return true
			}
		}
	}
	return false
}

var causeWords = regexp.MustCompile(`(?i)\b(cause[sd]?|because|raises?|effects?|affects?|why|reasons?|lead to|leads to|drives?|makes?)\b`)

// Job is one query to start: a cube query in the default workgroup, or a base-table query through the heavy query
// runner, which holds the estimate of its bytes on its unit.
type Job struct {
	SQL   string
	Heavy bool
	Bytes int64
	Unit  string
}

// Runner starts Athena queries without waiting and reads them when they are done.
type Runner interface {
	Start(ctx context.Context, j Job) (string, error)
	Poll(ctx context.Context, id string) (rows [][]string, scanned int64, done bool, err error)
}

// Budget is the 43b cost check: Athena runs reserve and settle under the athena kind, model calls run under ai.
type Budget interface {
	Reserve(ctx context.Context, unit, kind string, usd float64) (string, error)
	Settle(ctx context.Context, id string, usd float64) error
	CheckAI(ctx context.Context, unit string, usd float64) error
	SpendAI(ctx context.Context, unit string, usd float64) error
}

// Knowledge finds entries of what CEAP understood, filtered on the datasets the caller may read.
type Knowledge interface {
	Retrieve(ctx context.Context, text string, datasets []string, n int) ([]Entry, error)
	Write(ctx context.Context, entries []Entry) error
}

// Asker answers free asks.
type Asker struct {
	Model Model
	// Words writes the words around the number phrases; the plan model does when it is nil.
	Words     Model
	Runner    Runner
	Store     Store
	Budget    Budget
	Knowledge Knowledge
	Now       func() time.Time
	NewID     func() string
	Sleep     func(context.Context, time.Duration) error
	Wait      time.Duration
}

// Call is one free ask with what the caller may do: the scope, the datasets they may read, whether they may run new
// SQL, and the family's stored 46 questions.
type Call struct {
	Scope     *Scope
	Allowed   []string
	Analyse   bool
	Questions []StoredQuestion
	Request   Request
	// Brief reads the lines of CEAP's brief of the family a descriptive answer may quote; nil reads none.
	Brief    func(ctx context.Context) ([]Passage, error)
	modelUSD float64
	// entries are the knowledge entries retrieve kept for this ask, read once.
	entries   []Entry
	retrieved bool
	// checks are the lines that say CEAP's check refused a plan whose filters read other rows than the question names.
	checks []string
	// unitPlan is the first plan, when CEAP's check refused it for counting the table's rows as another thing, and
	// unitNoun the question's noun it counted them as.
	unitPlan *Plan
	unitNoun string
	// retried says the model's first reply could not stand and this is its second, or the reply's one reading left
	// after the totals were dropped is answered: the count-unit check then names its count, never refuses it.
	retried bool
}

// Ask answers one free ask, or says it is running, needs a reading, needs analyse or cannot be answered.
func (a *Asker) Ask(ctx context.Context, c *Call) (Answer, error) {
	id := a.NewID()
	if c.Request.Plan != nil {
		return a.askPlan(ctx, c, id, *c.Request.Plan, false)
	}
	if c.Request.Reading != nil {
		return a.askReading(ctx, c, id)
	}
	if kind, found := personal.FindInText(c.Request.Text); found {
		return cannot(id, "The question holds a "+kind+"; CEAP does not search by a personal value."), nil
	}
	if who := aboutOne(c.Request.Text, c.Scope); who != "" {
		return cannot(id, "The question is about one "+who+"; CEAP has no "+who+" column it may read, and never answers about one row."), nil
	}
	reply, err := a.plan(ctx, c, "")
	if err != nil {
		return Answer{}, err
	}
	ans, err := a.answerReply(ctx, c, id, reply)
	if ans.CostUSD == 0 {
		ans.CostUSD = c.modelUSD
	}
	return ans, err
}

var oneEntity = regexp.MustCompile(`(?i)\b(?:(?:one|a single|that|this|the same|which|a given|a certain)\s+(rider|passenger|customer|person|user|cardholder|driver|client)|(rider|passenger|customer|user|cardholder|driver|client)\s+(?:#|no\.?\s*|number\s+)?\d+)\b`)

// aboutOne is the entity a question asks about one of, such as "one rider" or "passenger 99", when no column the
// family may read names that entity: such a question gets cannot, whatever the model replies.
func aboutOne(text string, s *Scope) string {
	m := oneEntity.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	who := strings.ToLower(m[1] + m[2])
	for i := range s.Tables {
		for _, col := range s.Tables[i].Columns {
			if !col.Hidden && strings.Contains(strings.ToLower(col.Name), who) {
				return ""
			}
		}
	}
	return who
}

// storedMismatch says why a stored question does not answer the free ask exactly: the ask names a number, such as
// the year 2016, or a known value, such as Manhattan, that the stored question does not.
func storedMismatch(c *Call, qid string) string {
	i := slices.IndexFunc(c.Questions, func(q StoredQuestion) bool { return q.ID == qid })
	if i < 0 {
		return ""
	}
	if named := namedBeyond(c, c.Questions[i].Text); named != "" {
		return fmt.Sprintf("the stored question %s does not name %s, which this question names; reply with a plan, or cannot when no plan answers it", qid, named)
	}
	return ""
}

// namedBeyond is a number or a known value the free ask names that a text does not, or "" when the text names them all.
func namedBeyond(c *Call, text string) string {
	for _, m := range askedNumber.FindAllStringSubmatch(c.Request.Text, -1) {
		if !containsNumber(text, m[2]) {
			return m[2]
		}
	}
	for _, values := range scopeValueColumns(c.Scope) {
		for _, v := range values {
			if len(v) >= minNamedValue && containsWord(c.Request.Text, v) && !containsWord(text, v) {
				return v
			}
		}
	}
	return ""
}

func containsNumber(text, n string) bool {
	for _, m := range askedNumber.FindAllStringSubmatch(text, -1) {
		if m[2] == n {
			return true
		}
	}
	return false
}

func cannot(id, reason string) Answer {
	return Answer{State: StateCannot, AskID: id, Text: reason, Strength: ""}
}

func (a *Asker) answerReply(ctx context.Context, c *Call, id string, r Reply) (Answer, error) {
	cause := causeWords.MatchString(c.Request.Text)
	switch r.Kind {
	case ReplyQuestion:
		if totalAsked.MatchString(c.Request.Text) && !storedTotal(c.Questions, r.QuestionID) {
			return a.retryPlan(ctx, c, id, "the stored question gives no total, and this question asks for one; reply with a plan", cause)
		}
		if reason := storedMismatch(c, r.QuestionID); reason != "" {
			return a.retryPlan(ctx, c, id, reason, cause)
		}
		return a.answerQuestion(c, id, r.QuestionID, cause), nil
	case ReplyCannot:
		slog.InfoContext(ctx, "model cannot", "reason", r.Reason)
		if counted := falseReason(c.Scope, c.Request.Text, r.Reason); counted != "" {
			return a.retryPlan(ctx, c, id, counted, cause)
		}
		return cannot(id, cannotReason(r.Reason)), nil
	case ReplyReadings:
		return a.clarifyReadings(ctx, c, id, r.Readings)
	case ReplyDescribe:
		if described, ok := a.describe(ctx, c, id); ok && standsAlone(c, &described) {
			return described, nil
		}
		return a.retryPlan(ctx, c, id, "CEAP found no line it wrote that answers this without a number, so the question asks for a number a query computes; reply with a plan, or cannot when no plan answers it", cause)
	}
	ans, err := a.askPlan(ctx, c, id, *r.Plan, cause)
	var refused *Refusal
	if !errors.As(err, &refused) {
		return ans, err
	}
	slog.InfoContext(ctx, "plan refused", "reason", refused.Reason, "plan", planJSON(r.Plan), "record", refused.Record)
	if refused.Record {
		c.checks = append(c.checks, checkNote(refused.Reason))
	}
	if refused.Unit {
		c.unitPlan, c.unitNoun = r.Plan, refused.UnitNoun
	}
	return a.retryPlan(ctx, c, id, refused.Reason+". The refused plan was: "+planJSON(r.Plan), cause)
}

// retryPlan asks the model once more with the reason its first reply could not stand, and runs the new plan.
func (a *Asker) retryPlan(ctx context.Context, c *Call, id, reason string, cause bool) (Answer, error) {
	c.retried = true
	retry, err := a.plan(ctx, c, reason)
	if err != nil {
		return Answer{}, err
	}
	if retry.Kind == ReplyDescribe {
		return cannot(id, NoSafeQuery), nil
	}
	if retry.Kind != ReplyPlan && c.unitPlan != nil {
		return a.unitFallback(ctx, c, id, cause)
	}
	if retry.Kind != ReplyPlan {
		if falseReason(c.Scope, c.Request.Text, retry.Reason) != "" {
			slog.InfoContext(ctx, "model cannot again", "reason", retry.Reason)
			return cannot(id, NoSafeQuery), nil
		}
		return a.answerReply(ctx, c, id, Reply{Kind: ReplyCannot, Reason: retry.Reason})
	}
	ans, err := a.askPlan(ctx, c, id, *retry.Plan, cause)
	var refused *Refusal
	if errors.As(err, &refused) {
		slog.InfoContext(ctx, "retry plan refused", "reason", refused.Reason, "plan", planJSON(retry.Plan))
		if c.unitPlan != nil {
			return a.unitFallback(ctx, c, id, cause)
		}
		return cannot(id, NoSafeQuery), nil
	}
	return ans, err
}

// unitFallback answers from the first plan when CEAP's check refused it only for counting the table's rows as the
// question's noun and the next plan could not stand: the first plan passed every other check, so its answer counts the
// rows and says so, and the count-unit check never costs an answer.
func (a *Asker) unitFallback(ctx context.Context, c *Call, id string, cause bool) (Answer, error) {
	first := *c.unitPlan
	c.unitPlan = nil
	slog.InfoContext(ctx, "count unit fallback", "plan", planJSON(&first))
	ans, err := a.askPlan(ctx, c, id, first, cause)
	var refused *Refusal
	if errors.As(err, &refused) {
		return cannot(id, NoSafeQuery), nil
	}
	return ans, err
}

func planJSON(p *Plan) string {
	b, _ := json.Marshal(p)
	return string(b)
}

var (
	missingColumn = regexp.MustCompile(`(?i)\b(no|not|lacks?|without|missing|none)\b[^.]*\b(columns?|identifiers?|ids?|fields?|keys?)\b`)
	reasonClause  = regexp.MustCompile(`[.,;:—]|\b(but|and|only|while)\b`)
	countAsked    = regexp.MustCompile(`(?i)\b(how many|number of|count|distinct|different|unique)\b`)
)

// falseReason is the refusal for a cannot whose reason says a column is missing that the schema holds: a listed
// column named by its name or words, or a thing a base table counts by a key column it does not list, such as
// customers on an order line table. That reason is false, so the model is asked again.
func falseReason(s *Scope, text, reason string) string {
	claim := missingClaims(reason)
	if claim == "" {
		return ""
	}
	for i := range s.Tables {
		if r := listedColumnNamed(&s.Tables[i], claim); r != "" {
			return r
		}
		if r := countedNounNamed(&s.Tables[i], text, claim); r != "" {
			return r
		}
	}
	return ""
}

// missingClaims are the clauses of a reason that say a column is missing.
func missingClaims(reason string) string {
	var claims []string
	for _, clause := range reasonClause.Split(reason, -1) {
		if missingColumn.MatchString(clause) {
			claims = append(claims, clause)
		}
	}
	return strings.Join(claims, ". ")
}

func listedColumnNamed(t *Table, claim string) string {
	for _, col := range visible(t.Columns) {
		for _, name := range []string{col.Name, strings.ReplaceAll(col.Name, "_", " "), col.Words} {
			if len(name) >= 4 && containsWord(claim, name) {
				return fmt.Sprintf("that reason is false: table %s has the column %s; plan with it, or reply cannot for another reason", t.Name, col.Name)
			}
		}
	}
	return ""
}

func countedNounNamed(t *Table, text, claim string) string {
	if t.Cube || !countAsked.MatchString(text) {
		return ""
	}
	counts := countedNouns(t)
	for _, noun := range slices.Sorted(maps.Keys(counts)) {
		if containsWord(claim, noun) || containsWord(claim, strings.TrimSuffix(noun, "s")) {
			return fmt.Sprintf("that reason is false: table %s counts distinct %s by a key column it does not list. "+
				"For how many distinct, different or unique %s, plan {\"name\":%q,\"measure\":%q} on %s with no column; "+
				"code counts the distinct keys and never shows one. A question about one of them still gets cannot", t.Name, noun, noun, strings.ReplaceAll(noun, " ", "_"), counts[noun], t.Name)
		}
	}
	return ""
}

// countedNouns are the things a base table counts by a key column it does not list, each with the measure that counts
// them: distinct customers by their id, or its people.
func countedNouns(t *Table) map[string]string {
	counts := map[string]string{}
	for _, noun := range distinctNouns(t) {
		counts[noun] = "count"
	}
	if t.People != "" {
		for _, noun := range peopleNames {
			counts[noun] = KindPeople
		}
	}
	return counts
}

func cannotReason(reason string) string {
	if reason == "" || anyDigit.MatchString(reason) {
		return NoData
	}
	return reason
}

// plan asks the model for a reply, with one retry when the reply does not parse.
func (a *Asker) plan(ctx context.Context, c *Call, refused string) (Reply, error) {
	entries, err := a.retrieve(ctx, c)
	if err != nil {
		return Reply{}, err
	}
	prompt := PlanPrompt(c.Request.Text, c.Scope, c.Questions, entries, refused)
	for attempt := range 2 {
		text, err := a.converse(ctx, c, planSystem, prompt)
		if err != nil {
			return Reply{}, err
		}
		r, perr := ParseReply(text)
		if perr == nil {
			return r, nil
		}
		slog.InfoContext(ctx, "plan reply did not parse", "error", perr, "reply", clip(text))
		if attempt == 0 {
			prompt += "\nYour last reply did not parse: " + perr.Error() + ". Reply with one JSON object only."
		}
	}
	return Reply{Kind: ReplyCannot, Reason: NoData}, nil
}

func (a *Asker) converse(ctx context.Context, c *Call, system, user string) (string, error) {
	return a.converseWith(ctx, c, a.Model, system, user)
}

func (a *Asker) converseWith(ctx context.Context, c *Call, m Model, system, user string) (string, error) {
	if err := a.Budget.CheckAI(ctx, c.Scope.Unit, ModelCheckUSD); err != nil {
		return "", fmt.Errorf("check the AI budget: %w", err)
	}
	text, cost, err := m.Converse(ctx, system, user)
	if err != nil {
		return "", fmt.Errorf("ask the model: %w", err)
	}
	c.modelUSD += cost
	return text, a.Budget.SpendAI(ctx, c.Scope.Unit, cost)
}

// retrieve finds entries on the caller's datasets only, and drops any entry that read a dataset outside them.
func (a *Asker) retrieve(ctx context.Context, c *Call) ([]Entry, error) {
	if a.Knowledge == nil || len(c.Allowed) == 0 {
		return nil, nil
	}
	if c.retrieved {
		return c.entries, nil
	}
	found, err := a.Knowledge.Retrieve(ctx, c.Request.Text, c.Allowed, RetrieveTop)
	if err != nil {
		return nil, fmt.Errorf("retrieve entries: %w", err)
	}
	current := map[string]int{}
	for i := range c.Scope.Tables {
		current[c.Scope.Tables[i].Dataset] = c.Scope.Tables[i].Version
	}
	out := []Entry{}
	for i := range found {
		e := &found[i]
		if e.Readable(c.Allowed) && (e.Meta.Kind == KindAnswer || e.Meta.Version == current[e.Meta.Dataset] || current[e.Meta.Dataset] == 0) {
			out = append(out, *e)
		}
	}
	c.entries, c.retrieved = out, true
	return out, nil
}

func (a *Asker) answerQuestion(c *Call, id, qid string, cause bool) Answer {
	i := slices.IndexFunc(c.Questions, func(q StoredQuestion) bool { return q.ID == qid })
	if i < 0 {
		return cannot(id, NoData)
	}
	q := c.Questions[i]
	ans := Answer{State: StateAnswered, AskID: id, ReadAs: q.Text, Text: q.Text46, Numbers: q.Numbers, Strength: q.Strength, QuestionID: q.ID,
		Read: c.Scope.Datasets(), DataDate: c.Scope.DataDate, Limits: []string{"Answered by stored question " + q.ID + " of the ranked list."}}
	if len(q.SQL) > 0 {
		ans.SQL = q.SQL[0]
	}
	if len(c.Scope.Tables) > 0 {
		ans.Version = c.Scope.Tables[0].Version
		if copies := c.Scope.Tables[0].Copies; copies >= 2 {
			line := fmt.Sprintf("The data holds %d copies of one window, so each count is %d times one copy.", copies, copies)
			ans.Text = strings.TrimSpace(ans.Text + " " + line)
			ans.Limits = append(ans.Limits, line)
		}
	}
	if cause {
		ans.Limits = append(ans.Limits, NotCause)
		ans.Offer = testOffer(c.Questions)
	}
	return ans
}

func testOffer(qs []StoredQuestion) string {
	for _, q := range qs {
		if q.Test != "" {
			return "To know the effect, CEAP can run a test: " + q.Test
		}
	}
	return "To know the effect, CEAP can run a test."
}
