package analyst

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

var timeKeys = []string{askceap.GroupYear, "month", "day"}

// runPlan checks a spec 47 plan as built, refuses one that reads only what the brief held, runs it and reads the
// first and the last value of its first measure over its one time group. A claim about the rows after the cut reads
// them from the cut on when its plan names no time.
func (k *Checker) runPlan(ctx context.Context, c *Check, fromCut bool) (Outcome, error) {
	o, err := k.runPlanBy(ctx, c, fromCut, []string{"month", "day"})
	var short *cannot
	if errors.As(err, &short) && short.reason == fewerGroups {
		return k.runPlanBy(ctx, c, fromCut, []string{"day"})
	}
	return o, err
}

// fewerGroups is why a series cannot be read: under two time groups. A month series of data that spans one month is
// read again by day, so a short span still checks.
var fewerGroups = fmt.Sprintf("the plan found fewer than 2 time groups of %d rows or more", cube.MinCellRows)

func (k *Checker) runPlanBy(ctx context.Context, c *Check, fromCut bool, keys []string) (Outcome, error) {
	checked, err := k.checkUnseen(k.timeSeriesBy(*c.Plan, keys), fromCut && !hasTime(c.Plan.Filters))
	var refusal *askceap.Refusal
	var clarify *askceap.Clarify
	if errors.As(err, &refusal) {
		return Outcome{}, cannotf("the plan is refused: %s", refusal.Reason)
	}
	if errors.As(err, &clarify) {
		return Outcome{}, cannotf("the plan is refused: %s", err)
	}
	if err != nil {
		return Outcome{}, fmt.Errorf("check the plan: %w", err)
	}
	p := &checked.Plan
	if len(p.Groups) != 1 || !isTime(p.Groups[0]) || strings.HasPrefix(p.Measures[0].Measure, "quantile:") {
		return Outcome{}, cannotf("the plan must group by one time key and read a count, sum, mean or share first")
	}
	if !k.novelScope(p) {
		return Outcome{}, cannotf("the plan reads only what the analyst already saw: %s", unseenHint(k.Cut))
	}
	o, err := k.readSeries(ctx, &checked)
	if err != nil || c.Against != AgainstCity {
		return o, err
	}
	city, err := k.cityPlan(p)
	if err != nil {
		return Outcome{}, err
	}
	all, err := k.readSeries(ctx, &city)
	if err != nil {
		return Outcome{}, err
	}
	v := all.Change()
	o.Against = &v
	return o, nil
}

// checkUnseen checks the plan; a plan that reads only what the brief held is read from the cut on instead, without
// its own time filters, on the month key when its grain has one, else on the day key; the cut is the first day of a
// month.
func (k *Checker) checkUnseen(plan askceap.Plan, fromCut bool) (askceap.Checked, error) {
	if k.Cut == "" || k.novelScope(&plan) && !fromCut {
		return askceap.Check(k.Scope, plan)
	}
	var err error
	kept := slices.DeleteFunc(slices.Clone(plan.Filters), func(f askceap.Filter) bool { return isTime(f.Column) })
	for _, f := range []askceap.Filter{{Column: "month", Op: ">=", Value: k.Cut[:min(7, len(k.Cut))]}, {Column: "day", Op: ">=", Value: k.Cut}} {
		unseen := plan
		unseen.Filters = append(slices.Clone(kept), f)
		var checked askceap.Checked
		if checked, err = askceap.Check(k.Scope, unseen); err == nil {
			return checked, nil
		}
	}
	return askceap.Check(k.Scope, plan)
}

// timeSeries reads every time group of the plan in time order, by month when a grain keeps the plan's filters and a
// month, else by day: the last year is often partial, and a day series is cut at the plan limit. A cube plan grouped
// by no time key, such as hours or day types, moves the same way.
func (k *Checker) timeSeries(p askceap.Plan) askceap.Plan {
	return k.timeSeriesBy(p, []string{"month", "day"})
}

// timeSeriesBy groups the plan by the first of keys that a grain keeping its filters holds.
func (k *Checker) timeSeriesBy(p askceap.Plan, keys []string) askceap.Plan {
	p.Limit, p.Order = askceap.MaxLimit, nil
	t := k.cubeByName(p.Table)
	if t == nil {
		return p
	}
	grains := slices.Clone(askceap.GrainsOf(t.Shape))
	slices.SortStableFunc(grains, func(a, b askceap.Grain) int { return boolRank(b.Name == p.Grain) - boolRank(a.Name == p.Grain) })
	for _, key := range keys {
		for _, g := range grains {
			if slices.Contains(g.Keys, key) && !g.ByKind && keepsAll(g, p.Filters) {
				p.Grain, p.Groups = g.Name, []string{key}
				return p
			}
		}
	}
	return p
}

func (k *Checker) cubeByName(name string) *askceap.Table {
	if k.Scope == nil {
		return nil
	}
	for i := range k.Scope.Tables {
		if t := &k.Scope.Tables[i]; t.Name == name && t.Cube {
			return t
		}
	}
	return nil
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// seriesKey is the grain's month key, else its day key, else none.
func seriesKey(g askceap.Grain) string {
	for _, key := range []string{"month", "day"} {
		if slices.Contains(g.Keys, key) {
			return key
		}
	}
	return ""
}

// keepsAll says whether the grain keeps every filter column; a year is kept by a month or day, a zone column by the
// place.
func keepsAll(g askceap.Grain, filters []askceap.Filter) bool {
	for _, f := range filters {
		col := f.Column
		if strings.HasPrefix(col, askceap.JoinZones+".") {
			col = "place"
		}
		if col == askceap.GroupYear {
			col = seriesKey(g)
		}
		if !slices.Contains(g.Keys, col) {
			return false
		}
	}
	return true
}

func hasTime(filters []askceap.Filter) bool {
	return slices.ContainsFunc(filters, func(f askceap.Filter) bool { return isTime(f.Column) })
}

func isTime(group string) bool {
	if slices.Contains(timeKeys, group) {
		return true
	}
	cut, _, ok := strings.Cut(group, ":")
	return ok && slices.Contains([]string{"hour", "day", "month", "year"}, cut)
}

// novelScope says whether a plan reads data the brief did not hold: rows after the cut, or a finer key than month
// and year, such as a place, an hour or a day type.
func (k *Checker) novelScope(p *askceap.Plan) bool {
	for _, f := range p.Filters {
		if !isTime(f.Column) {
			return true
		}
		if k.Cut != "" && afterCut(f, k.Cut) {
			return true
		}
	}
	return false
}

func afterCut(f askceap.Filter, cut string) bool {
	switch f.Op {
	case ">=", ">", "=":
		return keyAfter(fmt.Sprint(f.Value), cut)
	case "between":
		if v, ok := f.Value.([]any); ok && len(v) == 2 {
			return keyAfter(fmt.Sprint(v[0]), cut)
		}
	}
	return false
}

// keyAfter says whether a time key, as a year, a month or a day, starts on or after the cut day.
func keyAfter(key, cut string) bool {
	switch len(key) {
	case 4:
		return key+"-01-01" >= cut
	case 7:
		return key+"-01" >= cut
	}
	return key >= cut
}

// unseenHint says what a plan must add to read data the analyst did not see; with no cut only a finer key does.
func unseenHint(cut string) string {
	if cut == "" {
		return "filter on a place, hour or day type"
	}
	return fmt.Sprintf("filter after %s or on a place, hour or day type", cut)
}

// cityPlan is the plan without its place and zone filters, the same change for all places.
func (k *Checker) cityPlan(p *askceap.Plan) (askceap.Checked, error) {
	city := *p
	city.Filters = slices.DeleteFunc(slices.Clone(p.Filters), func(f askceap.Filter) bool {
		return f.Column == "place" || strings.HasPrefix(f.Column, askceap.JoinZones+".")
	})
	if len(city.Filters) == len(p.Filters) {
		return askceap.Checked{}, cannotf("against city needs a place or zone filter")
	}
	checked, err := askceap.Check(k.Scope, city)
	if err != nil {
		return askceap.Checked{}, cannotf("the plan for all places is refused: %s", err)
	}
	return checked, nil
}

// readSeries runs the plan's SQL under the cost check and reads the first and the last time group.
func (k *Checker) readSeries(ctx context.Context, c *askceap.Checked) (Outcome, error) {
	rows, err := k.runSQL(ctx, askceap.Render(c).SQL, !c.Table.Cube, c.Table.Bytes)
	if err != nil {
		return Outcome{}, err
	}
	slices.SortFunc(rows, func(a, b []string) int { return strings.Compare(a[0], b[0]) })
	rows = fullPeriods(rows)
	if len(rows) < 2 {
		return Outcome{}, cannotf("%s", fewerGroups)
	}
	share := c.Table.Cube && strings.HasPrefix(c.Plan.Measures[0].Measure, "share:")
	first, last := rows[0], rows[len(rows)-1]
	if f, l, ok := fullYears(rows, share, strings.HasPrefix(c.Plan.Measures[0].Measure, "mean:")); ok {
		first, last = f, l
	}
	o := Outcome{Measure: c.Plan.Measures[0].Measure, Grain: c.Grain.Name, Filter: filterKey(c.Plan.Filters), Words: c.Plan.Measures[0].Name,
		FirstAt: first[0], LastAt: last[0], Key: c.Plan.Groups[0],
		ShareOf: shareWords(c.Plan.Measures[0].Measure, c.Table.Outcome, func(col string) string { return columnWords(c.Table, col) })}
	var errs [4]error
	o.First, o.FirstRows, errs[0], errs[1] = readRow(first, share)
	o.Last, o.LastRows, errs[2], errs[3] = readRow(last, share)
	if errors.Join(errs[:]...) != nil {
		at := map[bool]string{true: o.FirstAt, false: o.LastAt}[errs[0] != nil || errs[1] != nil]
		return Outcome{}, cannotf("the plan read no number for %s", keyWords(o.Key, at))
	}
	return o, nil
}

// fullYears is the first and the last whole calendar year of a month series, each as one month on average, when the
// series holds two whole years: a first month that holds a part of the activity, such as a bank's first month, then
// moves no growth claim. ok is false for a series of days or of fewer whole years.
func fullYears(rows [][]string, share, mean bool) (first, last []string, ok bool) {
	months := map[string][][]string{}
	var years []string
	for _, r := range rows {
		if len(r[0]) != len("2006-01") || r[0][4] != '-' || len(r) < 3 {
			return nil, nil, false
		}
		y := r[0][:4]
		if len(months[y]) == 0 {
			years = append(years, y)
		}
		months[y] = append(months[y], r)
	}
	years = slices.DeleteFunc(years, func(y string) bool { return len(months[y]) != 12 })
	if len(years) < 2 {
		return nil, nil, false
	}
	return yearRow(years[0], months[years[0]], share, mean), yearRow(years[len(years)-1], months[years[len(years)-1]], share, mean), true
}

// yearRow folds twelve month rows into one row of the same shape: a share sums its parts, a mean weighs each month by
// its rows, and a count or sum is the monthly average.
func yearRow(year string, rows [][]string, share, mean bool) []string {
	width := len(rows[0])
	sums := make([]float64, width)
	var weighted float64
	for _, r := range rows {
		n, _ := strconv.ParseFloat(r[width-1], 64)
		for i := 1; i < width; i++ {
			v, _ := strconv.ParseFloat(r[i], 64)
			sums[i] += v
		}
		v, _ := strconv.ParseFloat(r[1], 64)
		weighted += v * n
	}
	out := []string{"the " + year + " monthly average"}
	for i := 1; i < width; i++ {
		v := sums[i] / float64(len(rows))
		switch {
		case i == width-1:
			v = sums[i]
		case mean && i == 1 && sums[width-1] > 0:
			v = weighted / sums[width-1]
		case share:
			v = sums[i]
		}
		out = append(out, strconv.FormatFloat(v, 'f', -1, 64))
	}
	return out
}

// readRow reads one result row: the time key, the first measure (two columns for a cube share) and the row count.
func readRow(row []string, share bool) (value float64, rows int64, valueErr, rowsErr error) {
	if len(row) < 3 {
		return 0, 0, errors.New("the row is too short"), nil
	}
	rows, rowsErr = strconv.ParseInt(row[len(row)-1], 10, 64)
	value, valueErr = strconv.ParseFloat(row[1], 64)
	if share && valueErr == nil {
		den, err := strconv.ParseFloat(row[2], 64)
		if err != nil || den == 0 {
			return 0, rows, errors.New("the share has no denominator"), rowsErr
		}
		value /= den
	}
	return value, rows, valueErr, rowsErr
}

func filterKey(fs []askceap.Filter) string {
	parts := make([]string, 0, len(fs))
	for _, f := range fs {
		parts = append(parts, fmt.Sprintf("%s %s %v", f.Column, f.Op, f.Value))
	}
	slices.Sort(parts)
	return strings.Join(parts, "; ")
}

// runSQL reserves the cost, starts the query, waits for it and settles what it scanned. A base-table query runs
// through the heavy runner, which holds its own estimate; one over askceap.MaxHeavyUSD cannot be checked.
func (k *Checker) runSQL(ctx context.Context, sqlText string, heavy bool, bytes int64) ([][]string, error) {
	res := ""
	if heavy {
		if usd := float64(max(bytes, askceap.MinScanBytes)) / 1e12 * askceap.USDPerTB; usd > askceap.MaxHeavyUSD {
			return nil, cannotf("the check would cost %.2f USD, over the %.2f USD cost check", usd, askceap.MaxHeavyUSD)
		}
	} else {
		var err error
		if res, err = k.Budget.Reserve(ctx, k.Scope.Unit, askceap.KindAthena, askceap.CubeReserveUSD); err != nil {
			return nil, cannotf("the cost check refused the query: %s", err)
		}
	}
	id, err := k.Runner.Start(ctx, askceap.Job{SQL: sqlText, Heavy: heavy, Bytes: bytes, Unit: k.Scope.Unit})
	if err != nil {
		return nil, fmt.Errorf("start the query: %w", err)
	}
	rows, scanned, err := k.poll(ctx, id)
	if err != nil {
		return nil, err
	}
	if res != "" {
		if err := k.Budget.Settle(ctx, res, float64(max(scanned, askceap.MinScanBytes))/1e12*askceap.USDPerTB); err != nil {
			return nil, fmt.Errorf("settle the query cost: %w", err)
		}
	}
	return rows, nil
}

// fullPeriods leaves out a first or last time group the data holds only part of, by its row count, so an idea is
// never judged on a part month at an edge of the data.
func fullPeriods(rows [][]string) [][]string {
	counts := make([]float64, len(rows))
	for i, r := range rows {
		counts[i], _ = strconv.ParseFloat(r[len(r)-1], 64)
	}
	lo, hi, _ := cube.FullPeriods(counts)
	return rows[lo : hi+1]
}
