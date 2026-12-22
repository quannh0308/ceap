package findings

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// recordIdeas is the finder name the hypotheses load writes on its run records; ReadRuns reads it as Ideas.
const recordIdeas = "hypotheses"

// maxPageLines is the most lines a model page shows.
const maxPageLines = 12

// Titles are the model page titles, the same words as the picture lane.
var Titles = map[string]string{Forecast: "Forecast", Segments: "Groups", Anomalies: "Unusual days", Changes: "What changed", Ideas: "Ideas tested"}

// RunsOf keeps the runs of one finder, newest first.
func RunsOf(runs []Run, finder string) []Run {
	out := slices.DeleteFunc(slices.Clone(runs), func(r Run) bool { return r.Finder != finder })
	slices.SortStableFunc(out, func(a, b Run) int { return strings.Compare(b.At, a.At) })
	return out
}

// Share is the label share among flagged entities against the overall share.
type Share struct {
	Flagged float64 `json:"flagged"`
	Overall float64 `json:"overall"`
}

// Page is what one finder found for one version, in plain words with names, not ids.
type Page struct {
	Finder  string   `json:"finder"`
	RunID   string   `json:"runId"`
	Found   []string `json:"found"`
	Hidden  string   `json:"hidden,omitempty"`
	Labels  *Share   `json:"labels,omitempty"`
	SQL     string   `json:"sql,omitempty"`
	BuiltAt string   `json:"builtAt,omitempty"`
}

// CouldNotRead says a passed run whose result query failed: the page shows this, never "not ready yet".
const CouldNotRead = "CEAP could not read what this model found: the query that reads its result failed. CEAP tries again on the next read."

// Hidden says why a run shows no result: it did not run, it skipped, it failed or its judge did not pass. A run that
// passed hides nothing.
func Hidden(r *Run, version int) string {
	switch {
	case r == nil:
		return fmt.Sprintf("Not run yet on version %d. The models run on their own after each load.", version)
	case r.State == stateSkipped:
		return r.Skip
	case r.State != stateSucceeded:
		return "The last run failed, so no result shows. The Pipeline tab has the error."
	case r.Judge == nil:
		return "The run wrote no check, so no result shows."
	case r.Judge.Name == "baseline_only":
		return "Not shown on the Summary: the history is too short to test a model, so CEAP forecasts with the same hour last week."
	case !r.Judge.Passed:
		side := "under"
		if r.Judge.Value > r.Judge.Bar {
			side = "over"
		}
		if atMost[r.Judge.Name] {
			side = "over the most allowed,"
		}
		return fmt.Sprintf("Not shown on the Summary: %s is %s, %s the bar of %s.", JudgeWords(r.Judge.Name), JudgeValue(r.Judge.Name, r.Judge.Value), side,
			JudgeValue(r.Judge.Name, r.Judge.Bar))
	}
	return ""
}

// CheckText says a finder's check in plain words: what it measures, its value, its bar and whether it passed.
func CheckText(j *Judge) string {
	if j == nil {
		return ""
	}
	verdict := "It passed, so the result shows on the Summary."
	if !j.Passed {
		verdict = "It did not pass, so the result stays off the Summary."
	}
	if j.Name == "baseline_only" {
		return "The check: the history is too short to test a model against \"same as last week\", so CEAP shows that baseline. It stays off the Summary."
	}
	bar := "the bar is " + JudgeValue(j.Name, j.Bar)
	if atMost[j.Name] {
		bar = "the bar is at most " + JudgeValue(j.Name, j.Bar)
	}
	return fmt.Sprintf("The check: %s is %s; %s. %s", JudgeWords(j.Name), JudgeValue(j.Name, j.Value), bar, verdict)
}

var judgeWords = map[string]string{
	"wape_gain":     "the gain over \"same as last week\" on past weeks",
	"ari":           "group stability (the same groups when the data is split)",
	"spike_recall":  "the share of planted spikes it finds",
	"move":          "how far a change point moves when one period is left out",
	"baseline_only": "the model's gain over \"same as last week\"",
	"label_ratio":   "how often the unusual entities hold the outcome, against all entities",
	"novel_held":    "the count of new ideas that held",
}

// atMost are the checks that pass at or under their bar.
var atMost = map[string]bool{"move": true}

// AtMost says whether a check passes at or under its bar.
func AtMost(name string) bool { return atMost[name] }

// JudgeWords names a finder's check in plain words.
func JudgeWords(name string) string {
	if w, ok := judgeWords[name]; ok {
		return w
	}
	return "its check (" + strings.ReplaceAll(name, "_", " ") + ")"
}

// JudgeValue writes a check value: a share as a percent, a count as a whole number, anything else with 2 decimals.
func JudgeValue(name string, v float64) string {
	switch name {
	case "wape_gain", "spike_recall":
		return pct(v)
	case "move":
		return plural2(int64(math.Round(v)), "period")
	case "label_ratio":
		return strconv.FormatFloat(v, 'f', 2, 64) + " times"
	case "novel_held":
		return number(math.Round(v))
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}

// PageSQL is the one bounded query that reads what a passed run found; the ideas page reads every idea, held or not.
func PageSQL(dataset string, version int, finder, runID string) string {
	where := fmt.Sprintf("WHERE _dataset_version = %d AND run_id = '%s'", version, runID)
	t := table(dataset, finder)
	switch finder {
	case Forecast:
		return fmt.Sprintf(`SELECT measure, series, grain, CAST("at" AS varchar), value, low, high, baseline FROM (SELECT *, row_number() OVER (PARTITION BY measure, CASE WHEN measure = '%[3]s' THEN series ELSE '' END ORDER BY value DESC) AS n FROM (SELECT *, bool_or(peak) OVER (PARTITION BY measure) AS has_peak FROM %[1]s %[2]s AND judge_passed AND method = 'xgboost' AND band = '1-7') WHERE peak OR NOT has_peak) WHERE n <= CASE WHEN measure = '%[3]s' THEN 2 ELSE 4 END ORDER BY measure, (series IN (%[4]s) OR regexp_like(series, '[a-z]')) DESC, series, value DESC`, t, where, readingMeasure, cube.KnownElements())
	case Segments:
		return fmt.Sprintf(`SELECT entity_kind, coalesce(name, ''), size FROM %s %s AND judge_passed AND row_kind = 'group' ORDER BY size DESC LIMIT %d`, t, where, maxPageLines)
	case Anomalies:
		return fmt.Sprintf(`SELECT row_kind, series, at, entity_kind, entity_key, value, expected, flagged, eligible, label_share, overall_share FROM (SELECT row_kind, coalesce(series, '') AS series, coalesce(CAST("at" AS varchar), '') AS at, coalesce(entity_kind, '') AS entity_kind, coalesce(entity_key, '') AS entity_key, value, expected, flagged, eligible, label_share, overall_share, row_number() OVER (PARTITION BY row_kind ORDER BY score DESC NULLS LAST) AS n FROM %s %s AND judge_passed) WHERE row_kind IN ('time_summary', 'entity_summary') OR (row_kind IN ('time', 'entity') AND n <= 5) ORDER BY row_kind DESC, n`, t, where)
	case Changes:
		return fmt.Sprintf(`WITH base AS (SELECT row_kind, measure, grain, CAST("at" AS varchar) AS at, before, after, coalesce(dimension, '') AS dimension, coalesce(value, '') AS value, part FROM %s %s AND judge_passed AND row_kind IN ('change', 'count_part')), points AS (SELECT *, coalesce(lag(at) OVER (PARTITION BY measure, grain ORDER BY at), '') AS since, coalesce(lead(at) OVER (PARTITION BY measure, grain ORDER BY at), '') AS until FROM base WHERE row_kind = 'change'), recent AS (SELECT *, "at" >= CAST(date_add('year', -1, CAST(max("at") OVER () AS timestamp)) AS varchar) AS recent FROM points), ranked AS (SELECT *, row_number() OVER (ORDER BY recent DESC, abs(after - before) / nullif(abs(before), 0) DESC NULLS LAST) AS n FROM recent) SELECT row_kind, measure, grain, at, before, after, dimension, value, part, since, until FROM ranked WHERE n <= 3 UNION ALL (SELECT b.row_kind, b.measure, b.grain, b.at, b.before, b.after, b.dimension, b.value, b.part, '', '' FROM base b JOIN ranked c ON c.n = 1 AND b.at = c.at AND b.measure = c.measure WHERE b.row_kind = 'count_part' ORDER BY abs(b.part) DESC LIMIT 3)`, t, where)
	}
	return fmt.Sprintf(`SELECT verdict, coalesce(text, ''), coalesce(novel, false) FROM %s %s`, t, where)
}

// BuildPage turns the rows of PageSQL into plain lines, counting rows by the family's noun when it has one. Entity keys never show: a zone shows by its name when the zone
// lookup holds it, and any other entity shows only as a count. Ideas show their held text only when the judge passed.
func BuildPage(finder string, r Run, rows []readout.Row, names cube.ZoneNames, label, noun string) Page {
	p := Page{Finder: finder, RunID: r.RunID, Found: []string{}}
	switch finder {
	case Forecast:
		p.Found = forecastLines(rows, names, noun)
	case Segments:
		p.Found = segmentLines(rows)
	case Anomalies:
		p.Found, p.Labels = anomalyLines(rows, names, label)
	case Changes:
		p.Found = changeLines(rows, names, label, noun)
	default:
		p.Found = ideaLines(rows, r.Passed())
	}
	if len(p.Found) > maxPageLines {
		p.Found = p.Found[:maxPageLines]
	}
	return p
}

func forecastLines(rows []readout.Row, names cube.ZoneNames, noun string) []string {
	var out []string
	for _, r := range rows {
		if len(r) < 8 {
			continue
		}
		at := readTime(r[3])
		if at.IsZero() {
			continue
		}
		if r[0] == readingMeasure && !cube.ReadableSeries(r[1]) {
			continue
		}
		if r[0] == readingMeasure {
			v := func(i int) string { return cube.ReadingValue(r[1], readFloat(r[i])) }
			line := fmt.Sprintf("%s, %s: %s expected (80%% range %s to %s)", cube.ElementTitle(r[1]), when(at, "day"), v(4), v(5), v(6))
			if strings.TrimSpace(r[7]) != "" {
				line += "; the same day last week had " + v(7)
			}
			out = append(out, line+".")
			continue
		}
		line := fmt.Sprintf("%s, %s: %s %s expected (80%% range %s to %s)", whereOf(r[1], names), when(at, r[2]), round(readFloat(r[4])), unitWord(r[0], noun),
			round(readFloat(r[5])), round(readFloat(r[6])))
		if b := strings.TrimSpace(r[7]); b != "" {
			line += "; " + baselineWords(at, r[2]) + " had " + round(readFloat(b))
		}
		out = append(out, line+".")
	}
	return out
}

func segmentLines(rows []readout.Row) []string {
	var out []string
	for i, r := range rows {
		if len(r) < 3 {
			continue
		}
		name := strings.TrimSpace(r[1])
		if name == "" {
			name = "Group " + strconv.Itoa(i+1)
		}
		out = append(out, fmt.Sprintf("%s: %s.", GroupName(name), plural2(int64(readFloat(r[2])), r[0])))
	}
	return out
}

func anomalyLines(rows []readout.Row, names cube.ZoneNames, label string) ([]string, *Share) {
	var summary, times, entities []string
	var labels *Share
	for _, r := range rows {
		if len(r) < 11 {
			continue
		}
		switch r[0] {
		case "entity_summary":
			var lines []string
			lines, labels = entitySummary(r, label)
			summary = append(summary, lines...)
		case "time_summary":
			summary = append(summary, fmt.Sprintf("%s unusual %s across %s %s.", number(readFloat(r[7])), flagUnit(r[1], int64(readFloat(r[7]))), plural2(int64(readFloat(r[8])), seriesKind(r[1])), "it watched"))
		case "time":
			times = append(times, timeLine(r, names)...)
		case "entity":
			entities = append(entities, entityLine(r, names)...)
		}
	}
	return slices.Concat(summary, entities, times), labels
}

func entitySummary(r readout.Row, label string) ([]string, *Share) {
	flagged, eligible := int64(readFloat(r[7])), int64(readFloat(r[8]))
	lines := []string{fmt.Sprintf("%s of %s %s unusual.", number(float64(flagged)), plural2(eligible, r[3]), looks(flagged))}
	if strings.TrimSpace(r[9]) == "" || strings.TrimSpace(r[10]) == "" {
		return lines, nil
	}
	share := &Share{Flagged: readFloat(r[9]), Overall: readFloat(r[10])}
	if label != "" {
		lines = append(lines, fmt.Sprintf("Of the unusual %s, %s have %s rows, against %s of all %s.", plural(r[3]), pct(share.Flagged), LabelWord(label), pct(share.Overall), plural(r[3])))
	}
	return lines, share
}

func timeLine(r readout.Row, names cube.ZoneNames) []string {
	at := readTime(r[2])
	if at.IsZero() {
		return nil
	}
	if cube.KnownElement(r[1]) {
		return []string{fmt.Sprintf("%s, %s: %s against %s expected.", cube.ElementTitle(r[1]), when(at, "day"), cube.ReadingValue(r[1], readFloat(r[5])), cube.ReadingValue(r[1], readFloat(r[6])))}
	}
	return []string{fmt.Sprintf("%s, %s: %s against %s expected.", whereOf(r[1], names), when(at, timeGrain(r[1], at)), round(readFloat(r[5])), round(readFloat(r[6])))}
}

// entityLine names an unusual entity only when it is a zone the lookup names; any other key never shows.
func entityLine(r readout.Row, names cube.ZoneNames) []string {
	z, ok := names[strings.TrimSuffix(strings.TrimSpace(r[4]), ".0")]
	if !ok || z.Name == "" {
		return nil
	}
	return []string{fmt.Sprintf("Unusual %s: %s.", strings.ReplaceAll(r[3], "_", " "), z.Label())}
}

// minMove is the smallest relative change a line names: a smaller one reads as 0.0%, which says nothing changed.
const minMove = 0.0005

func changeLines(rows []readout.Row, names cube.ZoneNames, label, noun string) []string {
	var changes, parts []string
	var first float64
	for _, r := range rows {
		if len(r) < 9 {
			continue
		}
		switch {
		case r[0] == "change":
			line, move := changeLine(r, label, noun)
			if line != "" && len(changes) == 0 {
				first = move
			}
			if line != "" {
				changes = append(changes, line)
			}
		case r[0] == "count_part" && first != 0 && strings.TrimSpace(r[7]) != "":
			parts = append(parts, partLine(r, names, first))
		}
	}
	return slices.Concat(changes, parts)
}

// changeLine says one change point and returns its move, after minus before.
func changeLine(r readout.Row, label, noun string) (line string, move float64) {
	before, after := readFloat(r[4]), readFloat(r[5])
	at := readTime(r[3])
	if before == 0 || at.IsZero() || math.Abs(after-before)/math.Abs(before) < minMove {
		return "", 0
	}
	var since, until time.Time
	if len(r) >= 11 {
		since, until = readTime(r[9]), readTime(r[10])
	}
	return changeSentence(nounMeasure(r[1], noun), r[2], label, at, since, until, before, after) + ".", after - before
}

// changeSentence says a change point with the averages before and after it and the windows they cover, so a reader
// never takes a move between two long averages for a jump in one week. A count reads per day, a share as a percent
// and an average as it is. It has no closing stop.
func changeSentence(measure, grain, label string, at, since, until time.Time, before, after float64) string {
	verb := map[bool]string{true: "rose", false: "fell"}[after > before]
	from, to := "the start of the data", "the end of the data"
	if !since.IsZero() {
		from = period(since, grain)
	}
	if !until.IsZero() {
		to = period(until, grain)
	}
	name, value := sentence(measureWord(measure)), func(v float64) string { return round(v) + " a day" }
	switch {
	case strings.HasSuffix(measure, "share"):
		name, value = "The share of "+cmp.Or(LabelWord(label), "outcome")+" rows", func(v float64) string { return strconv.FormatFloat(100*v, 'f', 2, 64) + "%" }
	case strings.HasPrefix(measure, "average"):
		value = func(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }
	}
	return fmt.Sprintf("%s %s %s from %s: on average %s before it, since %s, and %s after it, until %s", name, verb,
		pct(math.Abs(after-before)/before), period(at, grain), value(before), from, value(after), to)
}

func partLine(r readout.Row, names cube.ZoneNames, move float64) string {
	part := r[7]
	switch {
	case r[6] == "place":
		part, _ = placeOf(r[7], names)
	case strings.Contains(r[7], " to "):
		part = bandPart(r[6], r[7])
	}
	return fmt.Sprintf("%s holds %s of the largest change.", sentence(part), pct(readFloat(r[8])/move))
}

// bandPart names a band with its dimension in words, such as "amount band 10 to 100".
func bandPart(dimension, band string) string {
	return strings.TrimSpace(strings.ReplaceAll(dimension, "_", " ") + " " + cube.BandWords(band))
}

func ideaLines(rows []readout.Row, passed bool) []string {
	counts := map[string]int{}
	novel := 0
	var held []string
	for _, r := range rows {
		if len(r) < 3 {
			continue
		}
		counts[r[0]]++
		if r[0] == "held" && r[2] == "true" {
			novel++
			if strings.TrimSpace(r[1]) != "" {
				held = append(held, r[1])
			}
		}
	}
	out := ideaCounts(counts, novel)
	if passed {
		out = append(out, held...)
	}
	return out
}

// ideaCounts says how many ideas were tested and how each went; an idea that could not be checked was never tested,
// so it is said apart and not counted.
func ideaCounts(counts map[string]int, novel int) []string {
	cannot := counts["cannot_check"]
	total := counts["held"] + counts["did_not_hold"] + counts["repeat"]
	if total+cannot == 0 {
		return []string{}
	}
	var parts []string
	for _, v := range []struct{ key, words string }{{"held", "held"}, {"did_not_hold", "did not hold"}, {"repeat", "repeated a number the page shows"}} {
		if counts[v.key] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[v.key], v.words))
		}
	}
	head := fmt.Sprintf("%d %s tested", total, map[bool]string{true: "idea", false: "ideas"}[total == 1])
	if len(parts) > 0 {
		head += ": " + joinWords(parts)
	}
	out := []string{fmt.Sprintf("%s. %d held %s new.", head, novel, map[bool]string{true: "idea is", false: "ideas are"}[novel == 1])}
	if cannot > 0 {
		out = append(out, fmt.Sprintf("%d more %s could not be checked, so %s not counted as tested.", cannot, map[bool]string{true: "idea", false: "ideas"}[cannot == 1],
			map[bool]string{true: "it is", false: "they are"}[cannot == 1]))
	}
	return out
}

// whereOf names the place a series starts with, or says the series covers everything.
func whereOf(series string, names cube.ZoneNames) string {
	s := strings.TrimSpace(series)
	if s == "" || s == "all" {
		return "All rows"
	}
	where, _ := placeOf(s, names)
	if z, ok := names[strings.Fields(s)[0]]; ok && z.Name != "" {
		return where
	}
	return sentence(strings.ReplaceAll(where, "_", " "))
}

// unitWord is how a forecast value reads: speed in mph, a count by the family's noun, an amount as money moved, anything
// else by its measure name.
func unitWord(measure, noun string) string {
	switch measure {
	case "speed":
		return "mph"
	case "count":
		return nounMeasure("rows", noun)
	case "amount":
		return "in amount"
	}
	return nounMeasure(measure, noun)
}

// nounMeasure names a row count by the family's noun, such as "order lines" for a shop's transactions.
func nounMeasure(measure, noun string) string {
	if noun != "" && (measure == "transactions" || measureWord(measure) == "rows") {
		return plural(noun)
	}
	return measureWord(measure)
}

// baselineWords names the "same as last week" baseline of a forecast: a daily one names its day, and says when that
// day falls in another month, as a month-start day against a month-end day does not compare.
func baselineWords(at time.Time, grain string) string {
	if when(at, grain) != at.Format("Mon 2 Jan 2006") {
		return "the same time last week"
	}
	before := at.AddDate(0, 0, -7)
	if before.Month() != at.Month() {
		return "the same day a week before (" + before.Format("Mon 2 Jan 2006") + ", in the month before, so it may not compare)"
	}
	return "the same day a week before (" + before.Format("Mon 2 Jan 2006") + ")"
}

func when(at time.Time, grain string) string {
	if grain == "day" || (at.Hour() == 0 && at.Minute() == 0 && grain != "hour") {
		return at.Format("Mon 2 Jan 2006")
	}
	return at.Format("Mon 2 Jan 2006 15:04")
}

func timeGrain(series string, at time.Time) string {
	if strings.Contains(series, " at ") || at.Hour() != 0 {
		return "hour"
	}
	return "day"
}

// flagUnit is what one time flag is: an hour of a zone and hour-of-day series, or a day of a daily series.
func flagUnit(grain string, n int64) string {
	unit := "day"
	if strings.Contains(grain, "hour") {
		unit = "hour"
	}
	if n != 1 {
		unit += "s"
	}
	return unit
}

// seriesKind names the series the time anomaly watched: a zone and hour-of-day series, or one daily series.
func seriesKind(grain string) string {
	switch {
	case strings.Contains(grain, "place_hour"):
		return "zone and hour series"
	case grain == "day":
		return "daily series"
	case grain == "hour_level":
		return "level and hour-of-day series"
	}
	return "series"
}

func period(at time.Time, grain string) string {
	switch grain {
	case "week":
		return "the week of " + at.Format("2 Jan 2006")
	case "day":
		return at.Format("2 Jan 2006")
	}
	return at.Format("Jan 2006")
}

// round writes a number rounded to a whole number when it is 10 or more, else to one decimal.
func round(v float64) string {
	if math.Abs(v) >= 10 {
		return number(math.Round(v))
	}
	return number(math.Round(v*10) / 10)
}
