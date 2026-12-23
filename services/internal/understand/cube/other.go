package cube

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const (
	MinSegmentRows      = 100
	MaxSegmentQuestions = 6
	MaxRateParts        = 6
)

func outcomeValues(p Plan) []Value {
	out := []Value{col("rows"), col("outcome")}
	for _, m := range p.Measures {
		out = append(out, mapValue("sums", m, "s_"+m), mapValue("outcome_sums", m, "o_"+m))
	}
	return out
}

func rate(c Cell) float64 { return c.N["outcome"] / max(c.N["rows"], 1) }

func tellSnapshot(ctx context.Context, q readout.QueryRunner, p Plan) ([]Statement, error) {
	tenure, err := readGrain(ctx, q, p, "base", []string{"band"}, outcomeValues(p))
	if err != nil {
		return nil, err
	}
	segments, err := readGrain(ctx, q, p, "segment", []string{"kind", "band"}, outcomeValues(p))
	if err != nil {
		return nil, err
	}
	var out []Statement
	if s, ok := strongestSegment(p, segments); ok {
		out = append(out, s)
	}
	if s, ok := byTenure(p, tenure); ok {
		out = append(out, s)
	}
	if s, ok := moneyAtRisk(p, tenure); ok {
		out = append(out, s)
	}
	return out, nil
}

func strongestSegment(p Plan, segments Cells) (Statement, bool) {
	by := map[string][]Cell{}
	for _, c := range segments.Rows {
		if c.N["rows"] >= MinSegmentRows && c.Key[1] != "" {
			by[c.Key[0]] = append(by[c.Key[0]], c)
		}
	}
	best, spread := "", 0.0
	for k, cs := range by {
		hi := slices.MaxFunc(cs, func(a, b Cell) int { return cmp.Compare(rate(a), rate(b)) })
		lo := slices.MinFunc(cs, func(a, b Cell) int { return cmp.Compare(rate(a), rate(b)) })
		if d := rate(hi) - rate(lo); len(cs) > 1 && (d > spread || d == spread && k < best) {
			best, spread = k, d
		}
	}
	if best == "" {
		return Statement{}, false
	}
	cs := by[best]
	slices.SortFunc(cs, func(a, b Cell) int { return cmp.Compare(rate(b), rate(a)) })
	parts := make([]string, 0, len(cs))
	bars := make([]Point, 0, len(cs))
	for _, c := range cs {
		parts = append(parts, fmt.Sprintf("%s for %s %s (%s of %s)", pct(rate(c)), words(best), c.Key[1], count(c.N["outcome"]), count(c.N["rows"])))
		bars = append(bars, Point{c.Key[1], round(rate(c), 4)})
	}
	text := fmt.Sprintf("%s goes with %s most: %s.", sentence(words(p.Outcome)), words(best), strings.Join(parts, "; "))
	return Statement{ID: "segment", Text: text, Value: round(100*rate(cs[0]), 2), Unit: UnitRate, Denominator: fmt.Sprintf("customers with %s %s", words(best), cs[0].Key[1]),
		SQL: segments.SQL, Cells: segments.Where + " AND kind = " + lit(best), Chart: ChartBar, Points: bars, Size: spread + 1}, true
}

func byTenure(p Plan, tenure Cells) (Statement, bool) {
	if p.Tenure == "" || len(tenure.Rows) < 2 {
		return Statement{}, false
	}
	bars := make([]Point, 0, len(tenure.Rows))
	parts := make([]string, 0, len(tenure.Rows))
	for _, c := range tenure.Rows {
		bars = append(bars, Point{c.Key[0], round(rate(c), 4)})
		parts = append(parts, fmt.Sprintf("%s %s: %s of %s", words(p.Tenure), c.Key[0], pct(rate(c)), count(c.N["rows"])))
	}
	hi := slices.MaxFunc(tenure.Rows, func(a, b Cell) int { return cmp.Compare(rate(a), rate(b)) })
	text := fmt.Sprintf("%s by %s band: %s.", sentence(words(p.Outcome)), words(p.Tenure), strings.Join(parts, ", "))
	return Statement{ID: "tenure", Text: text, Value: round(100*rate(hi), 2), Unit: UnitRate, Denominator: "customers at " + words(p.Tenure) + " " + hi.Key[0],
		SQL: tenure.SQL, Cells: tenure.Where, Chart: ChartBar, Points: bars, Size: rate(hi) + 0.5}, true
}

func moneyAtRisk(p Plan, tenure Cells) (Statement, bool) {
	if len(p.Measures) == 0 {
		return Statement{}, false
	}
	m := p.Measures[0]
	var risk, all, outcome, rows float64
	for _, c := range tenure.Rows {
		risk, all = risk+c.N["o_"+m], all+c.N["s_"+m]
		outcome, rows = outcome+c.N["outcome"], rows+c.N["rows"]
	}
	if all == 0 {
		return Statement{}, false
	}
	text := fmt.Sprintf("Customers with %s hold %s of the %s in %s (%s); they are %s of %s customers (%s).",
		words(p.Outcome), count(risk), count(all), words(m), pct(risk/all), count(outcome), count(rows), pct(outcome/rows))
	return Statement{ID: "money_at_risk", Text: text, Value: round(risk, 2), Unit: UnitUSD, Denominator: "the sum of " + words(m),
		SQL: tenure.SQL, Cells: tenure.Where, Size: risk/all + 0.2}, true
}

func sentence(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func transactionValues(p Plan) []Value {
	out := []Value{col("rows"), col("outcome")}
	if p.Amount != "" {
		out = append(out, mapValue("sums", p.Amount, "s_amount"), mapValue("counts", p.Amount, "n_amount"))
	}
	return out
}

func tellTransaction(ctx context.Context, q readout.QueryRunner, p Plan) ([]Statement, error) {
	key := "month"
	grain, keys := "day", []string{"month"}
	if p.TimeKind == TimeIndex {
		key, keys = "day", []string{"day"}
	}
	time, err := readGrain(ctx, q, p, grain, keys, transactionValues(p))
	if err != nil {
		return nil, err
	}
	types, err := readGrain(ctx, q, p, "type", []string{"kind"}, transactionValues(p))
	if err != nil {
		return nil, err
	}
	bands, err := readGrain(ctx, q, p, "band", []string{"band"}, transactionValues(p))
	if err != nil {
		return nil, err
	}
	dgrain := "total"
	digests, dsql, err := readDigests(ctx, q, p, dgrain)
	if err == nil && len(digests[p.Amount]) == 0 {
		dgrain = "type"
		digests, dsql, err = readDigests(ctx, q, p, dgrain)
	}
	if err != nil {
		return nil, err
	}
	out := []Statement{}
	all := []Statement{txVolume(p, time, key), txAmount(p, types, digests, dsql, dgrain), txTypes(p, types), txBands(p, bands), txOutcome(p, types)}
	for i := range all {
		if all[i].Text != "" {
			out = append(out, all[i])
		}
	}
	return out, nil
}

func txVolume(p Plan, time Cells, key string) Statement {
	rows := slices.DeleteFunc(slices.Clone(time.Rows), func(c Cell) bool { return c.Key[0] == "" })
	if p.TimeKind == TimeIndex {
		slices.SortFunc(rows, func(a, b Cell) int { return cmp.Compare(number(a.Key[0]), number(b.Key[0])) })
	}
	if len(rows) < 2 {
		return Statement{}
	}
	time.Rows = rows
	busy := slices.MaxFunc(rows, func(a, b Cell) int { return cmp.Compare(a.N["rows"], b.N["rows"]) })
	out := Statement{ID: "volume", Unit: UnitCount, SQL: time.SQL, Cells: time.Where, Chart: ChartLine,
		Points: linePoints(time, func(c Cell) float64 { return c.N["rows"] }), Size: 0.6}
	if labels, sums := years(time); p.TimeKind == TimeCalendar && len(labels) >= 2 {
		first, last := sums[0]["rows"], sums[len(sums)-1]["rows"]
		c := change(first, last)
		out.Text = fmt.Sprintf("%s %s from %s (%s) to %s (%s), counting years with all 12 months; the busiest month is %s with %s.",
			sentence(rowsNoun(p)), moved(c), labels[0], count(first), labels[len(labels)-1], count(last), busy.Key[0], count(busy.N["rows"]))
		out.Value, out.Unit, out.Denominator, out.Size = round(100*c, 1), UnitChange, rowsNoun(p)+" in "+labels[0], abs(c)+0.3
		return out
	}
	counts := make([]float64, len(rows))
	for i := range rows {
		counts[i] = rows[i].N["rows"]
	}
	lo, hi, trimmed := FullPeriods(counts)
	first, last := rows[lo], rows[hi]
	unit := key
	if p.TimeKind == TimeIndex {
		unit = "day index (" + words(p.Time) + " / 24)"
	}
	out.Text = fmt.Sprintf("%s by %s go from %s in %s %s to %s in %s %s; the busiest is %s %s with %s.",
		sentence(rowsNoun(p)), unit, count(first.N["rows"]), key, first.Key[0], count(last.N["rows"]), key, last.Key[0], key, busy.Key[0], count(busy.N["rows"]))
	if trimmed {
		out.Text = strings.TrimSuffix(out.Text, ".") + fmt.Sprintf("; the data holds only part of %s, so the line leaves %s out.", edgeWords(key, rows, lo, hi), map[bool]string{true: "it", false: "them"}[lo+len(rows)-1-hi == 1])
	}
	out.Value, out.Denominator = busy.N["rows"], rowsNoun(p)+" in "+key+" "+busy.Key[0]
	return out
}

// rowsNoun is what the story calls a transaction table's rows: its own noun, such as order lines, else transactions.
func rowsNoun(p Plan) string {
	if p.Noun == "" || p.Noun == "row" || p.Noun == "transaction" {
		return "transactions"
	}
	return strings.TrimSuffix(p.Noun, "s") + "s"
}

func txAmount(p Plan, types Cells, digests map[string]Centroids, dsql, grain string) Statement {
	d := digests[p.Amount]
	med, ok := d.Quantile(0.5)
	if !ok {
		return Statement{}
	}
	p99, _ := d.Quantile(0.99)
	var sum, clean float64
	for _, c := range types.Rows {
		sum, clean = sum+c.N["s_amount"], clean+c.N["n_amount"]
	}
	text := fmt.Sprintf("The median %s is %s and the 99th percentile %s; the average is %s.",
		words(p.Amount), plain(med), plain(p99), plain(sum/max(clean, 1)))
	return Statement{ID: "amount", Text: text, Value: round(med, 2), Unit: UnitCount, Denominator: "clean transactions",
		SQL: dsql, Cells: where(p, grain), Size: 0.55}
}

func txTypes(p Plan, types Cells) Statement {
	if p.Type == "" || len(types.Rows) < 2 {
		return Statement{}
	}
	var rows, amount float64
	for _, c := range types.Rows {
		rows, amount = rows+c.N["rows"], amount+c.N["s_amount"]
	}
	top := slices.MaxFunc(types.Rows, func(a, b Cell) int { return cmp.Compare(a.N["rows"], b.N["rows"]) })
	big := slices.MaxFunc(types.Rows, func(a, b Cell) int { return cmp.Compare(a.N["s_amount"], b.N["s_amount"]) })
	text := fmt.Sprintf("%s %s holds %s of rows (%s of %s); %s %s holds %s of the amount.",
		sentence(words(p.Type)), top.Key[0], pct(top.N["rows"]/rows), count(top.N["rows"]), count(rows), words(p.Type), big.Key[0], pct(big.N["s_amount"]/max(amount, 1)))
	return Statement{ID: "types", Text: text, Value: round(100*top.N["rows"]/rows, 1), Unit: UnitShare, Denominator: "transactions",
		SQL: types.SQL, Cells: types.Where, Chart: ChartBar, Points: linePoints(types, func(c Cell) float64 { return c.N["rows"] }), Size: top.N["rows"] / rows}
}

func txBands(p Plan, bands Cells) Statement {
	if len(bands.Rows) < 2 {
		return Statement{}
	}
	var rows float64
	for _, c := range bands.Rows {
		rows += c.N["rows"]
	}
	top := slices.MaxFunc(bands.Rows, func(a, b Cell) int { return cmp.Compare(a.N["rows"], b.N["rows"]) })
	text := fmt.Sprintf("The most common %s band is %s, with %s of %s (%s of %s).", words(p.Amount), BandWords(top.Key[0]), pct(top.N["rows"]/rows), rowsNoun(p), count(top.N["rows"]), count(rows))
	return Statement{ID: "bands", Text: text, Value: round(100*top.N["rows"]/rows, 1), Unit: UnitShare, Denominator: rowsNoun(p),
		SQL: bands.SQL, Cells: bands.Where, Chart: ChartBar, Points: linePoints(bands, func(c Cell) float64 { return c.N["rows"] }), Size: 0.4}
}

func txOutcome(p Plan, types Cells) Statement {
	if p.Outcome == "" {
		return Statement{}
	}
	var hits, rows float64
	for _, c := range types.Rows {
		hits, rows = hits+c.N["outcome"], rows+c.N["rows"]
	}
	if hits == 0 {
		return Statement{}
	}
	top := slices.MaxFunc(types.Rows, func(a, b Cell) int { return cmp.Compare(rate(a), rate(b)) })
	text := fmt.Sprintf("%s is set on %s of %s transactions (%s); it goes with %s %s most, at %s of %s.",
		sentence(words(p.Outcome)), count(hits), count(rows), pct(hits/rows), words(p.Type), top.Key[0], pct(rate(top)), count(top.N["rows"]))
	return Statement{ID: "outcome", Text: text, Value: round(100*hits/rows, 3), Unit: UnitRate, Denominator: "transactions",
		SQL: types.SQL, Cells: types.Where, Chart: ChartBar, Points: linePoints(types, rate), Size: 0.9}
}

func plain(v float64) string {
	switch {
	case abs(v) >= 1000:
		return count(v)
	case v == math.Trunc(v):
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return fmt.Sprintf("%.2f", v)
}

func tellLog(ctx context.Context, q readout.QueryRunner, p Plan, st State, s *Story) ([]Statement, error) {
	levels, err := readGrain(ctx, q, p, "hour_level", []string{"kind"}, []Value{col("rows")})
	if err != nil {
		return nil, err
	}
	templates, err := readGrain(ctx, q, p, "template", []string{"band"}, []Value{col("rows")})
	if err != nil {
		return nil, err
	}
	var out []Statement
	if r := st.Repeats; r != nil && r.Copies >= 2 {
		s.Repeats = fmt.Sprintf("The data repeats: %d copies of one %.1f-day window.", r.Copies, r.Days)
		out = append(out, Statement{ID: "repeats", Text: s.Repeats + " CEAP reports no trend over these copies.", Value: float64(r.Copies), Unit: UnitCount,
			Denominator: "append partitions with the same counts by level and template", SQL: templates.SQL, Cells: where(p, "base"), Size: 10})
	}
	texts, err := readTemplateTexts(ctx, q, p)
	if err != nil {
		return nil, err
	}
	shares := []Statement{shareOf("levels", words(p.Level), levels, 0.8, nil), shareOf("templates", words(p.Template), templates, 0.7, texts)}
	for i := range shares {
		if shares[i].Text != "" {
			out = append(out, shares[i])
		}
	}
	return out, nil
}

// templateTextChars is how much of a template's text a share line quotes.
const templateTextChars = 60

// readTemplateTexts is each template id's text from the version's rows, or none when the plan has no text column.
func readTemplateTexts(ctx context.Context, q readout.QueryRunner, p Plan) (map[string]string, error) {
	if p.Template == "" || p.TemplateText == "" {
		return nil, nil
	}
	sqlText := fmt.Sprintf(`SELECT %q, max(%q) FROM "ds_%s" WHERE _dataset_version = %d GROUP BY 1`, p.Template, p.TemplateText, p.Dataset, p.Version)
	rows, err := q.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return nil, fmt.Errorf("read the template texts of %s: %w", p.Dataset, err)
	}
	out := map[string]string{}
	for _, r := range rows {
		if len(r) == 2 && r[1] != "" && r[1] != r[0] {
			out[r[0]] = r[1]
		}
	}
	return out, nil
}

// quoteTemplate is a template's text in quotes, cut at a word to templateTextChars with an ellipsis.
func quoteTemplate(text string) string {
	if len(text) <= templateTextChars {
		return `"` + text + `"`
	}
	cut := text[:templateTextChars]
	if i := strings.LastIndexByte(cut, ' '); i > templateTextChars/2 {
		cut = cut[:i]
	}
	return `"` + cut + ` …"`
}

func shareOf(id, name string, cells Cells, size float64, texts map[string]string) Statement {
	if len(cells.Rows) < 1 {
		return Statement{}
	}
	var rows float64
	for _, c := range cells.Rows {
		rows += c.N["rows"]
	}
	sorted := slices.Clone(cells.Rows)
	slices.SortFunc(sorted, func(a, b Cell) int { return cmp.Compare(b.N["rows"], a.N["rows"]) })
	parts := make([]string, 0, 3)
	for _, c := range sorted[:min(3, len(sorted))] {
		key := c.Key[0]
		if text, ok := texts[key]; ok {
			key += " " + quoteTemplate(text)
		}
		parts = append(parts, fmt.Sprintf("%s %s (%s)", key, pct(c.N["rows"]/rows), count(c.N["rows"])))
	}
	text := fmt.Sprintf("By %s, %d values: %s, of %s lines.", name, len(sorted), strings.Join(parts, ", "), count(rows))
	return Statement{ID: id, Text: text, Value: round(100*sorted[0].N["rows"]/rows, 1), Unit: UnitShare, Denominator: "log lines",
		SQL: cells.SQL, Cells: cells.Where, Chart: ChartBar, Points: linePoints(cells, func(c Cell) float64 { return c.N["rows"] }), Size: size}
}

func number(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

// BandWords writes an amount band such as "100000.00 to 1000000.00" as "100,000 to 1,000,000". The cube writes a
// negative band as its size with a sign in front, so "-100.00 to 1000.00" is -1,000 to -100.
func BandWords(band string) string {
	neg := strings.HasPrefix(band, "-")
	lo, hi, ok := strings.Cut(strings.TrimPrefix(band, "-"), " to ")
	if !ok {
		return band
	}
	if neg {
		return "minus " + plain(number(hi)) + " to minus " + plain(number(lo))
	}
	return plain(number(lo)) + " to " + plain(number(hi))
}

// edgeWords names the part periods a trend line left out at its edges, such as "month 2016-09 and month 2018-09".
func edgeWords(key string, rows []Cell, lo, hi int) string {
	var out []string
	for i := range rows {
		if i < lo || i > hi {
			out = append(out, key+" "+rows[i].Key[0])
		}
	}
	if len(out) > 2 {
		return fmt.Sprintf("%d %ss at its edges", len(out), key)
	}
	return strings.Join(out, " and ")
}
