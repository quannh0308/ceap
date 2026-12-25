package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

func scoreHandler() runner.Handler { return runner.Handler{Kind: runner.KindLambda, Run: runScore} }

// scored is what the score block read: its units, the table the rows live in and how many rows it holds.
type scored struct {
	units []Unit
	table string
	rows  int
	ref   string
	words string
	data  int
}

func runScore(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	if err := ensureReady(ctx); err != nil {
		return runner.Output{}, err
	}
	if _, err := b.Side("champion"); err != nil {
		return runner.Output{}, err
	}
	if _, err := b.Side("scoreData"); err != nil {
		return runner.Output{}, err
	}
	var s scored
	m, sm, err := mr.Model{}, false, error(nil)
	if b.Flow.ModelVersion > 0 && b.Store() != nil {
		m, sm, err = sageMakerChampion(ctx, b.Store(), b.Flow.RecipeID, b.Flow.ModelVersion)
	}
	if err != nil {
		return runner.Output{}, err
	}
	switch {
	case sm:
		s, err = scoreSageMaker(ctx, b, m)
	default:
		s, err = scoreToday(ctx, b)
	}
	if err != nil {
		return runner.Output{}, err
	}
	return scoredOutput(ctx, b, s)
}

type modelReader interface {
	GetModel(ctx context.Context, recipeID string, n int) (mr.Model, error)
}

// sageMakerChampion is the champion model when SageMaker trained it; a version with no model item keeps today's
// scoring, and any other read error stops the run, since the scorer cannot be picked without the item.
func sageMakerChampion(ctx context.Context, models modelReader, recipeID string, version int) (mr.Model, bool, error) {
	m, err := models.GetModel(ctx, recipeID, version)
	if errors.Is(err, mr.ErrNotFound) {
		return mr.Model{}, false, nil
	}
	if err != nil {
		return mr.Model{}, false, fmt.Errorf("read model version %d of recipe %s to pick its scorer: %w", version, recipeID, err)
	}
	return m, m.Backend == mr.BackendSageMaker, nil
}

func scoreToday(ctx context.Context, b *runner.BlockInput) (scored, error) {
	var s scored
	var err error
	switch b.Recipe.Purpose {
	case mr.PurposeForecast:
		s, err = scoreForecast(ctx, b)
	case mr.PurposeClassify, mr.PurposeRank:
		s, err = scoreOutcome(ctx, b)
	default:
		return s, permanent("a %s recipe is scored by its finder; the score block reads forecast, classify and rank", b.Recipe.Purpose)
	}
	return s, err
}

func scoredOutput(ctx context.Context, b *runner.BlockInput, s scored) (runner.Output, error) {
	if len(s.units) == 0 {
		return runner.Output{}, permanent("model version %d wrote no scores for %s of this data, so there is nothing to pick from; train the recipe again on this data",
			b.Flow.ModelVersion, mr.UnitPlural(b.Recipe.Unit.Kind))
	}
	key, err := writeUnits(ctx, b, "scores", s.units)
	if err != nil {
		return runner.Output{}, err
	}
	data := map[string]any{"scores": tableRef(s.table, key), "rows": s.rows, "units": len(s.units), "scoredAt": world.Now().UTC().Format(time.RFC3339), "modelRef": s.ref, "dataVersion": s.data}
	n := int64(len(s.units))
	return runner.Output{Data: data, Counts: runner.Counts{In: int64(s.rows), Out: n}, Sentence: s.words}, nil
}

// forecastRunSQL lists the forecast runs of a family, newest first, with the origin each forecast starts at.
func forecastRunSQL(family string) string {
	return fmt.Sprintf(`SELECT _dataset_version, run_id, CAST(max(origin) AS varchar) FROM %q GROUP BY 1, 2 ORDER BY max(written_at) DESC LIMIT 20`, cube.ForecastTable(family))
}

func forecastRowsSQL(family string, version int, run string) string {
	return fmt.Sprintf(`SELECT series, CAST(at AS varchar), band, measure, value, low, high, peak, CAST(origin AS varchar), method FROM %q `+
		`WHERE _dataset_version = %d AND run_id = %s AND grain = 'place_hour_day' ORDER BY 1, 2, 4`, cube.ForecastTable(family), version, sqlString(run))
}

// pickForecastRun is the run whose origin falls on the flow's origin day, else the newest run.
func pickForecastRun(rows [][]string, origin string) (version int, run, at string, err error) {
	if len(rows) == 0 {
		return 0, "", "", permanent("the family has no forecast run yet: train the forecast first")
	}
	pick := rows[0]
	for _, r := range rows {
		if origin != "" && strings.HasPrefix(r[2], origin[:min(len(origin), 10)]) {
			pick = r
			break
		}
	}
	v, _ := strconv.Atoi(pick[0])
	return v, pick[1], pick[2], nil
}

// practiceRunID names the forecast a practice train run of a model version wrote at its past origin.
func practiceRunID(recipeID string, model int) string { return fmt.Sprintf("%s-m%d", recipeID, model) }

func practiceRunSQL(family, run string) string {
	return fmt.Sprintf(`SELECT _dataset_version, run_id, CAST(max(origin) AS varchar) FROM %q WHERE run_id = %s GROUP BY 1, 2`,
		cube.ReplayForecastTable(family), sqlString(run))
}

func practiceRowsSQL(family string, version int, run string) string {
	return strings.Replace(forecastRowsSQL(family, version, run), fmt.Sprintf("%q", cube.ForecastTable(family)),
		fmt.Sprintf("%q", cube.ReplayForecastTable(family)), 1)
}

// scorePractice reads the forecast the live model made at the practice origin, when its train run wrote one there.
func scorePractice(ctx context.Context, b *runner.BlockInput, main string) (scored, bool) {
	if b.Flow.Mode != mr.ModePractice || b.Flow.Origin == "" || b.Flow.ModelVersion == 0 {
		return scored{}, false
	}
	run := practiceRunID(b.Recipe.RecipeID, b.Flow.ModelVersion)
	runs, err := world.Lake.Query(ctx, practiceRunSQL(b.Recipe.Family, run))
	if err != nil || len(runs) == 0 || len(runs[0]) < 3 || !strings.HasPrefix(runs[0][2], b.Flow.Origin[:min(len(b.Flow.Origin), 10)]) {
		return scored{}, false
	}
	version, _ := strconv.Atoi(runs[0][0])
	rows, err := world.Lake.Query(ctx, practiceRowsSQL(b.Recipe.Family, version, run))
	units := forecastUnits(rows, main)
	if err != nil || len(units) == 0 {
		return scored{}, false
	}
	words := fmt.Sprintf("Read the forecast that model version %d made on the practice day %s: %d %s over %d rows.",
		b.Flow.ModelVersion, runs[0][2][:min(len(runs[0][2]), 16)], len(units), mr.UnitPlural(b.Recipe.Unit.Kind), len(rows))
	return scored{units: units, table: cube.ReplayForecastTable(b.Recipe.Family), rows: unitRows(units),
		ref: fmt.Sprintf("forecast %d/%s", version, run), words: words, data: version}, true
}

func scoreForecast(ctx context.Context, b *runner.BlockInput) (scored, error) {
	t, _ := mr.Settings[mr.TargetSettings](b.Recipe.Block(mr.BlockTarget))
	if s, ok := scorePractice(ctx, b, cmp.Or(t.MainMeasure(), "rides")); ok {
		return s, nil
	}
	runs, err := world.Lake.Query(ctx, forecastRunSQL(b.Recipe.Family))
	if err != nil {
		return scored{}, err
	}
	version, run, origin, err := pickForecastRun(runs, b.Flow.Origin)
	if err != nil {
		return scored{}, err
	}
	rows, err := world.Lake.Query(ctx, forecastRowsSQL(b.Recipe.Family, version, run))
	if err != nil {
		return scored{}, err
	}
	units := forecastUnits(rows, cmp.Or(t.MainMeasure(), "rides"))
	if len(units) == 0 {
		return scored{}, permanent("forecast run %s of version %d holds no zone-hour rows", run, version)
	}
	words := fmt.Sprintf("Read the forecast of data version %d %s: %d %s over %d rows.", version, forecastSpanWords(units, origin, world.Now()), len(units), mr.UnitPlural(b.Recipe.Unit.Kind), len(rows))
	if b.Flow.Origin != "" && !strings.HasPrefix(origin, b.Flow.Origin[:min(len(b.Flow.Origin), 10)]) {
		words += fmt.Sprintf(" No forecast starts at %s, so the newest one is read.", b.Flow.Origin)
	}
	return scored{units: units, table: cube.ForecastTable(b.Recipe.Family), rows: unitRows(units), ref: fmt.Sprintf("forecast %d/%s", version, run), words: words, data: version}, nil
}

// forecastUnits turns forecast rows into one unit per zone-hour: every measure's value, the main measure's value and
// 80% bounds as its score, and the peak mark of the rides row, as the peak push reads it.
// forecastSpanWords says which hours a forecast covers, and that the data ended before them when they are all past.
func forecastSpanWords(units []Unit, origin string, now time.Time) string {
	var first, last time.Time
	for i := range units {
		at := readAt(units[i].At)
		if first.IsZero() || at.Before(first) {
			first = at
		}
		if at.After(last) {
			last = at
		}
	}
	span := fmt.Sprintf("for %s to %s", first.Format("2 Jan 2006 15:04"), last.Format("2 Jan 2006 15:04"))
	if end := readAt(origin); !end.IsZero() && last.Before(now) {
		span += fmt.Sprintf(", the hours after the data ended on %s, not the days ahead", end.Format("2 Jan 2006 15:04"))
	}
	return span
}

func forecastUnits(rows [][]string, main string) []Unit {
	byKey := map[string]*Unit{}
	var order []string
	for _, r := range rows {
		if len(r) < 10 {
			continue
		}
		zone, at := strings.TrimSuffix(r[0], ".0"), readAt(r[1])
		if zone == "" || at.IsZero() {
			continue
		}
		key := fmt.Sprintf("%s#%s#%d", zone, at.Format(time.DateOnly), at.Hour())
		u := byKey[key]
		if u == nil {
			u = &Unit{Key: key, Zone: zone, Day: at.Format(time.DateOnly), Hour: at.Hour(), At: at.Format(time.RFC3339), Band: r[2],
				Origin: readAt(r[8]).Format(time.RFC3339), Values: map[string]float64{}, Score: math.NaN()}
			byKey[key] = u
			order = append(order, key)
		}
		u.Rows++
		measure, value := r[3], textNumber(r[4])
		u.Values[measure] = value
		if measure == "rides" && r[7] == "true" {
			u.Peak = true
		}
		if measure == main {
			u.Score, u.Low, u.High, u.Method = value, textNumber(r[5]), textNumber(r[6]), r[9]
		}
	}
	out := make([]Unit, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	return out
}

func unitRows(units []Unit) int {
	n := 0
	for i := range units {
		n += units[i].Rows
	}
	return n
}

func readAt(s string) time.Time {
	s = strings.TrimSuffix(s, " UTC")
	for _, layout := range []string{"2006-01-02 15:04:05.999999", time.DateTime, time.RFC3339, time.DateOnly} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func textNumber(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return math.NaN()
	}
	return v
}

// outcomeTable is where the outcome job writes the champion's scores: column outcomes per family table, plan and goal
// outcomes by the outcome name.
func outcomeTable(r mr.Recipe) (table string, plan *brain.Plan, err error) {
	c, err := mr.Compile(r)
	if err != nil {
		return "", nil, permanent("compile the recipe: %v", err)
	}
	switch {
	case c.Brain != nil:
		return fmt.Sprintf("ds_%s__score_%s", c.Brain.Dataset, strings.ReplaceAll(c.Brain.Name, "-", "_")), nil, nil
	case c.Plan != nil && len(c.Plan.Outcomes) > 0:
		return fmt.Sprintf("score_%s_%s", c.Plan.Dataset, strings.ReplaceAll(c.Plan.Outcomes[0].Name, "-", "_")), c.Plan, nil
	}
	return "", nil, permanent("the recipe compiles to no scored outcome")
}

func outcomeSQL(table string, model int) string {
	version := fmt.Sprintf("(SELECT max(model_version) FROM %q)", table)
	if model > 0 {
		version = strconv.Itoa(model)
	}
	return fmt.Sprintf(`SELECT CAST(entity_key AS varchar), chance FROM %q WHERE model_version = %s`, table, version)
}

// latestOrderSQL scores each buyer by their latest order up to the as-of day.
func latestOrderSQL(table string, model int, orders *brain.Table, day string) string {
	version := fmt.Sprintf("(SELECT max(model_version) FROM %q)", table)
	if model > 0 {
		version = strconv.Itoa(model)
	}
	src := "ds_" + orders.Dataset
	return fmt.Sprintf(`WITH o AS (SELECT CAST(%q AS varchar) AS unit, CAST(%q AS varchar) AS ord, %q AS t FROM %q `+
		`WHERE _dataset_version = (SELECT max(_dataset_version) FROM %q) AND %q IS NOT NULL AND CAST(%q AS date) <= DATE %s), `+
		`l AS (SELECT unit, max_by(ord, t) AS ord FROM o GROUP BY unit) `+
		`SELECT l.unit, max(s.chance) FROM l JOIN %q s ON CAST(s.entity_key AS varchar) = l.ord WHERE s.model_version = %s GROUP BY 1`,
		orders.Person, orders.Key, orders.Ordered, src, src, orders.Person, orders.Ordered, sqlString(day), table, version)
}

func scoreOutcome(ctx context.Context, b *runner.BlockInput) (scored, error) {
	table, plan, err := outcomeTable(b.Recipe)
	if err != nil {
		return scored{}, err
	}
	s, _ := mr.Settings[mr.ScoreSettings](b.Recipe.Block(mr.BlockScore))
	latest := s.Pick == mr.PickLatestOrder && plan != nil && plan.Orders != nil && plan.Orders.Person != ""
	if latest && b.Flow.Mode == mr.ModePractice && b.Flow.Origin != "" && b.Flow.ModelVersion > 0 {
		own := practiceScoreTable(plan.Orders.Dataset, b.Recipe.RecipeID)
		if rows, err := world.Lake.Query(ctx, latestOrderSQL(own, b.Flow.ModelVersion, plan.Orders, asOf(b.Flow))); err == nil && len(rows) > 0 {
			return outcomeUnits(rows, b, own), nil
		}
	}
	q := outcomeSQL(table, b.Flow.ModelVersion)
	if latest {
		q = latestOrderSQL(table, b.Flow.ModelVersion, plan.Orders, asOf(b.Flow))
	}
	rows, err := world.Lake.Query(ctx, q)
	if err != nil {
		return scored{}, err
	}
	return outcomeUnits(rows, b, table), nil
}

// practiceScoreTable holds the scores a practice train run of a recipe made on every order up to its as-of day.
func practiceScoreTable(dataset, recipeID string) string {
	return fmt.Sprintf("score_%s_recipe_%s", dataset, strings.ReplaceAll(recipeID, "-", "_"))
}

func outcomeUnits(rows [][]string, b *runner.BlockInput, table string) scored {
	units := make([]Unit, 0, len(rows))
	for _, r := range rows {
		if len(r) < 2 || r[0] == "" {
			continue
		}
		units = append(units, Unit{Key: r[0], Score: textNumber(r[1]), Rows: 1})
	}
	slices.SortFunc(units, func(a, b Unit) int { return strings.Compare(a.Key, b.Key) })
	words := fmt.Sprintf("Read the scores of %d %s that model version %d wrote.", len(units), mr.UnitPlural(b.Recipe.Unit.Kind), b.Flow.ModelVersion)
	return scored{units: units, table: table, rows: len(units), ref: fmt.Sprintf("%s model %d", table, b.Flow.ModelVersion), words: words}
}
