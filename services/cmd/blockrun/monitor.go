package main

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/quannh0308/ceap/services/internal/models/health"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	// LiveGainBar is the forecast bar the live error is held to: the judge's WAPE gain of 0.10 over last week's pattern.
	LiveGainBar = 0.10
	// PSIBar is the score drift that flags a classify or rank model, as the drift monitor reads it.
	PSIBar = 0.2
)

func monitorHandler() runner.Handler { return runner.Handler{Kind: runner.KindLambda, Run: runMonitor} }

func runMonitor(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	if err := ensureReady(ctx); err != nil {
		return runner.Output{}, err
	}
	data, err := mainData(b)
	if err != nil {
		return runner.Output{}, err
	}
	ref, err := b.Side("championReference")
	if err != nil {
		return runner.Output{}, err
	}
	if _, err := b.Side("currentFeatures"); err != nil {
		return runner.Output{}, err
	}
	key, _ := data["snapshot"].(string)
	var s Snapshot
	if err := world.Lake.GetJSON(ctx, key, &s); err != nil {
		return runner.Output{}, err
	}
	n := int64(len(s.Units))
	out := runner.Output{Counts: runner.Counts{In: n, Out: n}}
	switch b.Recipe.Purpose {
	case mr.PurposeForecast:
		version, _ := data["dataVersion"].(float64)
		out.Data, out.Sentence, err = forecastDrift(ctx, b.Recipe.Family, int(version), s.Units, zoneMeasure(b.Recipe))
	default:
		out.Data, out.Sentence = scoreDrift(s.Units, ref)
	}
	if err == nil {
		recordRecipeHealth(ctx, b, data, out.Data, out.Sentence, len(s.Units))
	}
	return out, err
}

// actualsSQL reads the rides per zone-hour of one cube version, or of the newest one when version is 0.
func actualsSQL(family string, version int, from, to string) string {
	v := latestVersion(family)
	if version > 0 {
		v = fmt.Sprint(version)
	}
	return fmt.Sprintf(`SELECT place, day, hour, sum("rows") FROM %q WHERE _dataset_version = %s AND grain = 'place_hour_day' AND hour BETWEEN 0 AND 23 `+
		`AND day BETWEEN %s AND %s GROUP BY 1, 2, 3`, cube.Table(family), v, sqlString(from), sqlString(to))
}

func latestVersion(family string) string {
	return fmt.Sprintf("(SELECT max(_dataset_version) FROM %q)", cube.Table(family))
}

// forecastDrift reads the live error of a forecast on the days that have passed since its origin: the WAPE of the
// forecast of the measure the recipe picks by against the WAPE of the same hour a week earlier, as the judge's bar
// reads it.
func forecastDrift(ctx context.Context, family string, version int, units []Unit, measure string) (data map[string]any, words string, err error) {
	if len(units) == 0 || version == 0 {
		return map[string]any{"flag": false, "experimentStarted": false}, "No forecast to watch.", nil
	}
	origin := readAt(units[0].Origin)
	from, to := origin.AddDate(0, 0, -7).Format(time.DateOnly), origin.AddDate(0, 0, 14).Format(time.DateOnly)
	q := actualsSQL(family, version, from, to)
	if measure == measureSpeed {
		q = speedActualsSQL(family, from, to)
	}
	rows, err := world.Lake.Query(ctx, q)
	if err != nil {
		return nil, "", err
	}
	errModel, errBase, total, days := liveErrors(units, readActuals(rows), origin, measure)
	if total == 0 || errBase == 0 {
		return map[string]any{"flag": false, "experimentStarted": false}, unreadWords(units, time.Now()), nil
	}
	gain := 1 - errModel/errBase
	flag := gain < LiveGainBar
	words = fmt.Sprintf("On %d passed days the forecast is off by %.1f%% on %s; the same hour a week earlier is off by %.1f%%.", days, 100*errModel/total, measure, 100*errBase/total)
	if flag {
		words += " It no longer beats last week's pattern by the bar."
	}
	return map[string]any{"liveGain": round4(gain), "flag": flag, "experimentStarted": false}, words, nil
}

// unreadWords say why the live error is not read: the forecast's days are still ahead, or they are past and the data
// ends before them, as old data does.
func unreadWords(units []Unit, now time.Time) string {
	last := readAt(units[0].At)
	for i := range units {
		if at := readAt(units[i].At); at.After(last) {
			last = at
		}
	}
	if last.Before(now) {
		return "The forecast's days are past, but your data ends before them, so the live error is read only when a version covers them."
	}
	return "No forecast day has passed yet, so the live error is not read."
}

// readActuals reads actualsSQL's rows by zone-hour key.
func readActuals(rows [][]string) map[string]float64 {
	actual := map[string]float64{}
	for _, r := range rows {
		if len(r) >= 4 {
			actual[strings.TrimSuffix(r[0], ".0")+"#"+r[1]+"#"+r[2]] = textNumber(r[3])
		}
	}
	return actual
}

// liveErrors sum the forecast's and the baseline's absolute errors of one measure on the zone-hours after the origin.
func liveErrors(units []Unit, actual map[string]float64, origin time.Time, measure string) (errModel, errBase, total float64, days int) {
	seen := map[string]bool{}
	for i := range units {
		u := &units[i]
		got, ok := actual[u.Key]
		at := readAt(u.At)
		if !ok || !at.After(origin) {
			continue
		}
		week := at.AddDate(0, 0, -7)
		base, okBase := actual[fmt.Sprintf("%s#%s#%d", u.Zone, week.Format(time.DateOnly), week.Hour())]
		if !okBase {
			continue
		}
		errModel += math.Abs(u.Values[measure] - got)
		errBase += math.Abs(base - got)
		total += got
		seen[u.Day] = true
	}
	return errModel, errBase, total, len(seen)
}

// scoreDrift is the population stability of the scores against the champion's reference deciles, when the champion
// stores them.
func scoreDrift(units []Unit, ref any) (data map[string]any, words string) {
	edges := referenceEdges(ref)
	if len(edges) == 0 || len(units) == 0 {
		return map[string]any{"flag": false, "experimentStarted": false}, "The champion stores no score reference yet, so drift is not read."
	}
	scores := make([]float64, 0, len(units))
	for i := range units {
		scores = append(scores, units[i].Score)
	}
	psi := PSI(scores, edges)
	flag := psi >= PSIBar
	words = fmt.Sprintf("Score drift against the champion: PSI %.3f.", psi)
	return map[string]any{"psiScore": round4(psi), "flag": flag, "experimentStarted": false}, words
}

func referenceEdges(ref any) []float64 {
	m, ok := ref.(map[string]any)
	if !ok {
		return nil
	}
	raw, _ := m["scoreDeciles"].([]any)
	var out []float64
	for _, v := range raw {
		if f, ok := v.(float64); ok {
			out = append(out, f)
		}
	}
	return out
}

// PSI compares the share of scores in each bin cut at the reference deciles with the 10% each bin held.
func PSI(scores, edges []float64) float64 {
	counts := make([]float64, len(edges)+1)
	for _, s := range scores {
		i, _ := slices.BinarySearch(edges, s)
		counts[i]++
	}
	want := 1 / float64(len(counts))
	var psi float64
	for _, c := range counts {
		got := math.Max(c/float64(len(scores)), 1e-4)
		psi += (got - want) * math.Log(got/want)
	}
	return psi
}

func round4(v float64) float64 { return math.Round(v*1e4) / 1e4 }

// healthDB is the table the monitor writes a recipe model's health to; built on first use, replaced in tests.
var (
	healthDB   health.DB
	healthOnce sync.Once
)

func healthTable() (db health.DB, table string) {
	healthOnce.Do(func() {
		if healthDB != nil {
			return
		}
		if cfg, err := awsconfig.LoadDefaultConfig(context.Background()); err == nil {
			healthDB = dynamodb.NewFromConfig(cfg)
		}
	})
	return healthDB, os.Getenv("CEAP_TABLE_NAME")
}

// healthRef is the model's ref on the Models page, so its health record opens from the model's row: the model the
// recipe's train block names, or the recipe's own ref.
func healthRef(r mr.Recipe) string {
	if t, _ := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain)); t.Model != "" {
		return t.Model
	}
	return "recipe:" + r.RecipeID
}

// recipeHealth is a recipe model's health on one data version: the score drift the monitor read and the embed job's
// embedding_share items for the non-tabular inputs, judged against the previous version's flags.
func recipeHealth(b *runner.BlockInput, data, found map[string]any, words string, units int, features []health.Feature, previous *health.Record) health.Record {
	version, _ := data["dataVersion"].(float64)
	r := health.Record{Ref: healthRef(b.Recipe), DataVersion: int(version), At: world.Now().UTC().Format(time.RFC3339), RunID: b.Flow.RunID,
		Decider: "recipe", ModelVersion: b.Flow.ModelVersion, Flags: []string{}}
	r.Drift = health.Drift{Records: &units, TooFew: units < health.MinRecords, Features: features, Prediction: scorePrediction(found)}
	r.Flags = monitorFlags(found, &r.Drift)
	var before []string
	if previous != nil {
		before = previous.Flags
	}
	r.State, r.Reason = health.Judge(units, r.Flags, before, features)
	if _, gain := found["liveGain"]; r.Drift.Prediction == nil && len(features) == 0 && !gain && r.State == health.Healthy {
		r.State, r.Reason = health.NotMonitored, "nothing was read on this data version: "+unreadReason(words)
	}
	return r
}

// embeddingFeatures are the embedding_share items of the embed run the scores came from: its drift.json, whose key the
// score output names as embeddingDrift. A tabular model has none.
func embeddingFeatures(ctx context.Context, data map[string]any) ([]health.Feature, error) {
	out := []health.Feature{}
	key, _ := data["embeddingDrift"].(string)
	if key == "" {
		return out, nil
	}
	var drift struct {
		Features []health.Feature `json:"features"`
	}
	if err := world.Lake.GetJSON(ctx, key, &drift); err != nil {
		return out, err
	}
	for i := range drift.Features {
		if drift.Features[i].Kind == health.KindEmbeddingShare {
			out = append(out, drift.Features[i])
		}
	}
	return out, nil
}

// scorePrediction is the score drift the monitor read, as the drift item of the model's chances.
func scorePrediction(found map[string]any) *health.Feature {
	psi, ok := found["psiScore"].(float64)
	if !ok {
		return nil
	}
	state := health.Stable
	if flag, _ := found["flag"].(bool); flag {
		state = health.Drifted
	}
	return &health.Feature{Feature: "chance", Kind: "score", PSI: psi, State: state}
}

// monitorFlags are the drifted inputs, drifted chances, and a forecast's live error past its bar.
func monitorFlags(found map[string]any, d *health.Drift) []string {
	flags := append([]string{}, health.DriftFlags(d.Features)...)
	if d.Prediction != nil && d.Prediction.State == health.Drifted {
		flags = append(flags, "drift:chance")
	}
	if flag, _ := found["flag"].(bool); flag && d.Prediction == nil {
		flags = append(flags, "live_error")
	}
	return flags
}

// unreadReason is the monitor's own sentence for why it read nothing, as a clause.
func unreadReason(words string) string {
	words = strings.TrimSuffix(strings.TrimSpace(words), ".")
	if words == "" {
		return "the monitor recorded no measure"
	}
	return strings.ToLower(words[:1]) + words[1:]
}

// recordRecipeHealth writes the record under the data version the scores name, or the newest stored version of the
// recipe's table when they name none, as a classify score read from its model's table does. The run's own result is
// the truth, so a failed write is logged and the next monitor run writes again.
func recordRecipeHealth(ctx context.Context, b *runner.BlockInput, data, found map[string]any, words string, units int) {
	db, table := healthTable()
	version, _ := data["dataVersion"].(float64)
	if version <= 0 && b.Recipe.Table != "" {
		if latest, err := blockDeps().store.LatestData(ctx, b.Recipe.Table); err == nil {
			version = float64(latest.Version)
			data = maps.Clone(data)
			data["dataVersion"] = version
		}
	}
	if db == nil || table == "" || version <= 0 {
		return
	}
	features, err := embeddingFeatures(ctx, data)
	var prev *health.Record
	if err == nil {
		prev, err = health.Previous(ctx, db, table, healthRef(b.Recipe), int(version))
	}
	if err == nil {
		r := recipeHealth(b, data, found, words, units, features, prev)
		err = health.Put(ctx, db, table, &r)
	}
	if err != nil {
		slog.WarnContext(ctx, "recipe model health not recorded", "recipe", b.Flow.RecipeID, "error", err.Error())
	}
}
