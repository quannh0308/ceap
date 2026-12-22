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
