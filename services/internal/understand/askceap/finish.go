package askceap

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// finish reads the finished queries of a free ask into its answer: numbers, phrases, words, then stores it.
func (a *Asker) finish(ctx context.Context, c *Call, p *Pending, checked *Checked) (Answer, bool, error) {
	got, done, err := a.pollAll(ctx, p.Queries)
	if err != nil {
		slog.WarnContext(ctx, "free ask query failed", "ask", p.AskID, "error", err)
		ans := cannot(p.AskID, "The query behind this answer failed, so CEAP shows no number. Ask it in other words.")
		ans.ReadAs, ans.SQL, ans.Plan = ReadAs(checked), Render(checked).SQL, &checked.Plan
		return ans, true, a.Budget.Settle(ctx, p.Reservation, 0)
	}
	if !done {
		return Answer{}, false, nil
	}
	var scanned int64
	for _, x := range got {
		scanned += max(x.scanned, MinScanBytes)
	}
	r := readResult(checked, got)
	before := c.modelUSD
	reason := noNumber(checked, &r)
	var ans Answer
	if reason == "" {
		ans = a.buildAnswer(ctx, c, p, checked, &r)
		if HasPlaceholder(ans.Text) {
			reason = "CEAP could not write this answer from its numbers, so it shows no number. Ask it in other words."
		}
	}
	if reason != "" {
		ans = cannot(p.AskID, reason)
		ans.ReadAs, ans.SQL, ans.Plan = ReadAs(checked), Render(checked).SQL, &checked.Plan
		return ans, true, a.Budget.Settle(ctx, p.Reservation, float64(scanned)/1e12*USDPerTB)
	}
	ans.Scanned = scanned
	ans.CostUSD = float64(scanned)/1e12*USDPerTB + p.ModelUSD + c.modelUSD - before
	if err := a.Budget.Settle(ctx, p.Reservation, float64(scanned)/1e12*USDPerTB); err != nil {
		return Answer{}, false, fmt.Errorf("settle the query cost: %w", err)
	}
	if err := a.keep(ctx, c, p, checked, &ans); err != nil {
		return Answer{}, false, err
	}
	return ans, true, nil
}

func (a *Asker) buildAnswer(ctx context.Context, c *Call, p *Pending, checked *Checked, r *Result) Answer {
	n := BuildNumbers(checked, r)
	phrases := BuildPhrases(checked, n)
	readAs := ReadAs(checked)
	ans := Answer{State: StateAnswered, AskID: p.AskID, ReadAs: readAs, Numbers: n, Phrases: phrases, Strength: StrengthObserved,
		SQL: Render(checked).SQL, Version: checked.Table.Version, DataDate: c.Scope.DateOf(checked.Table.Dataset), HiddenGroups: r.Hidden, Plan: &checked.Plan,
		Read: readList(checked), Rows: r.Groups, AskedAt: a.stamp(), Key: ReuseKey(c.Scope, checked)}
	ans.Text = a.words(ctx, c, readAs, checked, r, phrases)
	if line := checked.unitLine; line != "" {
		ans.Text = strings.TrimSpace(ans.Text + " " + line)
		ans.Limits = append(ans.Limits, line)
	}
	if line := checked.scopeLine(); line != "" {
		ans.Text = strings.TrimSpace(ans.Text + " " + line)
		ans.Limits = append(ans.Limits, line)
	}
	if line := checked.tieText(r, phrases); line != "" {
		slog.InfoContext(ctx, "plan check: tie", "line", line, "shown", len(r.Groups), "limit", checked.Plan.Limit)
		ans.Text = strings.TrimSpace(ans.Text + " " + line)
		ans.Limits = append(ans.Limits, line)
	}
	if line := copiesText(checked, phrases); line != "" {
		ans.Text = strings.TrimSpace(ans.Text + " " + line)
		ans.Limits = append(ans.Limits, line)
	}
	if v, ok := n[LeftOutName]; ok && len(checked.Plan.Groups) > 0 {
		ans.Limits = append(ans.Limits, fmt.Sprintf("Numbers are after the clean rules, which leave out %s.", checked.rowCount(v)))
	}
	ans.Limits = append(ans.Limits, checked.Notes...)
	if r.Hidden > 0 {
		ans.Limits = append(ans.Limits, phrases["hidden_groups"]+".")
	}
	if r.More {
		ans.Limits = append(ans.Limits, fmt.Sprintf("Shows the first %d groups; more groups exist.", len(r.Groups)))
	}
	if p.Cause {
		ans.Limits = append(ans.Limits, NotCause)
		ans.Offer = testOffer(c.Questions)
	}
	return ans
}

func readResult(checked *Checked, got map[string]polled) Result {
	r := Result{Groups: ReadRows(checked, got["main"].rows), Hidden: hiddenCount(got["hidden"].rows), More: MoreGroups(checked, got["main"].rows)}
	if len(checked.Plan.Groups) == 0 && len(r.Groups) > 0 {
		r.Hidden = 0
	}
	if t, ok := got["total"]; ok {
		r.Total = ReadTotal(checked, t.rows)
	}
	if d, ok := got["digests"]; ok {
		AddQuantiles(checked, r.Groups, d.rows)
	}
	if k, ok := got["kept"]; ok {
		r.LeftOut = leftOut(k.rows)
	}
	return r
}

// noNumber is why a result gives no number: a query that found no row, no group big enough, or a measure no group
// holds a value for.
func noNumber(checked *Checked, r *Result) string {
	if len(r.Groups) == 0 && r.Hidden == 0 {
		return FoundNothing
	}
	if len(r.Groups) == 0 && len(checked.Plan.Groups) == 0 {
		return "Fewer than 20 rows match this question, and CEAP shows no count under 20, so it shows no number."
	}
	if len(r.Groups) == 0 {
		return "No group holds at least 20 rows for this question, so CEAP shows no number."
	}
	if m, missing := missingMeasure(checked, r); missing {
		return fmt.Sprintf("The query found no value for %s in this data, so CEAP shows no number.", checked.oneMeasureWords(m))
	}
	return ""
}

// missingMeasure is the first measure that no group holds a value for, such as a mean the grain keeps no sums for.
func missingMeasure(c *Checked, r *Result) (Measure, bool) {
	for _, m := range c.Plan.Measures {
		found := false
		for _, g := range r.Groups {
			_, ok := g.Values[m.Name]
			found = found || ok
		}
		if !found {
			return m, true
		}
	}
	return Measure{}, false
}

func leftOut(rows [][]string) float64 {
	if len(rows) == 0 {
		return 0
	}
	return max(number(rows[0], 0), 0)
}

// copiesText says that every count adds up the copies of one window, and what one copy holds when there is one count.
func copiesText(c *Checked, phrases Phrases) string {
	copies := c.Table.Copies
	if copies < 2 || !c.countsRows() {
		return ""
	}
	for _, m := range c.Plan.Measures {
		if p, ok := phrases[PerCopyPrefix+m.Name]; ok {
			return fmt.Sprintf("The data holds %d copies of one window; one copy holds %s.", copies, p)
		}
	}
	return fmt.Sprintf("The data holds %d copies of one window, so each count is %d times one copy.", copies, copies)
}

const ofTotal = " of the total"

// FoundNothing is the answer to a query that matched no row: CEAP found nothing, which says nothing of the 20-row floor.
const FoundNothing = "CEAP found no rows that match this question in the data, so it shows no number. Ask it in other words if you expected some."

func readList(c *Checked) []string {
	out := []string{c.Table.Dataset}
	if c.Lookup != nil {
		out = append(out, c.Lookup.Dataset)
	}
	for _, i := range c.usedLinks() {
		out = append(out, c.Table.Links[i].Dataset)
	}
	return out
}

// words asks the model for the words around the number phrases; code's own text is used when its words fail.
func (a *Asker) words(ctx context.Context, c *Call, readAs string, checked *Checked, r *Result, phrases Phrases) string {
	fallback := FillCode(DefaultText(checked, r), phrases)
	if len(r.Groups) == 0 || len(r.Groups) > 4 || checked.tieText(r, phrases) != "" {
		return fallback
	}
	words := a.Words
	if words == nil {
		words = a.Model
	}
	text, err := a.converseWith(ctx, c, words, phraseSystem, PhrasePrompt(readAs, phrases))
	if err != nil {
		slog.WarnContext(ctx, "phrase call failed", "error", err)
		return fallback
	}
	out, err := Fill(text, phrases)
	if cw := checked.changeWords(); cw != "" {
		out = strings.Replace(out, cw+cw, cw, 1)
	}
	out = checked.dropRepeatedBlank(dropRepeatedCount(dropRepeatedTotal(out, phrases), phrases))
	if err == nil {
		err = checked.checkText(out, readAs, phrases, r, c.Scope)
	}
	if err != nil || causeWords.MatchString(text) {
		slog.InfoContext(ctx, "phrase refused", "error", err)
		return fallback
	}
	return out
}

// checkText refuses the model's filled text unless it names only what the plan holds, says what it counted, and keeps
// its numbers where they belong.
func (c *Checked) checkText(out, readAs string, phrases Phrases, r *Result, s *Scope) error {
	for _, check := range []func() error{
		func() error { return CheckWords(out, readAs, phrases, r.Groups, c.Notes, s) },
		func() error { return c.checkSubject(out, phrases) },
		func() error { return c.checkThereWere(out, phrases) },
		func() error { return c.checkNounAfter(out, phrases) },
		func() error { return c.checkTimeBeforeNumber(out, phrases) },
		func() error { return c.checkLeadNumbers(out, phrases, r.Groups) },
	} {
		if err := check(); err != nil {
			return err
		}
	}
	if c.offHomeWords(out) {
		return fmt.Errorf("%w: a code named in words it does not mean", ErrUngrounded)
	}
	return nil
}

func (a *Asker) keep(ctx context.Context, c *Call, p *Pending, checked *Checked, ans *Answer) error {
	planKey := PlanKey(checked)
	if prev, ok, err := a.Store.ReadPlanAnswer(ctx, c.Scope.Family, planKey); err != nil {
		return err
	} else if ok && prev.Version != ans.Version && covered(prev.Read, c.Allowed) {
		ans.Previous = &Previous{Version: prev.Version, Numbers: prev.Numbers, AskedAt: prev.AskedAt}
	}
	if err := a.Store.SaveAnswer(ctx, c.Scope.Family, ans); err != nil {
		return err
	}
	if err := a.Store.SavePlanAnswer(ctx, c.Scope.Family, planKey, ans); err != nil {
		return err
	}
	p.Answer = ans
	if err := a.Store.SaveAsk(ctx, c.Scope.Family, p); err != nil {
		return err
	}
	a.writeEntry(ctx, c, ans)
	return nil
}

func (a *Asker) writeEntry(ctx context.Context, c *Call, ans *Answer) {
	if a.Knowledge == nil {
		return
	}
	text := clip(fmt.Sprintf("Question: %s. Answer: %s Strength: %s. SQL: %s Data: version %d.", ans.ReadAs, ans.Text, ans.Strength, ans.SQL, ans.Version))
	e := Entry{ID: fmt.Sprintf("%s#v%d#answer#free#%s", c.Scope.Family, ans.Version, ans.Key), Text: text,
		Meta: Meta{Unit: c.Scope.Unit, Family: c.Scope.Family, Dataset: ans.Read[0], Read: ans.Read, Version: ans.Version, Kind: KindAnswer,
			WrittenAt: ans.AskedAt[:min(10, len(ans.AskedAt))], Strength: ans.Strength}}
	if CheckEntry(e, nil) != nil {
		return
	}
	if err := a.Knowledge.Write(ctx, []Entry{e}); err != nil {
		slog.WarnContext(ctx, "write the answer entry", "error", err)
	}
}

// dropRepeatedTotal takes out an "of the total" the model wrote after a share that already says it, or after a share
// that names its counts, and a total the model wrote again after a share that holds it: "91.6% (49,103 of 53,623
// invoices) of 53,623 invoices after the clean rules (5 rows left out)" keeps only the clean-rules note of the total.
func dropRepeatedTotal(out string, phrases Phrases) string {
	out = strings.ReplaceAll(out, ofTotal+ofTotal, ofTotal)
	for name, p := range phrases {
		if !strings.HasPrefix(name, "share_") || !strings.HasSuffix(p, ")") {
			continue
		}
		out = strings.ReplaceAll(out, p+ofTotal, p)
		for tname, t := range phrases {
			count, note, _ := strings.Cut(t, afterCleanWords)
			if !strings.HasPrefix(tname, "total_") || !strings.Contains(p, " of "+count+")") {
				continue
			}
			if note != "" {
				note = afterCleanWords + note
			}
			out = strings.ReplaceAll(out, p+" of the "+t, p+note)
			out = strings.ReplaceAll(out, p+" of "+t, p+note)
		}
	}
	return out
}

// scopeLine names the table an answer read when the family holds other tables whose one row is the same thing, such
// as the readings of one station and of every station: the same question on the other table gives another number.
func (c *Checked) scopeLine() string {
	if len(c.twins) == 0 {
		return ""
	}
	others := make([]string, len(c.twins))
	for i, t := range c.twins {
		others[i] = words(t)
	}
	return fmt.Sprintf("This reads %s; the family also holds %s, whose rows are %s too, so the same question there gives another number.",
		words(c.Table.Dataset), strings.Join(others, " and "), c.rowNoun())
}
