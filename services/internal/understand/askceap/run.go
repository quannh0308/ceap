package askceap

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
)

func (a *Asker) clarifyReadings(ctx context.Context, c *Call, id string, plans []Plan) (Answer, error) {
	var readings []Reading
	for i := range plans {
		checked, err := Check(c.Scope, plans[i])
		if err != nil {
			slog.InfoContext(ctx, "reading refused", "error", err, "plan", planJSON(&plans[i]))
			continue
		}
		readings = append(readings, Reading{ReadAs: ReadAs(&checked), Plan: checked.Plan})
	}
	readings = dropTotals(readings)
	if len(readings) == 0 {
		return cannot(id, NoData), nil
	}
	if len(readings) == 1 {
		c.retried = true
		return a.askPlan(ctx, c, id, readings[0].Plan, causeWords.MatchString(c.Request.Text))
	}
	p := Pending{AskID: id, State: StateClarify, Readings: readings, StartedAt: a.stamp()}
	if err := a.Store.SaveAsk(ctx, c.Scope.Family, &p); err != nil {
		return Answer{}, err
	}
	return Answer{State: StateClarify, AskID: id, Readings: readings, Text: "This question could mean more than one thing. Pick one reading."}, nil
}

// dropTotals drops a reading that is another reading's total: the same count with no groups, which the grouped answer
// already gives as its "In all" line, so "which is most common, and how many in all" is one answer, not two readings.
// A reading whose read-as line an earlier reading already has is dropped too: a person cannot pick between two lines
// that say the same.
func dropTotals(readings []Reading) []Reading {
	var out []Reading
	for i := range readings {
		r := &readings[i]
		if !slices.ContainsFunc(readings, func(g Reading) bool { return isTotalOf(&g.Plan, &r.Plan) }) &&
			!slices.ContainsFunc(out, func(o Reading) bool { return o.ReadAs == r.ReadAs }) {
			out = append(out, *r)
		}
	}
	return out
}

func isTotalOf(grouped, total *Plan) bool {
	if len(grouped.Groups) == 0 || len(total.Groups) > 0 || grouped.Table != total.Table || grouped.Join != total.Join {
		return false
	}
	a, _ := json.Marshal([]any{measureReads(grouped.Measures), grouped.Filters})
	b, _ := json.Marshal([]any{measureReads(total.Measures), total.Filters})
	return bytes.Equal(a, b)
}

// measureReads are what a plan's measures read, without their names: "rides" and "taxi_trips" both counting rows read
// the same.
func measureReads(ms []Measure) []Measure {
	out := make([]Measure, len(ms))
	for i, m := range ms {
		out[i] = Measure{Measure: m.Measure, Column: m.Column}
	}
	return out
}

func (a *Asker) askReading(ctx context.Context, c *Call, id string) (Answer, error) {
	p, ok, err := a.Store.ReadAsk(ctx, c.Scope.Family, c.Request.AskID)
	if err != nil {
		return Answer{}, err
	}
	n := *c.Request.Reading
	if !ok || n < 0 || n >= len(p.Readings) {
		return cannot(id, "That reading is not known; ask the question again."), nil
	}
	return a.askPlan(ctx, c, id, p.Readings[n].Plan, false)
}

func (a *Asker) stamp() string { return a.Now().UTC().Format(time.RFC3339) }

// askPlan checks a plan, reuses an answer of the same reuse key, or runs its SQL when the caller may.
func (a *Asker) askPlan(ctx context.Context, c *Call, id string, p Plan, cause bool) (Answer, error) {
	checked, clarify, err := checkAsked(c, p)
	if clarify != nil || err != nil {
		return clarify.answer(id), err
	}
	if !readsAllowed(c.Scope.Datasets(), c.Allowed, &checked) {
		return cannot(id, NoData), nil
	}
	key := ReuseKey(c.Scope, &checked)
	if old, ok, err := a.Store.ReadAnswer(ctx, c.Scope.Family, key); err != nil {
		return Answer{}, err
	} else if ok && covered(old.Read, c.Allowed) && !HasPlaceholder(old.Text) {
		if err := a.reground(ctx, c, &old, &checked); err != nil {
			return Answer{}, err
		}
		return reused(old, id, cause, c, &checked), nil
	}
	if !c.Analyse {
		return Answer{State: StateNeedsAnalyse, AskID: id, ReadAs: ReadAs(&checked), Text: NeedsAnalyse}, nil
	}
	pending, err := a.start(ctx, c, id, &checked, cause)
	if err != nil {
		return Answer{}, err
	}
	if pending.Heavy {
		return running(&pending, &checked), a.Store.SaveAsk(ctx, c.Scope.Family, &pending)
	}
	return a.waitFor(ctx, c, &pending, &checked)
}

// checkAsked checks a plan against the scope and, for a free-text ask, against its question, with the lines of how
// CEAP's check read it.
func checkAsked(c *Call, p Plan) (Checked, *Clarify, error) {
	text := c.Request.Plan == nil && c.Request.Reading == nil
	if text {
		p = FoldLinkedCount(c.Request.Text, c.Scope, p)
	}
	checked, err := Check(c.Scope, p)
	var clarify *Clarify
	if errors.As(err, &clarify) {
		return Checked{}, clarify, nil
	}
	if err == nil && text {
		checked.unitSeen = c.unitPlan != nil || c.retried
		checked.modelKept = c.unitPlan != nil
		err = CheckAgainstQuestion(c.Request.Text, c.Scope, &checked)
	}
	if err != nil {
		return Checked{}, nil, err
	}
	checked.dropAsked()
	checked.Notes = append(checked.Notes, c.checks...)
	if note := unitNote(c.unitPlan, c.unitNoun, &checked); note != "" {
		checked.Notes = append(checked.Notes, note)
	}
	return checked, nil, nil
}

func (cl *Clarify) answer(id string) Answer {
	if cl == nil {
		return Answer{}
	}
	return clarifyValue(id, cl)
}

func clarifyValue(id string, c *Clarify) Answer {
	return Answer{State: StateClarify, AskID: id, Text: fmt.Sprintf("CEAP knows no %s called %q.", c.Column, c.Asked), Limits: c.Nearest}
}

func readsAllowed(scope, allowed []string, c *Checked) bool {
	read := readList(c)
	return covered(read, allowed) && covered(read, scope)
}

func covered(read, allowed []string) bool {
	for _, d := range read {
		found := false
		for _, x := range allowed {
			found = found || x == d
		}
		if !found {
			return false
		}
	}
	return true
}

// reground rewrites a stored answer whose text names what its plan does not, and stores the rewrite under the same
// key, so a wrong text kept before the words check is never served again.
func (a *Asker) reground(ctx context.Context, c *Call, old *Answer, checked *Checked) error {
	if old.State != StateAnswered || old.Plan == nil {
		return nil
	}
	text, ok := groundedText(old, checked, c.Scope)
	if ok {
		return nil
	}
	old.Text = text
	return a.Store.SaveAnswer(ctx, c.Scope.Family, old)
}

// regroundStored is a finished ask's stored answer with its text checked against its plan again.
func regroundStored(c *Call, p *Pending) Answer {
	ans := *p.Answer
	if ans.Plan == nil {
		return ans
	}
	if checked, err := Check(c.Scope, *ans.Plan); err == nil {
		checked.Notes = p.Notes
		ans.Text, _ = groundedText(&ans, &checked, c.Scope)
	}
	if HasPlaceholder(ans.Text) {
		return cannot(ans.AskID, "CEAP could not write this answer from its numbers, so it shows no number. Ask it in other words.")
	}
	return ans
}

// reused is a stored answer of the same plan for this ask. The lines that say how CEAP read the question's own words
// are rebuilt from this question, so an answer first asked as "left" never says it read "left" for "churned".
func reused(old Answer, id string, cause bool, c *Call, checked *Checked) Answer {
	out := old
	out.ReusedFrom = &Reused{AskID: old.AskID, AskedAt: old.AskedAt}
	out.AskID = id
	out.CostUSD = 0
	out.Limits = slices.DeleteFunc(slices.Clone(old.Limits), func(l string) bool { return quotesQuestion(l) || unitSentence(l) })
	out.Text = dropUnitSentence(old.Text)
	if line := checked.unitLine; line != "" {
		out.Text = strings.TrimSpace(out.Text + " " + line)
		out.Limits = append(out.Limits, line)
	}
	for _, line := range checked.Notes {
		if quotesQuestion(line) && !containsLine(out.Limits, line) {
			out.Limits = append(out.Limits, line)
		}
	}
	for _, line := range c.checks {
		if !containsLine(out.Limits, line) {
			out.Limits = append(out.Limits, line)
		}
	}
	if cause && !containsLine(out.Limits, NotCause) {
		out.Limits = append(out.Limits, NotCause)
		out.Offer = testOffer(c.Questions)
	}
	return out
}

// unitSentence says whether an answer line says it counts the table's rows, not the thing its question counted.
func unitSentence(line string) bool { return unitLineStart.MatchString(line) }

var unitLineStart = regexp.MustCompile(`^This counts [^.]+, not [^.:]+:`)

// dropUnitSentence drops the line a stored answer's text ends with when it counted rows, not its question's thing: a
// reused answer says it again only when this question counts another thing too.
func dropUnitSentence(text string) string {
	if i := strings.Index(text, " This counts "); i >= 0 && unitSentence(text[i+1:]) {
		return strings.TrimSpace(text[:i] + " " + afterSentence(text[i+1:]))
	}
	return text
}

func afterSentence(s string) string {
	if i := strings.Index(s, ". "); i >= 0 {
		return s[i+2:]
	}
	return ""
}

// quotesQuestion says whether an answer line says how CEAP read a word of the question it was asked with.
func quotesQuestion(line string) bool {
	return strings.HasPrefix(line, "CEAP read ") || strings.HasPrefix(line, "CEAP's check refused")
}

func containsLine(lines []string, s string) bool {
	for _, l := range lines {
		if l == s {
			return true
		}
	}
	return false
}

func running(p *Pending, c *Checked) Answer {
	return Answer{State: StateRunning, AskID: p.AskID, ReadAs: ReadAs(c), Plan: &c.Plan, Text: "CEAP is running the query. Read this ask again in a few seconds."}
}

// start reserves the run's cost under the athena kind and starts every query of the plan.
func (a *Asker) start(ctx context.Context, c *Call, id string, checked *Checked, cause bool) (Pending, error) {
	heavy := !checked.Table.Cube
	cost := CubeReserveUSD
	if heavy {
		cost = estimateUSD(checked.Table.Bytes) * 4
		if cost > MaxHeavyUSD {
			return Pending{}, refuse("this question reads the whole base table and may cost %.2f USD, over the %.2f USD a free ask may spend", cost, MaxHeavyUSD)
		}
	}
	res := ""
	if !heavy {
		var err error
		if res, err = a.Budget.Reserve(ctx, c.Scope.Unit, KindAthena, cost); err != nil {
			return Pending{}, fmt.Errorf("reserve the query cost: %w", err)
		}
	}
	q := Render(checked)
	p := Pending{AskID: id, State: StateRunning, Plan: &checked.Plan, Heavy: heavy, Reservation: res, Unit: c.Scope.Unit, Cause: cause, Notes: checked.Notes, UnitLine: checked.unitLine, GroupNoun: checked.groupNoun, StartedAt: a.stamp(), ModelUSD: c.modelUSD}
	for _, x := range []struct {
		sql string
		out *string
	}{{q.SQL, &p.Queries.Main}, {q.Total, &p.Queries.Total}, {q.Hidden, &p.Queries.Hidden}, {q.Digests, &p.Queries.Digests}, {q.Kept, &p.Queries.Kept}} {
		if x.sql == "" {
			continue
		}
		if err := athenarun.CheckRowLimit(x.sql, 0); err != nil && x.out != &p.Queries.Digests {
			return Pending{}, fmt.Errorf("check the row limit: %w", err)
		}
		var err error
		if *x.out, err = a.Runner.Start(ctx, Job{SQL: x.sql, Heavy: heavy, Bytes: checked.Table.Bytes, Unit: c.Scope.Unit}); err != nil {
			return Pending{}, fmt.Errorf("start the query: %w", err)
		}
	}
	return p, nil
}

func estimateUSD(scanned int64) float64 {
	return float64(max(scanned, MinScanBytes)) / 1e12 * USDPerTB
}

func (a *Asker) waitFor(ctx context.Context, c *Call, p *Pending, checked *Checked) (Answer, error) {
	wait := a.Wait
	if wait == 0 {
		wait = DefaultWait
	}
	deadline := a.Now().Add(wait)
	for {
		ans, done, err := a.finish(ctx, c, p, checked)
		if err != nil || done {
			return ans, err
		}
		if !a.Now().Before(deadline) {
			return running(p, checked), a.Store.SaveAsk(ctx, c.Scope.Family, p)
		}
		if err := a.Sleep(ctx, pollEvery); err != nil {
			return Answer{}, err
		}
	}
}

// Resume reads a running or finished free ask by id and finishes it when its queries are done.
func (a *Asker) Resume(ctx context.Context, c *Call, id string) (Answer, bool, error) {
	p, ok, err := a.Store.ReadAsk(ctx, c.Scope.Family, id)
	if err != nil || !ok {
		return Answer{}, false, err
	}
	if p.Answer != nil {
		if !covered(p.Answer.Read, c.Allowed) {
			return Answer{}, false, nil
		}
		return regroundStored(c, &p), true, nil
	}
	if p.State == StateClarify {
		return Answer{State: StateClarify, AskID: id, Readings: p.Readings}, true, nil
	}
	checked, err := Check(c.Scope, *p.Plan)
	if err != nil {
		return cannot(id, "The data changed since this ask started; ask again."), true, nil
	}
	if !readsAllowed(c.Scope.Datasets(), c.Allowed, &checked) {
		return Answer{}, false, nil
	}
	checked.Notes, checked.unitLine, checked.groupNoun = p.Notes, p.UnitLine, p.GroupNoun
	ans, done, err := a.finish(ctx, c, &p, &checked)
	if err != nil || done {
		return ans, true, err
	}
	return running(&p, &checked), true, nil
}

type polled struct {
	rows    [][]string
	scanned int64
}

func (a *Asker) pollAll(ctx context.Context, q QueryIDs) (got map[string]polled, done bool, err error) {
	out := map[string]polled{}
	for name, id := range map[string]string{"main": q.Main, "total": q.Total, "hidden": q.Hidden, "digests": q.Digests, "kept": q.Kept} {
		if id == "" {
			continue
		}
		rows, scanned, done, err := a.Runner.Poll(ctx, id)
		if err != nil {
			return nil, false, fmt.Errorf("read query %s: %w", id, err)
		}
		if !done {
			return nil, false, nil
		}
		out[name] = polled{rows, scanned}
	}
	return out, true, nil
}

func hiddenCount(rows [][]string) int {
	if len(rows) == 0 || len(rows[0]) == 0 {
		return 0
	}
	n, _ := strconv.Atoi(rows[0][0])
	return n
}
