package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

const maxAppFeatures = 40

// notFeatures are the columns of a feature table an app never sees: the key, the label and what CEAP derives from it.
var notFeatures = []string{"entity_key", "label", "label_time", "rule", "rule_given", "in_population", "split", "_dataset_version", "model_version", "window"}

var numberTypes = []string{"double", "real", "integer", "bigint", "smallint", "tinyint", "decimal", "float"}

// featureTableOf is the feature table the champion's scores were made from: brain_ beside score_ for a plan outcome,
// __feat_ beside __score_ for a column label.
func featureTableOf(scoreTable string) string {
	if rest, ok := strings.CutPrefix(scoreTable, "score_"); ok {
		return "brain_" + rest
	}
	return strings.Replace(scoreTable, "__score_", "__feat_", 1)
}

func featureColumnsSQL(table string) string {
	return fmt.Sprintf(`SELECT column_name, data_type FROM information_schema.columns WHERE table_schema = 'ceap' AND table_name = %s ORDER BY ordinal_position`, sqlString(table))
}

// numberColumns are the number columns an app may read, at most 40, never the key or the label.
func numberColumns(rows [][]string) []string {
	var out []string
	for _, r := range rows {
		if len(r) < 2 || slices.Contains(notFeatures, r[0]) {
			continue
		}
		kind := strings.ToLower(r[1])
		if slices.ContainsFunc(numberTypes, func(t string) bool { return strings.HasPrefix(kind, t) }) && len(out) < maxAppFeatures {
			out = append(out, r[0])
		}
	}
	return out
}

func maxOf(cols []string) string {
	parts := make([]string, len(cols))
	for i, c := range cols {
		parts[i] = fmt.Sprintf("CAST(max(f.%q) AS double)", c)
	}
	return strings.Join(parts, ", ")
}

// scoreFeatureSQL reads the feature row of each scored unit: the latest order's row up to the as-of day when the
// score picks the latest order, else the row of the scored entity.
func scoreFeatureSQL(r mr.Recipe, scoreTable string, model int, day string, cols []string) (string, error) {
	_, plan, err := outcomeTable(r)
	if err != nil {
		return "", err
	}
	feat := featureTableOf(scoreTable)
	s, _ := mr.Settings[mr.ScoreSettings](r.Block(mr.BlockScore))
	if s.Pick == mr.PickLatestOrder && plan != nil && plan.Orders != nil && plan.Orders.Person != "" {
		o := plan.Orders
		src := "ds_" + o.Dataset
		return fmt.Sprintf(`WITH o AS (SELECT CAST(%q AS varchar) AS unit, CAST(%q AS varchar) AS ord, %q AS t FROM %q `+
			`WHERE _dataset_version = (SELECT max(_dataset_version) FROM %q) AND %q IS NOT NULL AND CAST(%q AS date) <= DATE %s), `+
			`l AS (SELECT unit, max_by(ord, t) AS ord FROM o GROUP BY unit) `+
			`SELECT l.unit, %s FROM l JOIN %q f ON CAST(f.entity_key AS varchar) = l.ord GROUP BY 1`,
			o.Person, o.Key, o.Ordered, src, src, o.Person, o.Ordered, sqlString(day), maxOf(cols), feat), nil
	}
	version := fmt.Sprintf("(SELECT max(model_version) FROM %q)", scoreTable)
	if model > 0 {
		version = fmt.Sprint(model)
	}
	return fmt.Sprintf(`SELECT CAST(f.entity_key AS varchar), %s FROM %q f JOIN (SELECT DISTINCT CAST(entity_key AS varchar) AS k FROM %q WHERE model_version = %s) s `+
		`ON CAST(f.entity_key AS varchar) = s.k GROUP BY 1`, maxOf(cols), feat, scoreTable, version), nil
}

// readScoreFeatures are the number features of each unit the champion scored, read from the champion's own feature
// table; a unit with no row reads none.
func readScoreFeatures(ctx context.Context, r mr.Recipe, model int, day string) (features map[string]map[string]float64, feat string, err error) {
	table, _, err := outcomeTable(r)
	if err != nil {
		return nil, "", err
	}
	feat = featureTableOf(table)
	rows, err := world.Lake.Query(ctx, featureColumnsSQL(feat))
	if err != nil {
		return nil, "", err
	}
	cols := numberColumns(rows)
	if len(cols) == 0 {
		return nil, "", permanent("the feature table %s holds no number column a score app can read; train the recipe first", feat)
	}
	q, err := scoreFeatureSQL(r, table, model, day, cols)
	if err != nil {
		return nil, "", err
	}
	if rows, err = world.Lake.Query(ctx, q); err != nil {
		return nil, "", err
	}
	features = map[string]map[string]float64{}
	for _, row := range rows {
		if len(row) != len(cols)+1 || row[0] == "" {
			continue
		}
		f := map[string]float64{}
		for i, c := range cols {
			if v := textNumber(row[i+1]); !math.IsNaN(v) {
				f[c] = v
			}
		}
		features[row[0]] = f
	}
	return features, feat, nil
}

func withFeatures(units []Unit, features map[string]map[string]float64) []Unit {
	out := slices.Clone(units)
	for i := range out {
		f := features[out[i].Key]
		if f == nil {
			f = map[string]float64{}
		}
		out[i].Features = f
	}
	return out
}

func checkScorePurpose(r mr.Recipe) error {
	if r.Purpose != mr.PurposeClassify && r.Purpose != mr.PurposeRank {
		return permanent("a code score fills classify and rank recipes; a %s recipe is scored by CEAP", r.Purpose)
	}
	return nil
}

// scoreAppHandler runs a score app in the score block: CEAP reads the champion's scores and the feature row of each
// unit, copies them under the run's own prefix with hashed keys, and the app writes one score per unit.
func scoreAppHandler(ctx context.Context, in *runner.BlockInput) (runner.Handler, bool, error) {
	if err := checkScorePurpose(in.Recipe); err != nil {
		return runner.Handler{}, false, err
	}
	b, ba, err := readBundle(ctx, in.Recipe, mr.BlockScore, in.Version.App)
	if err != nil {
		return runner.Handler{}, false, err
	}
	for _, side := range []string{"champion", "scoreData"} {
		if _, err := in.Side(side); err != nil {
			return runner.Handler{}, false, err
		}
	}
	s, err := scoreOutcome(ctx, in)
	if err != nil {
		return runner.Handler{}, false, err
	}
	features, feat, err := readScoreFeatures(ctx, in.Recipe, in.Flow.ModelVersion, asOf(in.Flow))
	if err != nil {
		return runner.Handler{}, false, err
	}
	if err := writeCopy(ctx, in, withFeatures(s.units, features), in.Version.Settings); err != nil {
		return runner.Handler{}, false, err
	}
	return appGlue(in, b, ba, len(s.units), func(ctx context.Context, in *runner.BlockInput) (runner.Output, error) {
		return collectScore(ctx, in, b, s, feat)
	}), true, nil
}

// CheckScoreRows is the score contract check: exactly one row per input unit, each with a score that is a finite
// number, between 0 and 1 for a classify recipe; extra columns are dropped and an arm column fails the check.
func CheckScoreRows(rows []map[string]any, known map[string]string, purpose string) (scores map[string]float64, dropped int, err error) {
	if rows == nil {
		return nil, 0, permanent("the app returned no list of rows")
	}
	scores = map[string]float64{}
	for i, row := range rows {
		unit, v, extra, err := checkScoreRow(i, row, known, purpose)
		if err != nil {
			return nil, 0, err
		}
		if _, twice := scores[unit]; twice {
			return nil, 0, permanent("row %d scores a unit twice", i+1)
		}
		scores[unit], dropped = v, dropped+extra
	}
	if len(scores) != len(known) {
		return nil, 0, permanent("the app scored %d of %d units; a score app scores every unit", len(scores), len(known))
	}
	return scores, dropped, nil
}

func checkScoreRow(i int, row map[string]any, known map[string]string, purpose string) (unit string, score float64, dropped int, err error) {
	key, _ := row["unitKey"].(string)
	unit, ok := known[key]
	if !ok {
		return "", 0, 0, permanent("row %d names a unit that is not in the input", i+1)
	}
	score, ok = row["score"].(float64)
	if !ok || math.IsNaN(score) || math.IsInf(score, 0) {
		return "", 0, 0, permanent("row %d: score must be a number", i+1)
	}
	if purpose == mr.PurposeClassify && (score < 0 || score > 1) {
		return "", 0, 0, permanent("row %d: a classify score is a chance between 0 and 1", i+1)
	}
	for col := range row {
		switch {
		case col == "unitKey" || col == "score":
		case slices.Contains(armColumns, col):
			return "", 0, 0, permanent("a score app's output has no %s column; CEAP's arm step chooses who is held out", col)
		default:
			dropped++
		}
	}
	return unit, score, dropped, nil
}

// appScores are the units with the scores the app wrote, after the contract check.
func appScores(ctx context.Context, in *runner.BlockInput, units []Unit, b app.BlockBundle, purpose string) ([]Unit, map[string]any, error) {
	out, keys, err := readAppOut(ctx, in, b.App)
	if err != nil {
		return nil, nil, err
	}
	scores, extra, err := CheckScoreRows(out.Rows, keys.Keys, purpose)
	if err != nil {
		return nil, nil, err
	}
	scored := make([]Unit, len(units))
	for i := range units {
		u := units[i]
		u.Features = nil
		v, ok := scores[u.Key]
		if !ok {
			return nil, nil, permanent("the app scored a unit set that differs from the input")
		}
		u.Score = v
		scored[i] = u
	}
	about := map[string]any{"app": b.App, "sha256": b.SHA256, "droppedColumns": extra, "seconds": out.Seconds, "report": orMap(out.Report),
		"note": "What the app says about itself is shown and never used."}
	return scored, about, nil
}

func collectScore(ctx context.Context, in *runner.BlockInput, b app.BlockBundle, s scored, feat string) (runner.Output, error) {
	units, about, err := appScores(ctx, in, s.units, b, in.Recipe.Purpose)
	if err != nil {
		return runner.Output{}, err
	}
	key, err := writeUnits(ctx, in, "scores", units)
	if err != nil {
		return runner.Output{}, err
	}
	about["features"] = feat
	data := map[string]any{"scores": tableRef(s.table, key), "rows": s.rows, "units": len(units), "scoredAt": world.Now().UTC().Format(time.RFC3339),
		"modelRef": s.ref, "dataVersion": s.data, "app": about}
	words := fmt.Sprintf("The app %s scored %d units from the features of %s; CEAP checked its output against the score contract.", b.App, len(units), feat)
	return runner.Output{Data: data, Counts: runner.Counts{In: int64(s.rows), Out: int64(len(units))}, Sentence: words, CostUSD: appGlueUSD}, nil
}

// scoreHoldoutHandler is the trial of an experiment whose proposal swaps in a code score: the app scores the units a
// past practice run kept, from their features on that day; the live select then picks from the app's scores and from
// the default's, and CEAP compares the outcome of the two pick lists.
func scoreHoldoutHandler(ctx context.Context, in *runner.BlockInput, live mr.Recipe) (runner.Handler, bool, error) {
	if err := checkScorePurpose(live); err != nil {
		return runner.Handler{}, false, err
	}
	b, ba, err := readBundle(ctx, in.Recipe, mr.BlockScore, in.Recipe.Block(mr.BlockScore).App)
	if err != nil {
		return runner.Handler{}, false, err
	}
	hc, err := readHoldoutCase(ctx, in.Flow.RecipeID, live)
	if err != nil {
		return runner.Handler{}, false, err
	}
	features, _, err := readScoreFeatures(ctx, live, hc.past.Input.ModelVersion, asOf(hc.past.Input))
	if err != nil {
		return runner.Handler{}, false, err
	}
	if err := writeCopy(ctx, in, withFeatures(hc.units, features), in.Recipe.Block(mr.BlockScore).Settings); err != nil {
		return runner.Handler{}, false, err
	}
	return appGlue(in, b, ba, len(hc.units), func(ctx context.Context, in *runner.BlockInput) (runner.Output, error) {
		units, about, err := appScores(ctx, in, hc.units, b, live.Purpose)
		if err != nil {
			return runner.Output{}, err
		}
		s, err := mr.Settings[mr.SelectSettings](live.Block(mr.BlockSelect))
		if err != nil {
			return runner.Output{}, permanent("select settings: %v", err)
		}
		picked, err := pickByRule(units, s)
		if err != nil {
			return runner.Output{}, err
		}
		return judgeHoldout(ctx, b, hc, picked, about, mr.BlockScore, "score")
	}), true, nil
}
