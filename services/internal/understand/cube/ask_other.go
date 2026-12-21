package cube

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// sensitiveName is a column no question groups people by: a protected trait is never a lever.
var sensitiveName = regexp.MustCompile(`(?i)gender|^sex$|race|ethnic|religio|senior|^age$|_age$|disab|marital|partner|dependent|nationality`)

func (g grammar) dimension(col string) bool {
	return col != "" && !slices.Contains(g.hidden, col) && !sensitiveName.MatchString(col)
}

// rateBy is one "which <segment> has the highest <outcome> rate" answer over cells keyed by value.
// rateBy is the outcome rate by each kept cell, highest first; top is the highest one, as an action's Where names it.
func rateBy(cells []Cell, label func(Cell) string) (text, top string, n numbers, share float64, ok bool) {
	var kept []Cell
	var events float64
	for _, c := range cells {
		if c.N["rows"] >= MinQuestionEvents && label(c) != "" {
			kept = append(kept, c)
			events += c.N["outcome"]
		}
	}
	if len(kept) < 2 || events == 0 {
		return "", "", nil, 0, false
	}
	slices.SortStableFunc(kept, func(a, b Cell) int { return cmp.Or(cmp.Compare(rate(b), rate(a)), strings.Compare(label(a), label(b))) })
	n = newNumbers()
	shown := kept[:min(MaxRateParts, len(kept))]
	parts := make([]string, 0, len(shown)+1)
	for i, c := range shown {
		r := n.put(fmt.Sprintf("rate_%d", i), 100*rate(c), 2)
		n.put(fmt.Sprintf("events_%d", i), c.N["outcome"], 0)
		n.put(fmt.Sprintf("rows_%d", i), c.N["rows"], 0)
		putLabel(n, fmt.Sprintf("label_%d", i), label(c))
		parts = append(parts, fmt.Sprintf("%s %s%% (%s of %s)", label(c), fmtN(r, 2), fmtN(c.N["outcome"], 0), fmtN(c.N["rows"], 0)))
	}
	if more := len(kept) - len(shown); more > 0 {
		parts = append(parts, fmt.Sprintf("and %s more", fmtN(n.put("more", float64(more), 0), 0)))
	}
	top = fmt.Sprintf("%s, %s%% (%s of %s)", label(kept[0]), fmtN(n["rate_0"], 2), fmtN(kept[0].N["outcome"], 0), fmtN(kept[0].N["rows"], 0))
	return strings.Join(parts, "; "), top, n, kept[0].N["outcome"] / events, true
}

// putLabel stores the numbers a cell's label shows, such as the ends of an amount band, as the label writes them.
func putLabel(n numbers, name, label string) {
	for j, tok := range groundNumber.FindAllString(label, -1) {
		clean := strings.ReplaceAll(tok, ",", "")
		digits := 0
		if _, frac, ok := strings.Cut(clean, "."); ok {
			digits = len(frac)
		}
		n.put(fmt.Sprintf("%s_%d", name, j), mustFloat(clean), digits)
	}
}

// outcomeWords names an outcome column in plain words: is_fraud reads "fraud".
func outcomeWords(col string) string { return strings.TrimPrefix(words(col), "is ") }

func (g grammar) snapshot(ctx context.Context) ([]found, []string, error) {
	p := g.p
	var cubes [3]Cells
	for i, keys := range [][]string{{"band"}, {"kind", "band"}, {"kind", "band", "extra"}} {
		grain := "segment"
		if i == 0 {
			grain = "base"
		}
		c, err := g.read(ctx, grain, keys, outcomeValues(p))
		if err != nil {
			return nil, nil, err
		}
		cubes[i] = c
	}
	tenure, segments, pairs := cubes[0], cubes[1], cubes[2]
	out, strongest := g.segmentQuestions(segments)
	if f, ok := g.snapshotTenure(tenure); ok {
		out = append(out, f)
	}
	if f, ok := g.snapshotMoney(tenure); ok {
		out = append(out, f)
	}
	if f, ok := g.snapshotPair(pairs, strongest); ok {
		out = append(out, f, g.snapshotTest(&f))
	}
	first := "One snapshot with no time column: CEAP cannot see when a customer left or what changed before."
	if p.TenureFrom != "" {
		first = "One row per customer with the date they joined: CEAP reads how long each stayed, not what changed before a customer left."
	}
	cannot := []string{first, "No dated change of price or rule: CEAP cannot run a natural experiment on this copy."}
	if p.Tenure == "" {
		cannot = append(cannot, "No tenure column: CEAP cannot say how long customers stayed.")
	}
	return out, cannot, nil
}

// segmentQuestions asks the outcome rate by each segment column, the 6 that spread it most, and names the strongest.
func (g grammar) segmentQuestions(segments Cells) (out []found, strongest string) {
	p := g.p
	outcome := outcomeWords(p.Outcome)
	by := map[string][]Cell{}
	var kinds []string
	for _, c := range segments.Rows {
		if !g.dimension(c.Key[0]) {
			continue
		}
		if by[c.Key[0]] == nil {
			kinds = append(kinds, c.Key[0])
		}
		by[c.Key[0]] = append(by[c.Key[0]], c)
	}
	slices.SortStableFunc(kinds, func(a, b string) int { return cmp.Or(cmp.Compare(spread(by[b]), spread(by[a])), strings.Compare(a, b)) })
	for _, k := range kinds[:min(MaxSegmentQuestions, len(kinds))] {
		text, top, n, share, ok := rateBy(by[k], func(c Cell) string { return c.Key[1] })
		if !ok {
			continue
		}
		ask := fmt.Sprintf("Which %s has the highest %s rate?", words(k), outcome)
		if twoValued(by[k]) {
			ask = fmt.Sprintf("Does %s go with a higher %s rate?", words(k), outcome)
		}
		q := Question{ID: "segment_" + k, Text: ask, Template: "customer.segment.rate",
			Slots: map[string]string{"segment": words(k), "outcome": outcome}, Metric: outcome + " rate", Formula: "customers with " + outcome + " over customers, by " + words(k),
			Columns: []string{k, p.Outcome}, Method: MethodAggregate, Readiness: ReadyNow}
		a := Answer{Strength: StrengthObserved, SQL: []string{segments.SQL}, Numbers: n, Where: fmt.Sprintf("the customers with %s %s, the highest %s rate", words(k), top, outcome),
			Text: fmt.Sprintf("%s rate by %s, highest first: %s. %s goes with %s here; this does not say why.", sentence(outcome), words(k), text, sentence(outcome), words(k))}
		out = append(out, found{q: q, a: a, lever: standsOut(by[k], ActKeep), support: g.rows, share: share, what: fmt.Sprintf("%s of customers with %s, in the highest-rate %s", pct(share), outcome, words(k))})
	}
	if len(kinds) > 0 {
		strongest = kinds[0]
	}
	return out, strongest
}

// MinRateTimes is how many times the overall rate a segment's rate must reach before an action targets it: a plan at 8.5%
// against 8.0% overall is noise to act on.
const MinRateTimes = 1.25

// standsOut is the lever when the highest-rate value of a segment reaches MinRateTimes times the overall rate, else none.
func standsOut(cells []Cell, lever string) string {
	var rows, events, top float64
	for _, c := range cells {
		rows, events = rows+c.N["rows"], events+c.N["outcome"]
		if c.N["rows"] >= MinQuestionEvents {
			top = max(top, rate(c))
		}
	}
	if rows == 0 || events == 0 || top < MinRateTimes*events/rows {
		return ""
	}
	return lever
}

// spread is how far the outcome rate moves across a segment's values: highest less lowest rate.
func spread(cells []Cell) float64 {
	var rates []float64
	for _, c := range cells {
		if c.N["rows"] >= MinQuestionEvents {
			rates = append(rates, rate(c))
		}
	}
	if len(rates) < 2 {
		return 0
	}
	return slices.Max(rates) - slices.Min(rates)
}

func (g grammar) snapshotTenure(tenure Cells) (found, bool) {
	p := g.p
	if p.Tenure == "" {
		return found{}, false
	}
	text, top, n, share, ok := rateBy(tenure.Rows, func(c Cell) string { return words(p.Tenure) + " " + c.Key[0] })
	if !ok {
		return found{}, false
	}
	outcome := outcomeWords(p.Outcome)
	q := Question{ID: "tenure_rate", Text: fmt.Sprintf("Which %s band has the highest %s rate?", words(p.Tenure), outcome), Template: "customer.tenure.rate",
		Slots: map[string]string{"segment": words(p.Tenure) + " band", "outcome": outcome}, Metric: outcome + " rate", Formula: "customers with " + outcome + " over customers, by " + words(p.Tenure) + " band",
		Columns: []string{p.Tenure, p.Outcome}, Method: MethodAggregate, Readiness: ReadyNow}
	a := Answer{Strength: StrengthObserved, SQL: []string{tenure.SQL}, Numbers: n, Where: fmt.Sprintf("the customers at %s, the highest %s rate", top, outcome),
		Text: fmt.Sprintf("%s rate by %s band, highest first: %s.", sentence(outcome), words(p.Tenure), text)}
	return found{q: q, a: a, lever: standsOut(tenure.Rows, ActKeep), support: g.rows, share: share + spread(tenure.Rows), what: "the highest band's customers and the spread across bands"}, true
}

func (g grammar) snapshotMoney(tenure Cells) (found, bool) {
	p := g.p
	if len(p.Measures) == 0 {
		return found{}, false
	}
	m := p.Measures[0]
	var risk, all float64
	var top Cell
	for _, c := range tenure.Rows {
		risk, all = risk+c.N["o_"+m], all+c.N["s_"+m]
		if c.N["o_"+m] > top.N["o_"+m] && c.N["rows"] >= MinQuestionEvents {
			top = c
		}
	}
	if all == 0 || top.Key == nil {
		return found{}, false
	}
	n := newNumbers()
	outcome := outcomeWords(p.Outcome)
	text := fmt.Sprintf("Customers with %s hold %s of %s in %s (%s). The most, %s, is in %s %s, where %s of %s customers have %s (%s).",
		outcome, fmtN(n.put("risk", risk, 0), 0), fmtN(n.put("all", all, 0), 0), words(m), pctN(n, "risk_share", risk/all),
		fmtN(n.put("top_risk", top.N["o_"+m], 0), 0), words(p.Tenure), top.Key[0], fmtN(n.put("top_events", top.N["outcome"], 0), 0),
		fmtN(n.put("top_rows", top.N["rows"], 0), 0), outcome, pctN(n, "top_rate", rate(top)))
	putLabel(n, "band", top.Key[0])
	q := Question{ID: "money_at_risk", Text: fmt.Sprintf("How much %s leaves with customers who have %s, and from which %s band?", words(m), outcome, words(p.Tenure)),
		Template: "customer.money.risk", Slots: map[string]string{"money": words(m), "outcome": outcome, "segment": words(p.Tenure) + " band"}, Metric: "money at risk",
		Formula: "sum of " + words(m) + " on customers with " + outcome, Columns: []string{m, p.Outcome, p.Tenure}, Method: MethodAggregate, Readiness: ReadyNow}
	a := Answer{Strength: StrengthObserved, SQL: []string{tenure.SQL}, Numbers: n, Text: text,
		Where: fmt.Sprintf("the customers at %s %s, who hold the most %s at risk", words(p.Tenure), top.Key[0], words(m))}
	return found{q: q, a: a, lever: ActKeep, support: g.rows, share: risk / all, what: fmt.Sprintf("%s of %s", pct(risk/all), words(m))}, true
}

// snapshotPair is the segment and tenure band that hold the most customers with the outcome.
func (g grammar) snapshotPair(pairs Cells, kind string) (found, bool) {
	p := g.p
	if p.Tenure == "" {
		return found{}, false
	}
	var best Cell
	var events float64
	for _, c := range pairs.Rows {
		if kind == "" || c.N["rows"] < MinQuestionEvents {
			continue
		}
		if c.Key[0] == kind {
			events += c.N["outcome"]
			if c.N["outcome"] > best.N["outcome"] {
				best = c
			}
		}
	}
	if best.Key == nil || events == 0 {
		return found{}, false
	}
	n := newNumbers()
	outcome := outcomeWords(p.Outcome)
	putLabel(n, "value", best.Key[1])
	putLabel(n, "band", best.Key[2])
	text := fmt.Sprintf("%s %s at %s %s holds %s of %s customers with %s (%s); %s of its %s customers have it (%s).",
		sentence(words(best.Key[0])), best.Key[1], words(p.Tenure), best.Key[2], fmtN(n.put("events", best.N["outcome"], 0), 0), fmtN(n.put("all_events", events, 0), 0), outcome,
		pctN(n, "share", best.N["outcome"]/events), fmtN(best.N["outcome"], 0), fmtN(n.put("rows", best.N["rows"], 0), 0), pctN(n, "rate", rate(best)))
	q := Question{ID: "pair_" + best.Key[0], Text: fmt.Sprintf("Which %s and %s band hold the most customers with %s?", words(best.Key[0]), words(p.Tenure), outcome),
		Template: "customer.pair.events", Slots: map[string]string{"segment": words(best.Key[0]), "band": words(p.Tenure) + " band", "outcome": outcome}, Metric: outcome + " customers",
		Formula: "customers with " + outcome + " by " + words(best.Key[0]) + " and " + words(p.Tenure) + " band", Columns: []string{best.Key[0], p.Tenure, p.Outcome},
		Method: MethodAggregate, Readiness: ReadyNow}
	q.Slots["value"], q.Slots["band_value"] = best.Key[1], best.Key[2]
	a := Answer{Strength: StrengthObserved, SQL: []string{pairs.SQL}, Numbers: n, Text: text,
		Where: fmt.Sprintf("the %s %s customers at %s %s: %s with %s, %s of all with %s", words(best.Key[0]), best.Key[1], words(p.Tenure), best.Key[2],
			fmtN(best.N["outcome"], 0), outcome, pctN(n, "share", best.N["outcome"]/events), outcome)}
	return found{q: q, a: a, lever: ActOffer, support: g.rows, share: best.N["outcome"] / events, what: fmt.Sprintf("%s of customers with %s", pct(best.N["outcome"]/events), outcome)}, true
}

// twoValued is a segment of two values, such as true and false.
func twoValued(cells []Cell) bool {
	values := map[string]bool{}
	for _, c := range cells {
		values[c.Key[1]] = true
	}
	return len(values) == 2
}

func (g grammar) snapshotTest(pair *found) found {
	p := g.p
	outcome := outcomeWords(p.Outcome)
	seg, value, band := pair.q.Slots["segment"], pair.q.Slots["value"], pair.q.Slots["band_value"]
	q := Question{ID: "offer_test", Text: fmt.Sprintf("Does an offer to %s %s customers at %s %s cut %s?", seg, value, words(p.Tenure), band, outcome),
		Template: "customer.offer.test", Slots: map[string]string{"segment": seg, "value": value, "band": band, "outcome": outcome}, Metric: outcome + " rate",
		Formula: outcome + " rate of offered against held-out customers", Columns: pair.q.Columns, Method: MethodTest, Readiness: NeedsTest,
		Test: &Test{Unit: "customer", Size: "half of the " + seg + " " + value + " customers at " + words(p.Tenure) + " " + band + " get the offer, half are held out",
			Duration: "3 months, then a new version of the data", Who: "the retention team"}}
	a := Answer{Strength: StrengthObserved, Numbers: pair.a.Numbers, SQL: pair.a.SQL,
		Text:   fmt.Sprintf("No offer ran in this data, so it holds no answer. %s", "A test needs a new version of the data: this copy is one snapshot."),
		Limits: []string{"A test needs new data: a dataset that gets no new versions cannot report on it."}}
	return found{q: q, a: a, lever: ActOffer, support: pair.support, share: pair.share, what: pair.what}
}

func (g grammar) transaction(ctx context.Context) ([]found, []string, error) {
	p := g.p
	types, err := g.read(ctx, "type", []string{"kind"}, transactionValues(p))
	if err != nil {
		return nil, nil, err
	}
	bands, err := g.read(ctx, "band", []string{"band"}, transactionValues(p))
	if err != nil {
		return nil, nil, err
	}
	out := g.rateQuestions(types, bands)
	if f, ok := g.moneyByType(types); ok {
		out = append(out, f)
	}
	if p.Outcome == "" {
		more, err := g.volumeQuestions(ctx, bands)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, more...)
	}
	if p.Outcome != "" {
		f, ok, err := g.rateByTime(ctx)
		if err != nil {
			return nil, nil, err
		}
		if ok {
			out = append(out, f)
		}
	}
	cannot := []string{"Personal and key columns are not dimensions: CEAP cannot rank single customers, cards or accounts here."}
	if p.Outcome == "" {
		cannot = append(cannot, fmt.Sprintf("No outcome column on the %s: CEAP cannot say which %s went wrong.", rowsNoun(p), rowsNoun(p)))
	}
	return out, cannot, nil
}

// rateQuestions asks the outcome rate by type and by amount band.
func (g grammar) rateQuestions(types, bands Cells) []found {
	p := g.p
	var out []found
	if p.Outcome != "" {
		outcome := outcomeWords(p.Outcome)
		dims := []struct {
			id, dim string
			cells   Cells
			col     string
		}{{"type", words(p.Type), types, p.Type}, {"band", words(p.Amount) + " band", bands, p.Amount}}
		for i := range dims {
			by := &dims[i]
			if by.col == "" || len(by.cells.Rows) < 2 {
				continue
			}
			text, top, n, share, ok := rateBy(by.cells.Rows, func(c Cell) string { return BandWords(c.Key[0]) })
			if !ok {
				continue
			}
			q := Question{ID: "rate_" + by.id, Text: fmt.Sprintf("Which %s has the highest %s rate?", by.dim, outcome), Template: "transaction.rate",
				Slots: map[string]string{"dimension": by.dim, "outcome": outcome}, Metric: outcome + " rate", Formula: "rows with " + outcome + " over rows, by " + by.dim,
				Columns: []string{by.col, p.Outcome}, Method: MethodAggregate, Readiness: ReadyNow}
			a := Answer{Strength: StrengthObserved, SQL: []string{by.cells.SQL}, Numbers: n, Where: fmt.Sprintf("the rows with %s %s, the highest %s rate", by.dim, top, outcome),
				Text: fmt.Sprintf("%s rate by %s, highest first: %s. %s goes with %s here; this does not say why.", sentence(outcome), by.dim, text, sentence(outcome), by.dim)}
			out = append(out, found{q: q, a: a, lever: ActBlock, support: g.rows, share: share, what: fmt.Sprintf("%s of %s rows in the highest-rate %s", pct(share), outcome, by.dim)})
		}
	}
	return out
}

// rateByTime asks in which time buckets the outcome rate is highest and lowest: months, or days of an hour index.
func (g grammar) rateByTime(ctx context.Context) (found, bool, error) {
	p := g.p
	key := "month"
	if p.TimeKind == TimeIndex {
		key = "day"
	}
	cells, err := g.read(ctx, "day", []string{key}, transactionValues(p))
	if err != nil {
		return found{}, false, err
	}
	var kept []Cell
	var events float64
	for _, c := range cells.Rows {
		if c.N["rows"] >= MinQuestionRows && c.Key[0] != "" {
			kept = append(kept, c)
			events += c.N["outcome"]
		}
	}
	if len(kept) < 2 || events == 0 {
		return found{}, false, nil
	}
	hi := slices.MaxFunc(kept, func(a, b Cell) int { return cmp.Compare(rate(a), rate(b)) })
	lo := slices.MinFunc(kept, func(a, b Cell) int { return cmp.Compare(rate(a), rate(b)) })
	n := newNumbers()
	putLabel(n, "hi", hi.Key[0])
	putLabel(n, "lo", lo.Key[0])
	outcome := outcomeWords(p.Outcome)
	text := fmt.Sprintf("Of %s %s values with at least %s rows, the %s rate is highest in %s at %s%% (%s of %s) and lowest in %s at %s%% (%s of %s).",
		fmtN(n.put("buckets", float64(len(kept)), 0), 0), key, fmtN(n.put("min_rows", MinQuestionRows, 0), 0), outcome,
		hi.Key[0], fmtN(n.put("hi_rate", 100*rate(hi), 2), 2), fmtN(n.put("hi_events", hi.N["outcome"], 0), 0), fmtN(n.put("hi_rows", hi.N["rows"], 0), 0),
		lo.Key[0], fmtN(n.put("lo_rate", 100*rate(lo), 2), 2), fmtN(n.put("lo_events", lo.N["outcome"], 0), 0), fmtN(n.put("lo_rows", lo.N["rows"], 0), 0))
	q := Question{ID: "rate_time", Text: fmt.Sprintf("In which %s is the %s rate highest?", key, outcome), Template: "transaction.rate.time",
		Slots: map[string]string{"dimension": key, "outcome": outcome}, Metric: outcome + " rate", Formula: "rows with " + outcome + " over rows, by " + key,
		Columns: []string{p.Time, p.Outcome}, Method: MethodAggregate, Readiness: ReadyNow}
	a := Answer{Strength: StrengthObserved, SQL: []string{cells.SQL}, Numbers: n, Text: text,
		Where: fmt.Sprintf("%s %s, the highest %s rate: %s%% (%s of %s)", key, hi.Key[0], outcome, fmtN(n["hi_rate"], 2), fmtN(hi.N["outcome"], 0), fmtN(hi.N["rows"], 0))}
	share := hi.N["outcome"] / events
	return found{q: q, a: a, lever: ActReview, support: g.rows, share: share, what: fmt.Sprintf("%s of %s rows in the highest-rate %s", pct(share), outcome, key)}, true, nil
}

func (g grammar) moneyByType(types Cells) (found, bool) {
	p := g.p
	var all float64
	var kept []Cell
	for _, c := range types.Rows {
		if c.N["rows"] >= MinQuestionRows && c.Key[0] != "" {
			kept = append(kept, c)
			all += c.N["s_amount"]
		}
	}
	if len(kept) < 2 || all == 0 {
		return found{}, false
	}
	slices.SortStableFunc(kept, func(a, b Cell) int { return cmp.Compare(b.N["s_amount"], a.N["s_amount"]) })
	n := newNumbers()
	parts := make([]string, 0, len(kept))
	for i, c := range kept[:min(4, len(kept))] {
		putLabel(n, fmt.Sprintf("label_%d", i), c.Key[0])
		parts = append(parts, fmt.Sprintf("%s %s (%s rows)", c.Key[0], pctN(n, fmt.Sprintf("amount_%d", i), c.N["s_amount"]/all), fmtN(n.put(fmt.Sprintf("rows_%d", i), c.N["rows"], 0), 0)))
	}
	q := Question{ID: "amount_type", Text: fmt.Sprintf("Which %s moves the most %s?", words(p.Type), words(p.Amount)), Template: "transaction.amount.type",
		Slots: map[string]string{"dimension": words(p.Type), "metric": words(p.Amount)}, Metric: "share of " + words(p.Amount), Formula: "sum of " + words(p.Amount) + " by " + words(p.Type) + " over the total",
		Columns: []string{p.Type, p.Amount}, Method: MethodAggregate, Readiness: ReadyNow}
	a := Answer{Strength: StrengthObserved, SQL: []string{types.SQL}, Numbers: n, Text: fmt.Sprintf("Share of %s by %s: %s.", words(p.Amount), words(p.Type), strings.Join(parts, "; ")),
		Where: fmt.Sprintf("%s %s, %s of %s", words(p.Type), kept[0].Key[0], pct(kept[0].N["s_amount"]/all), words(p.Amount))}
	return found{q: q, a: a, lever: ActForecast, support: g.rows, share: kept[0].N["s_amount"] / all, what: fmt.Sprintf("%s of %s", pct(kept[0].N["s_amount"]/all), words(p.Amount))}, true
}

func (g grammar) log(ctx context.Context) ([]found, []string, error) {
	p := g.p
	levels, err := g.read(ctx, "hour_level", []string{"kind"}, []Value{col("rows")})
	if err != nil {
		return nil, nil, err
	}
	var all float64
	for _, c := range levels.Rows {
		all += c.N["rows"]
	}
	if all == 0 || len(levels.Rows) < 2 {
		return nil, []string{"The log holds one level: CEAP cannot rank errors."}, nil
	}
	n := newNumbers()
	parts := make([]string, 0, len(levels.Rows))
	for i, c := range levels.Rows {
		putLabel(n, fmt.Sprintf("label_%d", i), c.Key[0])
		parts = append(parts, fmt.Sprintf("%s %s (%s)", c.Key[0], fmtN(n.put(fmt.Sprintf("rows_%d", i), c.N["rows"], 0), 0), pctN(n, fmt.Sprintf("share_%d", i), c.N["rows"]/all)))
	}
	q := Question{ID: "log_levels", Text: fmt.Sprintf("How many log lines are at each %s?", words(p.Level)), Template: "log.level.rows",
		Slots: map[string]string{"dimension": words(p.Level), "metric": "rows"}, Metric: "rows", Formula: "count of rows by " + words(p.Level),
		Columns: []string{p.Level}, Method: MethodAggregate, Readiness: ReadyNow}
	a := Answer{Strength: StrengthObserved, SQL: []string{levels.SQL}, Numbers: n, Text: fmt.Sprintf("Log lines by %s: %s.", words(p.Level), strings.Join(parts, "; "))}
	out := []found{{q: q, a: a, lever: ActWatch, support: all, share: 1, what: "every log line"}}
	rare := rarestLevel(levels)
	more, err := g.rareLevelQuestions(ctx, rare)
	if err != nil {
		return nil, nil, err
	}
	return append(out, more...), []string{"No request or user id: CEAP cannot follow one request through the log."}, nil
}
