package cube

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
)

// volumeQuestions are a transaction table's questions with no outcome column: which amount band moves the most money,
// and when the rows are busiest.
func (g grammar) volumeQuestions(ctx context.Context, bands Cells) ([]found, error) {
	var out []found
	if f, ok := g.moneyByBand(bands); ok {
		out = append(out, f)
	}
	key, keys := "month", []string{"month"}
	if g.p.TimeKind == TimeIndex {
		key, keys = "day", []string{"day"}
	}
	if g.p.Time == "" {
		return out, nil
	}
	cells, err := g.read(ctx, "day", keys, transactionValues(g.p))
	if err != nil {
		return nil, err
	}
	if f, ok := g.busiestTime(cells, key); ok {
		out = append(out, f)
	}
	return out, nil
}

func (g grammar) moneyByBand(bands Cells) (found, bool) {
	p := g.p
	var all float64
	var kept []Cell
	for _, c := range bands.Rows {
		if c.Key[0] != "" && c.N["s_amount"] > 0 {
			all += c.N["s_amount"]
		}
		if c.N["rows"] >= MinQuestionRows && c.Key[0] != "" && c.N["s_amount"] > 0 {
			kept = append(kept, c)
		}
	}
	if p.Amount == "" || len(kept) < 2 || all == 0 {
		return found{}, false
	}
	slices.SortStableFunc(kept, func(a, b Cell) int { return cmp.Compare(b.N["s_amount"], a.N["s_amount"]) })
	n := newNumbers()
	shown := kept[:min(MaxRateParts, len(kept))]
	parts := make([]string, 0, len(shown)+1)
	for i, c := range shown {
		label := BandWords(c.Key[0])
		putLabel(n, fmt.Sprintf("label_%d", i), label)
		parts = append(parts, fmt.Sprintf("%s %s of the %s (%s rows)", label, pctN(n, fmt.Sprintf("amount_%d", i), c.N["s_amount"]/all), words(p.Amount),
			fmtN(n.put(fmt.Sprintf("rows_%d", i), c.N["rows"], 0), 0)))
	}
	if more := len(kept) - len(shown); more > 0 {
		parts = append(parts, fmt.Sprintf("and %s more", fmtN(n.put("more", float64(more), 0), 0)))
	}
	top := kept[0]
	q := Question{ID: "amount_band", Text: fmt.Sprintf("Which %s band moves the most %s?", words(p.Amount), words(p.Amount)), Template: "transaction.amount.band",
		Slots: map[string]string{"dimension": words(p.Amount) + " band", "metric": words(p.Amount)}, Metric: "share of " + words(p.Amount),
		Formula: "sum of " + words(p.Amount) + " by band over the total", Columns: []string{p.Amount}, Method: MethodAggregate, Readiness: ReadyNow}
	a := Answer{Strength: StrengthObserved, SQL: []string{bands.SQL}, Numbers: n, Text: fmt.Sprintf("Share of %s by band, largest first: %s.", words(p.Amount), strings.Join(parts, "; ")),
		Where: fmt.Sprintf("%s band %s, %s of %s", words(p.Amount), BandWords(top.Key[0]), pct(top.N["s_amount"]/all), words(p.Amount))}
	return found{q: q, a: a, lever: ActForecast, support: g.rows, share: top.N["s_amount"] / all, what: fmt.Sprintf("%s of %s", pct(top.N["s_amount"]/all), words(p.Amount))}, true
}

func (g grammar) busiestTime(cells Cells, key string) (found, bool) {
	p := g.p
	kept := slices.DeleteFunc(slices.Clone(cells.Rows), func(c Cell) bool { return c.Key[0] == "" || c.N["rows"] < MinQuestionRows })
	if len(kept) < 2 {
		return found{}, false
	}
	hi := slices.MaxFunc(kept, func(a, b Cell) int { return cmp.Compare(a.N["rows"], b.N["rows"]) })
	lo := slices.MinFunc(kept, func(a, b Cell) int { return cmp.Compare(a.N["rows"], b.N["rows"]) })
	n := newNumbers()
	putLabel(n, "hi", hi.Key[0])
	putLabel(n, "lo", lo.Key[0])
	text := fmt.Sprintf("Of %s %s values with at least %s rows, the busiest is %s with %s rows and the quietest %s with %s rows.",
		fmtN(n.put("buckets", float64(len(kept)), 0), 0), key, fmtN(n.put("min_rows", MinQuestionRows, 0), 0),
		hi.Key[0], fmtN(n.put("hi_rows", hi.N["rows"], 0), 0), lo.Key[0], fmtN(n.put("lo_rows", lo.N["rows"], 0), 0))
	if p.Amount != "" {
		text += fmt.Sprintf(" The busiest %s moves %s in %s.", key, fmtN(n.put("hi_amount", hi.N["s_amount"], 0), 0), words(p.Amount))
	}
	q := Question{ID: "volume_time", Text: fmt.Sprintf("In which %s are %s busiest?", key, rowsNoun(p)), Template: "transaction.volume.time",
		Slots: map[string]string{"dimension": key, "metric": "rows"}, Metric: "rows", Formula: "count of rows by " + key,
		Columns: []string{p.Time}, Method: MethodAggregate, Readiness: ReadyNow}
	a := Answer{Strength: StrengthObserved, SQL: []string{cells.SQL}, Numbers: n, Text: text,
		Where: fmt.Sprintf("%s %s, the busiest: %s rows", key, hi.Key[0], fmtN(hi.N["rows"], 0))}
	return found{q: q, a: a, lever: ActForecast, support: g.rows, share: 0.3, what: "every one of the " + rowsNoun(p) + ", by " + key}, true
}

// rarestLevel is the log level with the fewest lines of those with enough to count, such as WARN next to INFO.
func rarestLevel(levels Cells) string {
	kept := slices.DeleteFunc(slices.Clone(levels.Rows), func(c Cell) bool { return c.Key[0] == "" || c.N["rows"] < MinQuestionRows })
	if len(kept) < 2 {
		return ""
	}
	return slices.MinFunc(kept, func(a, b Cell) int { return cmp.Compare(a.N["rows"], b.N["rows"]) }).Key[0]
}

// rareLevelQuestions ask where the rarest level's lines gather: by hour of the day and by template.
func (g grammar) rareLevelQuestions(ctx context.Context, level string) ([]found, error) {
	if level == "" {
		return nil, nil
	}
	hours, err := g.read(ctx, "hour_level", []string{"hour", "kind"}, []Value{col("rows")})
	if err != nil {
		return nil, err
	}
	templates, err := g.read(ctx, "template", []string{"band", "kind"}, []Value{col("rows")})
	if err != nil {
		return nil, err
	}
	var out []found
	if f, ok := g.levelShare(hours, level, "hour"); ok {
		out = append(out, f)
	}
	if f, ok := g.levelShare(templates, level, words(g.p.Template)); ok {
		out = append(out, f)
	}
	return out, nil
}

// levelShare is the value of a key whose lines hold the level most often, as a share of that value's lines.
func (g grammar) levelShare(cells Cells, level, dim string) (found, bool) {
	all, hits := map[string]float64{}, map[string]float64{}
	var total float64
	for _, c := range cells.Rows {
		all[c.Key[0]] += c.N["rows"]
		if c.Key[1] == level {
			hits[c.Key[0]] += c.N["rows"]
			total += c.N["rows"]
		}
	}
	var keys []string
	for k := range all {
		if k != "" && all[k] >= MinQuestionRows {
			keys = append(keys, k)
		}
	}
	if len(keys) < 2 || total == 0 {
		return found{}, false
	}
	share := func(k string) float64 { return hits[k] / all[k] }
	slices.SortStableFunc(keys, func(a, b string) int { return cmp.Or(cmp.Compare(share(b), share(a)), strings.Compare(a, b)) })
	top := keys[0]
	n := newNumbers()
	putLabel(n, "top", top)
	name := dim
	if dim == "hour" {
		name, top = "hour of the day", top+":00"
	}
	text := fmt.Sprintf("Of %s %s values with at least %s lines, %s lines are most common at %s: %s of its %s lines (%s). They hold %s of all %s lines.",
		fmtN(n.put("values", float64(len(keys)), 0), 0), name, fmtN(n.put("min_rows", MinQuestionRows, 0), 0), level, top,
		fmtN(n.put("hits", hits[keys[0]], 0), 0), fmtN(n.put("rows", all[keys[0]], 0), 0), pctN(n, "share", share(keys[0])), pctN(n, "of_level", hits[keys[0]]/total), level)
	id := "level_hour"
	if dim != "hour" {
		id = "level_template"
	}
	q := Question{ID: id, Text: fmt.Sprintf("At which %s are %s lines most common?", name, level), Template: "log.level." + strings.TrimPrefix(id, "level_"),
		Slots: map[string]string{"dimension": name, "level": level}, Metric: level + " share", Formula: level + " lines over lines, by " + name,
		Columns: []string{g.p.Level}, Method: MethodAggregate, Readiness: ReadyNow}
	a := Answer{Strength: StrengthObserved, SQL: []string{cells.SQL}, Numbers: n, Text: text,
		Where: fmt.Sprintf("%s lines at %s %s, %s of its lines", level, name, top, pct(share(keys[0])))}
	return found{q: q, a: a, lever: ActFix, support: total, share: hits[keys[0]] / total, what: fmt.Sprintf("%s of %s lines", pct(hits[keys[0]]/total), level)}, true
}
